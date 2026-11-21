// Package proxy is the small reverse proxy behind `surfmonkey proxy`. It
// fronts a handful of Surfmonkey nodes and makes their in-memory sessions
// routable without shared state: creation responses teach it which node
// holds which session or job, requests for an id it does not know are
// resolved by probing the nodes, everything else is spread round-robin over
// the nodes that are ready, and a node that refuses new work (draining, out
// of resources, no browser slot) is skipped in favour of the next one.
package proxy

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// NodeHeader carries the instance name on every Surfmonkey response.
const NodeHeader = "Surfmonkey-Node"

// Options configure a Proxy.
type Options struct {
	// Nodes are the base URLs of the instances, optionally prefixed with a
	// name ("render-1=http://10.0.0.1:9876"). Names are otherwise learned
	// from the Surfmonkey-Node header.
	Nodes []string
	// HealthInterval is how often /readyz of every node is checked.
	HealthInterval time.Duration
	// Timeout bounds health checks, ownership probes and connection setup.
	Timeout time.Duration
	// RetryBodyLimit is the largest request body kept in memory so a request
	// refused by one node can be replayed on another.
	RetryBodyLimit int64
	// MaxTracked bounds the id → node table.
	MaxTracked int
	// AffinityCookie names the cookie whose value is a node name
	// (server.affinity.cookie on the nodes); requests carrying it are routed
	// to that node.
	AffinityCookie string
	// Transport sends requests to the nodes; nil uses a default.
	Transport http.RoundTripper
	Logger    *slog.Logger
}

// Node is one upstream instance.
type Node struct {
	URL  *url.URL
	name atomic.Pointer[string]

	up        atomic.Bool // reachable
	ready     atomic.Bool // /readyz answered 200
	lastCheck atomic.Int64
	lastErr   atomic.Pointer[string]
	inflight  atomic.Int64
	served    atomic.Int64

	rp *httputil.ReverseProxy
}

// Name returns the learned or configured node name ("" until known).
func (n *Node) Name() string {
	if p := n.name.Load(); p != nil {
		return *p
	}
	return ""
}

func (n *Node) setName(name string) {
	if name == "" {
		return
	}
	if cur := n.Name(); cur != name {
		n.name.Store(&name)
	}
}

