package proxy

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeNode imitates the parts of a Surfmonkey node the proxy relies on.
type fakeNode struct {
	name     string
	srv      *httptest.Server
	mu       sync.Mutex
	sessions map[string]bool
	jobs     map[string]bool
	draining atomic.Bool
	down     atomic.Bool
	created  atomic.Int64
	hits     atomic.Int64
	seq      int
}

func newFakeNode(t *testing.T, name string) *fakeNode {
	t.Helper()
	n := &fakeNode{name: name, sessions: map[string]bool{}, jobs: map[string]bool{}}
	n.srv = httptest.NewServer(http.HandlerFunc(n.serve))
	t.Cleanup(n.srv.Close)
	return n
}

func (n *fakeNode) serve(w http.ResponseWriter, r *http.Request) {
	n.hits.Add(1)
	w.Header().Set(NodeHeader, n.name)
	problem := func(status int, code string) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"status":%d,"code":%q}`, status, code)
	}
	ok := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	created := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	path := r.URL.Path
	switch {
	case path == "/readyz":
		if n.draining.Load() {
			problem(503, "not_ready")
			return
		}
		ok(map[string]string{"status": "ok"})
	case path == "/api/v1/sessions" && r.Method == http.MethodPost:
		if n.draining.Load() {
			problem(503, "draining")
			return
		}
		body, _ := io.ReadAll(r.Body)
		n.mu.Lock()
		n.seq++
		id := fmt.Sprintf("ses_%s_%d", n.name, n.seq)
		n.sessions[id] = true
		n.mu.Unlock()
		n.created.Add(1)
		created(201, map[string]any{"session": map[string]any{"id": id, "node": n.name, "echo": string(body)}})
	case path == "/api/v1/sessions" && r.Method == http.MethodGet:
		n.mu.Lock()
		var list []map[string]any
		for id := range n.sessions {
			list = append(list, map[string]any{"id": id})
		}
		n.mu.Unlock()
		ok(map[string]any{"sessions": list})
	case strings.HasPrefix(path, "/api/v1/sessions/"):
		id := strings.TrimPrefix(path, "/api/v1/sessions/")
		rest := ""
		if i := strings.IndexByte(id, '/'); i >= 0 {
			id, rest = id[:i], id[i:]
		}
		n.mu.Lock()
		owned := n.sessions[id]
		n.mu.Unlock()
		if !owned {
			problem(404, "session_not_found")
			return
		}
		switch {
		case r.Method == http.MethodDelete:
			n.mu.Lock()
			delete(n.sessions, id)
			n.mu.Unlock()
			ok(map[string]any{"deleted": true})
		case rest == "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			for i := 0; i < 3; i++ {
				fmt.Fprintf(w, "data: %d\n\n", i)
				fl.Flush()
				time.Sleep(20 * time.Millisecond)
			}
		default:
			ok(map[string]any{"id": id, "node": n.name, "path": rest, "xff": r.Header.Get("X-Forwarded-For")})
		}
	case path == "/api/v1/jobs" && r.Method == http.MethodPost:
		n.mu.Lock()
		n.seq++
		id := fmt.Sprintf("job_%s_%d", n.name, n.seq)
		n.jobs[id] = true
		n.mu.Unlock()
		created(202, map[string]any{"id": id, "node": n.name})
	case strings.HasPrefix(path, "/api/v1/jobs/"):
		id := strings.TrimPrefix(path, "/api/v1/jobs/")
		if i := strings.IndexByte(id, '/'); i >= 0 {
			id = id[:i]
		}
		n.mu.Lock()
		owned := n.jobs[id]
		n.mu.Unlock()
		if !owned {
			problem(404, "job_not_found")
			return
		}
		ok(map[string]any{"id": id, "node": n.name})
	case path == "/api/v1/screenshot":
		if n.draining.Load() {
			problem(503, "insufficient_resources")
			return
		}
		body, _ := io.ReadAll(r.Body)
		ok(map[string]any{"node": n.name, "bytes": len(body)})
	case path == "/api/v1/capabilities":
		ok(map[string]any{"node": n.name})
	default:
		problem(404, "not_found")
	}
}

type testProxy struct {
	p   *Proxy
	srv *httptest.Server
}

func startProxy(t *testing.T, opts Options, nodes ...*fakeNode) *testProxy {
	t.Helper()
	for _, n := range nodes {
		opts.Nodes = append(opts.Nodes, n.srv.URL)
	}
	if opts.HealthInterval == 0 {
		opts.HealthInterval = time.Hour // tests drive checks explicitly
	}
	p, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	p.Start(context.Background())
	t.Cleanup(p.Stop)
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return &testProxy{p: p, srv: srv}
}

func (tp *testProxy) do(t *testing.T, method, path string, body string, hdr ...string) (*http.Response, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, tp.srv.URL+path, rd)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	if out == nil {
		out = map[string]any{"_raw": string(data)}
	}
	return resp, out
}

func TestProxyRoutesSessionsToTheirNode(t *testing.T) {
	a, b := newFakeNode(t, "a"), newFakeNode(t, "b")
	tp := startProxy(t, Options{}, a, b)

	// Creation round-robins; the node header names the creator.
	var ids []string
	nodes := map[string]int{}
	for i := 0; i < 4; i++ {
		resp, out := tp.do(t, "POST", "/api/v1/sessions", `{"name":"x"}`)
		if resp.StatusCode != 201 {
			t.Fatalf("create %d: %d %v", i, resp.StatusCode, out)
		}
		sess := out["session"].(map[string]any)
		ids = append(ids, sess["id"].(string))
		nodes[resp.Header.Get(NodeHeader)]++
	}
	if nodes["a"] != 2 || nodes["b"] != 2 {
		t.Fatalf("creation not spread: %v", nodes)
	}
	// Every session request lands on its owner, whatever the rotation says.
	for round := 0; round < 3; round++ {
		for _, id := range ids {
			want := strings.Split(id, "_")[1]
			resp, out := tp.do(t, "GET", "/api/v1/sessions/"+id+"/pages/p1", "")
			if resp.StatusCode != 200 || out["node"] != want || resp.Header.Get(NodeHeader) != want {
				t.Fatalf("session %s round %d: %d %v (header %s)", id, round, resp.StatusCode, out, resp.Header.Get(NodeHeader))
			}
			if out["xff"] == "" {
				t.Fatal("X-Forwarded-For not set")
			}
		}
	}
	st := tp.p.Status()
	if st.Tracked.Sessions != 4 || st.Probes != 0 {
		t.Fatalf("status: %+v", st)
	}
	if st.Nodes[0].Name != "a" || st.Nodes[1].Name != "b" {
		t.Fatalf("names not learned: %+v", st.Nodes)
	}

	// Delete forgets the mapping; the id then 404s from a real node.
	if resp, _ := tp.do(t, "DELETE", "/api/v1/sessions/"+ids[0], ""); resp.StatusCode != 200 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if resp, out := tp.do(t, "GET", "/api/v1/sessions/"+ids[0], ""); resp.StatusCode != 404 || out["code"] != "session_not_found" {
		t.Fatalf("deleted session: %d %v", resp.StatusCode, out)
	}
	if tp.p.Status().Tracked.Sessions != 3 {
		t.Fatalf("mapping not forgotten: %+v", tp.p.Status())
	}

	// Jobs are routed the same way.
	resp, out := tp.do(t, "POST", "/api/v1/jobs", `{"type":"content"}`)
	if resp.StatusCode != 202 {
		t.Fatalf("job: %d %v", resp.StatusCode, out)
	}
	jobID, jobNode := out["id"].(string), out["node"].(string)
	for i := 0; i < 3; i++ {
		if _, out := tp.do(t, "GET", "/api/v1/jobs/"+jobID+"/result", ""); out["node"] != jobNode {
			t.Fatalf("job routed to %v, want %s", out["node"], jobNode)
		}
	}

	// SSE streams through as they are produced (not buffered to the end).
	req, _ := http.NewRequest("GET", tp.srv.URL+"/api/v1/sessions/"+ids[1]+"/events", nil)
	sresp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer sresp.Body.Close()
	start := time.Now()
	line, _ := bufio.NewReader(sresp.Body).ReadString('\n')
	if !strings.HasPrefix(line, "data: 0") || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("first SSE line %q after %v", line, time.Since(start))
	}
}

func TestProxyProbesUnknownIdsAndHonoursPins(t *testing.T) {
	a, b := newFakeNode(t, "a"), newFakeNode(t, "b")
	// Sessions created behind the proxy's back (or before it restarted).
	b.mu.Lock()
	b.sessions["ses_b_99"] = true
	b.mu.Unlock()
	tp := startProxy(t, Options{AffinityCookie: "surfmonkey_node"}, a, b)
	tp.p.CheckNow(context.Background()) // learns names from readyz

	resp, out := tp.do(t, "GET", "/api/v1/sessions/ses_b_99", "", "X-API-Key", "k")
	if resp.StatusCode != 200 || out["node"] != "b" {
		t.Fatalf("probe: %d %v", resp.StatusCode, out)
	}
	if st := tp.p.Status(); st.Probes != 1 || st.Tracked.Sessions != 1 {
		t.Fatalf("status after probe: %+v", st)
	}
	// Remembered: no second probe.
	tp.do(t, "GET", "/api/v1/sessions/ses_b_99", "")
	if tp.p.Status().Probes != 1 {
		t.Fatal("probed again for a known id")
	}
	// Unknown everywhere: one probe, then a node's own 404.
	if resp, out := tp.do(t, "GET", "/api/v1/sessions/ses_nobody", ""); resp.StatusCode != 404 || out["code"] != "session_not_found" {
		t.Fatalf("unknown: %d %v", resp.StatusCode, out)
	}
	// The affinity cookie routes without probing.
	before := tp.p.Status().Probes
	a.mu.Lock()
	a.sessions["ses_a_7"] = true
	a.mu.Unlock()
	if resp, out := tp.do(t, "GET", "/api/v1/sessions/ses_a_7", "", "Cookie", "surfmonkey_node=a"); resp.StatusCode != 200 || out["node"] != "a" {
		t.Fatalf("cookie pin: %d %v", resp.StatusCode, out)
	}
	if tp.p.Status().Probes != before {
		t.Fatal("cookie pin should not probe")
	}
	// Explicit pin header for anything, and an error for unknown names.
	if _, out := tp.do(t, "GET", "/api/v1/capabilities", "", "Surfmonkey-Proxy-Node", "b"); out["node"] != "b" {
		t.Fatalf("header pin: %v", out)
	}
	if resp, out := tp.do(t, "GET", "/api/v1/capabilities", "", "Surfmonkey-Proxy-Node", "zzz"); resp.StatusCode != 404 || out["code"] != "unknown_node" {
		t.Fatalf("unknown pin: %d %v", resp.StatusCode, out)
	}
	// Listings teach the proxy every id they contain.
	tp.do(t, "GET", "/api/v1/sessions", "", "Surfmonkey-Proxy-Node", "a")
	if n := tp.p.owner("s:ses_a_7"); n == nil || n.Name() != "a" {
		t.Fatal("listing did not teach ownership")
	}
}

func TestProxySkipsDrainingNodesAndReplaysRefusals(t *testing.T) {
	a, b := newFakeNode(t, "a"), newFakeNode(t, "b")
	tp := startProxy(t, Options{}, a, b)
	_, out := tp.do(t, "POST", "/api/v1/sessions", `{}`)
	onA := out["session"].(map[string]any)["id"].(string)
	if !strings.Contains(onA, "_a_") {
		// Rotation may have started on b; create another to get one on a.
		_, out = tp.do(t, "POST", "/api/v1/sessions", `{}`)
		onA = out["session"].(map[string]any)["id"].(string)
	}

	a.draining.Store(true)
	// Before the health check notices, a refusal is replayed on b.
	resp, out := tp.do(t, "POST", "/api/v1/screenshot", strings.Repeat("x", 1000))
	if resp.StatusCode != 200 || out["node"] != "b" || out["bytes"].(float64) != 1000 {
		t.Fatalf("replay: %d %v", resp.StatusCode, out)
	}
	resp, out = tp.do(t, "POST", "/api/v1/sessions", `{"name":"after"}`)
	if resp.StatusCode != 201 || !strings.Contains(out["session"].(map[string]any)["id"].(string), "_b_") {
		t.Fatalf("create while a drains: %d %v", resp.StatusCode, out)
	}
	if tp.p.Status().Retries == 0 {
		t.Fatal("retries not counted")
	}
	// After the check, a is not ready: new work goes to b without a detour,
	// while a's own sessions are still served by a.
	tp.p.CheckNow(context.Background())
	st := tp.p.Status()
	if st.Nodes[0].Ready || !st.Nodes[0].Up || !st.Nodes[1].Ready {
		t.Fatalf("readiness: %+v", st.Nodes)
	}
	hitsA := a.hits.Load()
	for i := 0; i < 3; i++ {
		if _, out := tp.do(t, "POST", "/api/v1/screenshot", "{}"); out["node"] != "b" {
			t.Fatalf("work went to draining node: %v", out)
		}
	}
	if a.hits.Load() != hitsA {
		t.Fatal("draining node received new work")
	}
	if _, out := tp.do(t, "GET", "/api/v1/sessions/"+onA, ""); out["node"] != "a" {
		t.Fatalf("session on draining node: %v", out)
	}

	// Both refusing: the client gets the last refusal with Retry-After.
	b.draining.Store(true)
	resp, out = tp.do(t, "POST", "/api/v1/sessions", `{}`)
	if resp.StatusCode != 503 || out["code"] != "draining" {
		t.Fatalf("all draining: %d %v", resp.StatusCode, out)
	}
	b.draining.Store(false)

	// A node that is gone: its sessions answer 503 node_unavailable, other
	// work flows to the survivors, and /_proxy/healthz stays green.
	a.srv.Close()
	tp.p.CheckNow(context.Background())
	resp, out = tp.do(t, "GET", "/api/v1/sessions/"+onA, "")
	if resp.StatusCode != 503 || out["code"] != "node_unavailable" {
		t.Fatalf("session on dead node: %d %v", resp.StatusCode, out)
	}
	if resp, out := tp.do(t, "POST", "/api/v1/screenshot", "{}"); resp.StatusCode != 200 || out["node"] != "b" {
		t.Fatalf("work after node loss: %d %v", resp.StatusCode, out)
	}
	if resp, _ := tp.do(t, "GET", "/_proxy/healthz", ""); resp.StatusCode != 200 {
		t.Fatalf("proxy health: %d", resp.StatusCode)
	}
	resp, st2 := tp.do(t, "GET", "/_proxy/status", "")
	if resp.StatusCode != 200 || st2["nodes"] == nil {
		t.Fatalf("proxy status: %d %v", resp.StatusCode, st2)
	}
	nodesOut := st2["nodes"].([]any)
	if nodesOut[0].(map[string]any)["up"] != false || nodesOut[0].(map[string]any)["lastError"] == "" {
		t.Fatalf("dead node status: %v", nodesOut[0])
	}
}

func TestProxyBoundedTrackingAndParsing(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("no nodes must fail")
	}
	if _, err := New(Options{Nodes: []string{"::not a url"}}); err == nil {
		t.Fatal("bad url must fail")
	}
	p, err := New(Options{Nodes: []string{"render-1=10.0.0.1:9876", "http://10.0.0.2:9876/", "http://10.0.0.2:9876"}, MaxTracked: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.nodes) != 2 || p.nodes[0].Name() != "render-1" || p.nodes[0].URL.String() != "http://10.0.0.1:9876" || p.nodes[1].URL.Path != "" {
		t.Fatalf("parsed nodes: %+v %+v", p.nodes[0].URL, p.nodes[1].URL)
	}
	for _, id := range []string{"s:1", "s:2", "j:3"} {
		p.remember(id, p.nodes[0])
	}
	if p.owner("s:1") != nil || p.owner("s:2") == nil || p.owner("j:3") == nil {
		t.Fatal("oldest entry should have been evicted")
	}
	if k, kind := target("/api/v1/sessions/abc/pages/x"); k != "s:abc" || kind != "session" {
		t.Fatalf("target: %s %s", k, kind)
	}
	if k, _ := target("/api/v1/sessions/"); k != "" {
		t.Fatalf("empty id: %q", k)
	}
	if k, kind := target("/api/v1/jobs/j1"); k != "j:j1" || kind != "job" {
		t.Fatalf("job target: %s %s", k, kind)
	}
	if !refusedNewWork([]byte(`{"code":"draining"}`)) || refusedNewWork([]byte(`{"code":"internal_error"}`)) || refusedNewWork([]byte(`nope`)) {
		t.Fatal("refusedNewWork")
	}
}