// NodeStatus is the JSON view of a node.
type NodeStatus struct {
	Name      string    `json:"name,omitempty"`
	URL       string    `json:"url"`
	Up        bool      `json:"up"`
	Ready     bool      `json:"ready"`
	LastCheck time.Time `json:"lastCheck,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	Inflight  int64     `json:"inflight"`
	Served    int64     `json:"served"`
	Sessions  int       `json:"sessions"`
	Jobs      int       `json:"jobs"`
}

// Status is the JSON view served at /_proxy/status.
type Status struct {
	Nodes   []NodeStatus `json:"nodes"`
	Tracked struct {
		Sessions int `json:"sessions"`
		Jobs     int `json:"jobs"`
	} `json:"tracked"`
	Probes  int64 `json:"probes"`
	Retries int64 `json:"retries"`
}

// Proxy routes requests to nodes.
type Proxy struct {
	opts      Options
	log       *slog.Logger
	nodes     []*Node
	transport http.RoundTripper
	client    *http.Client
	rr        atomic.Uint64
	probes    atomic.Int64
	retries   atomic.Int64

	mu     sync.Mutex
	owners map[string]*list.Element // "s:<id>" / "j:<id>"
	lru    *list.List

	stop     chan struct{}
	stopped  chan struct{}
	startMu  sync.Mutex
	started  bool
	stopping bool
}

type ownerEntry struct {
	key  string
	node *Node
}

// New parses the node list and prepares the proxy; call Start to begin
// health checks.
func New(opts Options) (*Proxy, error) {
	if len(opts.Nodes) == 0 {
		return nil, errors.New("proxy: at least one node is required")
	}
	if opts.HealthInterval <= 0 {
		opts.HealthInterval = 5 * time.Second
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 3 * time.Second
	}
	if opts.RetryBodyLimit <= 0 {
		opts.RetryBodyLimit = 4 << 20
	}
	if opts.MaxTracked <= 0 {
		opts.MaxTracked = 100000
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	transport := opts.Transport
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 nil,
			DialContext:           (&net.Dialer{Timeout: opts.Timeout, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          256,
			MaxIdleConnsPerHost:   64,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   opts.Timeout,
			ExpectContinueTimeout: time.Second,
			ForceAttemptHTTP2:     true,
		}
	}
	p := &Proxy{opts: opts, log: opts.Logger, transport: transport, owners: map[string]*list.Element{}, lru: list.New(), stop: make(chan struct{}), stopped: make(chan struct{})}
	p.client = &http.Client{Transport: transport, Timeout: opts.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	seen := map[string]bool{}
	for _, raw := range opts.Nodes {
		name, addr := "", strings.TrimSpace(raw)
		if i := strings.Index(addr, "="); i > 0 && !strings.Contains(addr[:i], "/") {
			name, addr = strings.TrimSpace(addr[:i]), strings.TrimSpace(addr[i+1:])
		}
		if addr == "" {
			continue
		}
		if !strings.Contains(addr, "://") {
			addr = "http://" + addr
		}
		u, err := url.Parse(addr)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("proxy: node %q is not a URL", raw)
		}
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery, u.Fragment = "", ""
		if seen[u.String()] {
			continue
		}
		seen[u.String()] = true
		n := &Node{URL: u}
		n.setName(name)
		n.up.Store(true) // optimistic until the first health check
		n.ready.Store(true)
		n.rp = p.reverseProxy(n)
		p.nodes = append(p.nodes, n)
	}
	if len(p.nodes) == 0 {
		return nil, errors.New("proxy: at least one node is required")
	}
	return p, nil
}

// Nodes returns the configured nodes.
func (p *Proxy) Nodes() []*Node { return append([]*Node{}, p.nodes...) }

// Start checks every node once and then keeps checking in the background.
func (p *Proxy) Start(ctx context.Context) {
	p.startMu.Lock()
	if p.started {
		p.startMu.Unlock()
		return
	}
	p.started = true
	p.startMu.Unlock()
	p.checkAll(ctx)
	go func() {
		defer close(p.stopped)
		t := time.NewTicker(p.opts.HealthInterval)
		defer t.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				p.checkAll(ctx)
			}
		}
	}()
}

// Stop ends the health checks.
func (p *Proxy) Stop() {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	if !p.started || p.stopping {
		return
	}
	p.stopping = true
	close(p.stop)
	<-p.stopped
}

// CheckNow runs one round of health checks (tests and the CLI's startup).
func (p *Proxy) CheckNow(ctx context.Context) { p.checkAll(ctx) }

func (p *Proxy) checkAll(ctx context.Context) {
	var wg sync.WaitGroup
	for _, n := range p.nodes {
		wg.Add(1)
		go func(n *Node) {
			defer wg.Done()
			p.check(ctx, n)
		}(n)
	}
	wg.Wait()
}

func (p *Proxy) check(ctx context.Context, n *Node) {
	cctx, cancel := context.WithTimeout(ctx, p.opts.Timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(cctx, http.MethodGet, n.URL.String()+"/readyz", nil)
	req.Header.Set("User-Agent", "surfmonkey-proxy")
	resp, err := p.client.Do(req)
	n.lastCheck.Store(time.Now().UnixNano())
	if err != nil {
		p.markDown(n, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	n.setName(resp.Header.Get(NodeHeader))
	wasUp, wasReady := n.up.Load(), n.ready.Load()
	n.up.Store(true)
	ready := resp.StatusCode == http.StatusOK
	n.ready.Store(ready)
	if ready {
		n.lastErr.Store(nil)
	} else {
		msg := "readyz: HTTP " + strconv.Itoa(resp.StatusCode)
		n.lastErr.Store(&msg)
	}
	if !wasUp || wasReady != ready {
		p.log.Info("node state", "node", n.label(), "up", true, "ready", ready)
	}
}

func (p *Proxy) markDown(n *Node, err error) {
	msg := err.Error()
	n.lastErr.Store(&msg)
	if n.up.Swap(false) {
		p.log.Warn("node down", "node", n.label(), "error", err)
	}
	n.ready.Store(false)
}

func (n *Node) label() string {
	if name := n.Name(); name != "" {
		return name + " (" + n.URL.Host + ")"
	}
	return n.URL.Host
}

// Status reports the nodes and the tracked ids.
func (p *Proxy) Status() Status {
	var st Status
	counts := map[*Node][2]int{}
	p.mu.Lock()
	for key, el := range p.owners {
		e := el.Value.(*ownerEntry)
		c := counts[e.node]
		if strings.HasPrefix(key, "s:") {
			c[0]++
			st.Tracked.Sessions++
		} else {
			c[1]++
			st.Tracked.Jobs++
		}
		counts[e.node] = c
	}
	p.mu.Unlock()
	for _, n := range p.nodes {
		ns := NodeStatus{Name: n.Name(), URL: n.URL.String(), Up: n.up.Load(), Ready: n.ready.Load(), Inflight: n.inflight.Load(), Served: n.served.Load(), Sessions: counts[n][0], Jobs: counts[n][1]}
		if t := n.lastCheck.Load(); t > 0 {
			ns.LastCheck = time.Unix(0, t).UTC()
		}
		if e := n.lastErr.Load(); e != nil {
			ns.LastError = *e
		}
		st.Nodes = append(st.Nodes, ns)
	}
	st.Probes = p.probes.Load()
	st.Retries = p.retries.Load()
	return st
}

// --- ownership table -------------------------------------------------------

func (p *Proxy) remember(key string, n *Node) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el, ok := p.owners[key]; ok {
		el.Value.(*ownerEntry).node = n
		p.lru.MoveToFront(el)
		return
	}
	for p.lru.Len() >= p.opts.MaxTracked {
		back := p.lru.Back()
		if back == nil {
			break
		}
		delete(p.owners, back.Value.(*ownerEntry).key)
		p.lru.Remove(back)
	}
	p.owners[key] = p.lru.PushFront(&ownerEntry{key: key, node: n})
}

func (p *Proxy) forget(key string) {
	p.mu.Lock()
	if el, ok := p.owners[key]; ok {
		delete(p.owners, key)
		p.lru.Remove(el)
	}
	p.mu.Unlock()
}

func (p *Proxy) owner(key string) *Node {
	p.mu.Lock()
	defer p.mu.Unlock()
	if el, ok := p.owners[key]; ok {
		p.lru.MoveToFront(el)
		return el.Value.(*ownerEntry).node
	}
	return nil
}

func (p *Proxy) nodeNamed(name string) *Node {
	if name == "" {
		return nil
	}
	for _, n := range p.nodes {
		if n.Name() == name {
			return n
		}
	}
	return nil
}

// pick chooses a node for work that is not bound to a session: ready nodes
// round-robin, then merely reachable ones, then any (so the client receives
// the node's own error rather than a synthetic one).
func (p *Proxy) pick(exclude map[*Node]bool, needReady bool) *Node {
	start := int(p.rr.Add(1) % uint64(len(p.nodes))) //nolint:gosec // reduced modulo len(nodes) first
	try := func(ok func(*Node) bool) *Node {
		for i := range p.nodes {
			n := p.nodes[(start+i)%len(p.nodes)]
			if exclude[n] || !ok(n) {
				continue
			}
			return n
		}
		return nil
	}
	if n := try(func(n *Node) bool { return n.up.Load() && n.ready.Load() }); n != nil {
		return n
	}
	if needReady {
		return nil
	}
	if n := try(func(n *Node) bool { return n.up.Load() }); n != nil {
		return n
	}
	return try(func(*Node) bool { return true })
}

// --- request routing -------------------------------------------------------

// target extracts the session or job id addressed by a path.
func target(path string) (key string, kind string) {
	for _, pfx := range [...]struct{ prefix, kind, tag string }{{"/api/v1/sessions/", "session", "s:"}, {"/api/v1/jobs/", "job", "j:"}} {
		if rest, ok := strings.CutPrefix(path, pfx.prefix); ok {
			id := rest
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				id = rest[:i]
			}
			if id != "" {
				return pfx.tag + id, pfx.kind
			}
		}
	}
	return "", ""
}

type attemptKey struct{}

// attempt is the per-request routing state shared with the reverse proxy
// callbacks.
type attempt struct {
	node     *Node
	canRetry bool
	retry    bool
	failed   bool
	path     string
	method   string
	learn    bool   // creation or listing response may reveal ids
	body     []byte // buffered request body for replays
	buffered bool
}

var errRetry = errors.New("proxy: retry on another node")

func (p *Proxy) reverseProxy(n *Node) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport:     p.transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(n.URL)
			pr.SetXForwarded()
			pr.Out.Header.Del("Surfmonkey-Proxy-Node")
			if a, _ := pr.In.Context().Value(attemptKey{}).(*attempt); a != nil && a.learn {
				// Read creation and listing bodies uncompressed so the ids
				// can be learned; the transport decodes transparently.
				pr.Out.Header.Del("Accept-Encoding")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			n.setName(resp.Header.Get(NodeHeader))
			a, _ := resp.Request.Context().Value(attemptKey{}).(*attempt)
			if a == nil {
				return nil
			}
			if resp.StatusCode == http.StatusServiceUnavailable && a.canRetry {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
				_ = resp.Body.Close()
				resp.Body = io.NopCloser(bytes.NewReader(body))
				if refusedNewWork(body) {
					a.retry = true
					return errRetry
				}
			}
			if a.learn && resp.StatusCode < 300 {
				p.learnFromBody(resp, n, a)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			a, _ := r.Context().Value(attemptKey{}).(*attempt)
			if errors.Is(err, errRetry) {
				return
			}
			if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
				return
			}
			p.markDown(n, err)
			if a != nil {
				a.failed = true
				if a.canRetry && (isDialError(err) || isSafeMethod(a.method)) {
					a.retry = true
					return
				}
			}
			writeProblem(w, http.StatusBadGateway, "upstream_unavailable", "node "+n.label()+" did not answer: "+err.Error(), r.URL.Path)
		},
	}
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func isDialError(err error) bool {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}
	return strings.Contains(err.Error(), "connection refused")
}

// refusedNewWork tells whether a 503 body is one of the refusals a node
// gives before doing any work, which another node can take over.
func refusedNewWork(body []byte) bool {
	var prob struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &prob) != nil {
		return false
	}
	switch prob.Code {
	case "draining", "insufficient_resources", "browser_unavailable", "quota_unavailable":
		return true
	}
	return false
}

// learnFromBody records the ids a creation or listing response reveals.
func (p *Proxy) learnFromBody(resp *http.Response, n *Node, a *attempt) {
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return
	}
	limit := int64(4 << 20)
	if resp.ContentLength > limit {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || int64(len(body)) > limit {
		return
	}
	switch {
	case a.method == http.MethodPost && a.path == "/api/v1/sessions":
		var out struct {
			Session struct {
				ID string `json:"id"`
			} `json:"session"`
		}
		if json.Unmarshal(body, &out) == nil && out.Session.ID != "" {
			p.remember("s:"+out.Session.ID, n)
		}
	case a.method == http.MethodPost && a.path == "/api/v1/jobs":
		var out struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(body, &out) == nil && out.ID != "" {
			p.remember("j:"+out.ID, n)
		}
	case a.method == http.MethodGet && a.path == "/api/v1/sessions":
		var out struct {
			Sessions []struct {
				ID string `json:"id"`
			} `json:"sessions"`
		}
		if json.Unmarshal(body, &out) == nil {
			for _, s := range out.Sessions {
				if s.ID != "" {
					p.remember("s:"+s.ID, n)
				}
			}
		}
	case a.method == http.MethodGet && a.path == "/api/v1/jobs":
		var out struct {
			Jobs []struct {
				ID string `json:"id"`
			} `json:"jobs"`
		}
		if json.Unmarshal(body, &out) == nil {
			for _, j := range out.Jobs {
				if j.ID != "" {
					p.remember("j:"+j.ID, n)
				}
			}
		}
	}
}

// ServeHTTP routes one request.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/_proxy/") {
		p.serveOwn(w, r)
		return
	}
	key, kind := target(r.URL.Path)
	a := &attempt{path: r.URL.Path, method: r.Method}
	a.learn = r.Method == http.MethodPost && (r.URL.Path == "/api/v1/sessions" || r.URL.Path == "/api/v1/jobs") ||
		r.Method == http.MethodGet && (r.URL.Path == "/api/v1/sessions" || r.URL.Path == "/api/v1/jobs")

	// Explicit pinning: a Surfmonkey-Proxy-Node header or the affinity cookie.
	if name := r.Header.Get("Surfmonkey-Proxy-Node"); name != "" {
		n := p.nodeNamed(name)
		if n == nil {
			writeProblem(w, http.StatusNotFound, "unknown_node", "no node named "+name, r.URL.Path)
			return
		}
		p.forward(w, r, n, a)
		return
	}
	if key != "" {
		n := p.owner(key)
		if n == nil && p.opts.AffinityCookie != "" {
			if ck, err := r.Cookie(p.opts.AffinityCookie); err == nil {
				n = p.nodeNamed(ck.Value)
			}
		}
		if n == nil {
			n = p.probe(r, key, kind)
		}
		if n != nil {
			if !n.up.Load() {
				w.Header().Set("Retry-After", "5")
				writeProblem(w, http.StatusServiceUnavailable, "node_unavailable", "the node holding this "+kind+" ("+n.label()+") is unreachable", r.URL.Path)
				return
			}
			p.forward(w, r, n, a)
			if r.Method == http.MethodDelete && !a.failed {
				p.forget(key)
			}
			return
		}
		// Nobody owns it: let a node answer with its own 404.
		if n := p.pick(nil, false); n != nil {
			p.forward(w, r, n, a)
			return
		}
		writeProblem(w, http.StatusServiceUnavailable, "no_nodes", "no Surfmonkey node is reachable", r.URL.Path)
		return
	}

	// Unbound work: round-robin with replay on refusal.
	replayable := p.bufferBody(r, a)
	tried := map[*Node]bool{}
	for attemptNo := 0; attemptNo < len(p.nodes); attemptNo++ {
		n := p.pick(tried, false)
		if n == nil {
			break
		}
		tried[n] = true
		a.retry, a.failed = false, false
		a.canRetry = replayable && attemptNo < len(p.nodes)-1
		p.rewindBody(r, a)
		p.forward(w, r, n, a)
		if !a.retry {
			return
		}
		p.retries.Add(1)
		p.log.Debug("retrying on another node", "path", r.URL.Path, "refusedBy", n.label())
	}
	w.Header().Set("Retry-After", "5")
	writeProblem(w, http.StatusServiceUnavailable, "no_nodes", "every node refused the request; retry later", r.URL.Path)
}

// bufferBody keeps small request bodies so a request can be replayed; it
// reports whether a replay is possible.
func (p *Proxy) bufferBody(r *http.Request, a *attempt) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	if r.ContentLength > p.opts.RetryBodyLimit || r.Header.Get("Upgrade") != "" {
		return false
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, p.opts.RetryBodyLimit+1))
	if err != nil || int64(len(buf)) > p.opts.RetryBodyLimit {
		// Too large: hand over what was read followed by the rest; no replay.
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf), r.Body))
		return false
	}
	_ = r.Body.Close()
	a.body, a.buffered = buf, true
	r.Body = io.NopCloser(bytes.NewReader(buf))
	r.ContentLength = int64(len(buf))
	return true
}

func (p *Proxy) rewindBody(r *http.Request, a *attempt) {
	if a.buffered {
		r.Body = io.NopCloser(bytes.NewReader(a.body))
		r.ContentLength = int64(len(a.body))
	}
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, n *Node, a *attempt) {
	a.node = n
	n.inflight.Add(1)
	defer n.inflight.Add(-1)
	n.served.Add(1)
	req := r.WithContext(context.WithValue(r.Context(), attemptKey{}, a))
	n.rp.ServeHTTP(w, req)
}

// probe asks every reachable node whether it holds the id; the first 200
// wins and is remembered.
func (p *Proxy) probe(r *http.Request, key, kind string) *Node {
	id := key[2:]
	path := "/api/v1/sessions/" + url.PathEscape(id)
	if kind == "job" {
		path = "/api/v1/jobs/" + url.PathEscape(id)
	}
	p.probes.Add(1)
	ctx, cancel := context.WithTimeout(r.Context(), p.opts.Timeout)
	defer cancel()
	type result struct {
		node *Node
		code int
	}
	results := make(chan result, len(p.nodes))
	var wg sync.WaitGroup
	for _, n := range p.nodes {
		if !n.up.Load() {
			continue
		}
		wg.Add(1)
		go func(n *Node) {
			defer wg.Done()
			// The node URLs come from the operator's command line; only the
			// path-escaped id comes from the request.
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, n.URL.String()+path, nil) //nolint:gosec // see above
			if err != nil {
				return
			}
			for _, h := range [...]string{"Authorization", "X-API-Key", "Cookie"} {
				if v := r.Header.Get(h); v != "" {
					req.Header.Set(h, v)
				}
			}
			req.Header.Set("User-Agent", "surfmonkey-proxy")
			req.Header.Set("Surfmonkey-Proxy-Probe", "1")
			resp, err := p.client.Do(req) //nolint:gosec // operator-configured node, see above
			if err != nil {
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			n.setName(resp.Header.Get(NodeHeader))
			results <- result{n, resp.StatusCode}
		}(n)
	}
	go func() { wg.Wait(); close(results) }()
	for res := range results {
		if res.code == http.StatusOK {
			p.remember(key, res.node)
			cancel()
			return res.node
		}
	}
	return nil
}

// serveOwn answers the proxy's own endpoints.
func (p *Proxy) serveOwn(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/_proxy/status":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(p.Status())
	case "/_proxy/healthz", "/_proxy/readyz":
		for _, n := range p.nodes {
			if n.up.Load() && (r.URL.Path == "/_proxy/healthz" || n.ready.Load()) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"status":"ok"}`+"\n")
				return
			}
		}
		writeProblem(w, http.StatusServiceUnavailable, "no_nodes", "no Surfmonkey node is reachable", r.URL.Path)
	default:
		writeProblem(w, http.StatusNotFound, "not_found", "unknown proxy endpoint", r.URL.Path)
	}
}

// writeProblem renders an RFC 9457 problem in the shape the nodes use.
func writeProblem(w http.ResponseWriter, status int, code, detail, instance string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":     "https://newfoundcodes.github.io/surfmonkey/errors/" + code,
		"title":    http.StatusText(status),
		"status":   status,
		"detail":   detail,
		"code":     code,
		"instance": instance,
		"source":   "surfmonkey-proxy",
	})
}
