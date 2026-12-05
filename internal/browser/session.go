package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// SessionOptions configure a new session.
type SessionOptions struct {
	Name             string            `json:"name,omitempty" doc:"Free form label for the session." example:"checkout-flow"`
	TTL              Millis            `json:"ttl,omitempty" doc:"Idle time in milliseconds after which the session is closed automatically. Defaults to sessions.defaultTtl." example:"600000"`
	Proxy            string            `json:"proxy,omitempty" doc:"Proxy server for this session only (http, https, socks4, socks5). Credentials may be embedded (http://user:pass@host:port); they are stripped from the browser flag and answered to proxy authentication challenges." example:"socks5://127.0.0.1:1080"`
	ProxyBypass      string            `json:"proxyBypass,omitempty" doc:"Comma separated hosts that bypass the session proxy."`
	ProxyCredentials *Credentials      `json:"proxyCredentials,omitempty" doc:"User name and password for proxies that require authentication (HTTP/HTTPS proxies; SOCKS5 proxies do not support authentication in Chromium)."`
	Emulation        *EmulationOptions `json:"emulation,omitempty" doc:"Emulation applied to every page opened in the session."`
	AcceptDownloads  *bool             `json:"acceptDownloads,omitempty" doc:"Allow downloads and store them on the server (default true)."`
	DialogPolicy     *DialogPolicy     `json:"dialogPolicy,omitempty" doc:"Default handling of JavaScript dialogs for pages in the session."`
	RecordNetwork    *bool             `json:"recordNetwork,omitempty" doc:"Buffer network activity per page (default true)."`
	RecordConsole    *bool             `json:"recordConsole,omitempty" doc:"Buffer console messages per page (default true)."`
	Metadata         map[string]string `json:"metadata,omitempty" doc:"Arbitrary client supplied key/value pairs returned with the session."`
	StorageState     *StorageState     `json:"storageState,omitempty" doc:"Cookies and localStorage to seed the session with (the format GET …/storage-state and Playwright's storageState files use)."`
	OpenPage         bool              `json:"openPage,omitempty" doc:"Create a first page immediately and return it."`

	// Owner, AllowedHosts and MaxPages are set by the API layer from the
	// tenant of the request; clients cannot set them.
	Owner        string     `json:"-"`
	AllowedHosts [][]string `json:"-"` // every non-empty list must allow a host (tenant list, key list)
	MaxPages     int        `json:"-"`
	URL          string     `json:"url,omitempty" doc:"Navigate the first page to this URL (implies openPage)."`
}

// SessionInfo is the JSON view of a session.
type SessionInfo struct {
	ID           string            `json:"id" doc:"Session id." example:"ses_3f9a2c1b7d4e"`
	Name         string            `json:"name,omitempty" doc:"Session label."`
	Owner        string            `json:"owner,omitempty" doc:"Tenant that created the session (security.tenants); absent for plain API keys."`
	Node         string            `json:"node,omitempty" doc:"Instance holding the session (server.nodeName); requests for the session must reach this node."`
	CreatedAt    time.Time         `json:"createdAt" doc:"Creation time."`
	LastActivity time.Time         `json:"lastActivity" doc:"Last request that touched the session."`
	ExpiresAt    time.Time         `json:"expiresAt" doc:"When the session will be reaped if idle."`
	TTLMs        int64             `json:"ttlMs" doc:"Idle TTL in milliseconds."`
	PageCount    int               `json:"pageCount" doc:"Open pages."`
	Pages        []string          `json:"pages" doc:"Page ids."`
	Instance     int               `json:"instance" doc:"Browser process index."`
	ContextID    string            `json:"browserContextId" doc:"Chromium browser context id."`
	Proxy        string            `json:"proxy,omitempty" doc:"Session proxy."`
	Metadata     map[string]string `json:"metadata,omitempty" doc:"Client metadata."`
	Ephemeral    bool              `json:"ephemeral,omitempty" doc:"Created internally for a one-shot request."`
	Closed       bool              `json:"closed,omitempty" doc:"Session has been closed."`
}

// Session is an isolated browser context with its own cookies and storage.
type Session struct {
	ID        string
	Name      string
	Owner     string
	CreatedAt time.Time
	Options   SessionOptions
	Ephemeral bool

	engine      *Engine
	inst        *Instance
	bctxID      cdp.BrowserContextID
	ttl         time.Duration
	downloadDir string
	proxyCreds  *Credentials

	mu           sync.RWMutex
	pages        map[string]*Page
	order        []string
	lastActivity time.Time
	closed       bool
	closeReason  string
	// ready is the blank page that came with the context of a session that started from a ready page
	// (browser.warmPages); the first page the session opens is that one.
	ready *Page
}

// SessionManager tracks sessions and reaps idle ones.
type SessionManager struct {
	engine   *Engine
	node     string
	mu       sync.RWMutex
	sessions map[string]*Session
	stopCh   chan struct{}
	stopped  chan struct{}
	started  bool
}

// SetNode records the instance name reported in session documents; call it
// before serving requests.
func (m *SessionManager) SetNode(name string) { m.node = name }

func newSessionManager(e *Engine) *SessionManager {
	return &SessionManager{engine: e, sessions: map[string]*Session{}, stopCh: make(chan struct{}), stopped: make(chan struct{})}
}

func (m *SessionManager) start() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()
	go m.reaper()
}

func (m *SessionManager) stopReaper() {
	m.mu.Lock()
	started := m.started
	m.mu.Unlock()
	if !started {
		return
	}
	select {
	case <-m.stopCh:
	default:
		close(m.stopCh)
	}
	<-m.stopped
}

func (m *SessionManager) stop() {
	m.stopReaper()
	m.CloseAll("shutdown")
}

func (m *SessionManager) reaper() {
	defer close(m.stopped)
	interval := m.engine.sessions.ReapInterval.Std()
	if interval <= 0 {
		interval = 30 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-t.C:
			m.Reap()
		}
	}
}

// Reap closes expired sessions and returns how many were closed.
func (m *SessionManager) Reap() int {
	now := time.Now()
	var expired []*Session
	m.mu.RLock()
	for _, s := range m.sessions {
		s.mu.RLock()
		if now.Sub(s.lastActivity) > s.ttl {
			expired = append(expired, s)
		}
		s.mu.RUnlock()
	}
	m.mu.RUnlock()
	for _, s := range expired {
		m.engine.log.Info("session expired", "session", s.ID, "idle", now.Sub(s.LastActivity()).Round(time.Second))
		_ = m.Close(s.ID, "idle timeout")
	}
	return len(expired)
}

// Count returns the number of live sessions.
func (m *SessionManager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.sessions)
}

// Create opens a new session.
func (m *SessionManager) Create(ctx context.Context, opts SessionOptions, ephemeral bool) (*Session, error) {
	return m.create(ctx, opts, ephemeral, "")
}

// create builds a session; id is reused when set (snapshot restore).
func (m *SessionManager) create(ctx context.Context, opts SessionOptions, ephemeral bool, id string) (*Session, error) {
	cfg := m.engine.sessions
	restored := id != ""
	if restored {
		m.mu.RLock()
		_, dup := m.sessions[id]
		m.mu.RUnlock()
		if dup {
			return nil, NewError(CodeConflict, "session %q already exists", id)
		}
	} else {
		id = m.engine.nextID("ses")
	}
	m.mu.RLock()
	count := len(m.sessions)
	m.mu.RUnlock()
	if count >= cfg.Max {
		return nil, NewError(CodeLimitExceeded, "session limit reached (%d)", cfg.Max)
	}
	ttl := cfg.DefaultTTL.Std()
	if opts.TTL > 0 {
		ttl = opts.TTL.Duration()
	}
	if ttl > cfg.MaxTTL.Std() {
		ttl = cfg.MaxTTL.Std()
	}
	if ttl <= 0 {
		ttl = time.Minute
	}
	inst, err := m.engine.pick(ctx)
	if err != nil {
		return nil, err
	}
	var s *Session
	if ephemeral && !restored {
		s = m.claimWarm(inst, opts, ttl)
	}
	if s == nil {
		if s, err = m.createCold(inst, id, opts, ephemeral, ttl); err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()
	if !ephemeral {
		m.engine.log.Info("session created", "session", s.ID, "name", opts.Name, "instance", inst.ID, "ttl", ttl)
	}
	return s, nil
}

// createCold makes the browser context of a session and the session of it.
func (m *SessionManager) createCold(inst *Instance, id string, opts SessionOptions, ephemeral bool, ttl time.Duration) (*Session, error) {
	params := target.CreateBrowserContextParams{DisposeOnDetach: ptr(true)}
	proxyCreds := opts.ProxyCredentials
	if opts.Proxy != "" {
		server, creds, err := splitProxyCredentials(opts.Proxy)
		if err != nil {
			return nil, err
		}
		if creds != nil && proxyCreds == nil {
			proxyCreds = creds
		}
		params.ProxyServer = server
		if opts.ProxyBypass != "" {
			params.ProxyBypassList = opts.ProxyBypass
		}
	}
	if proxyCreds != nil && proxyCreds.Username == "" {
		return nil, NewError(CodeInvalidArgument, "proxyCredentials.username is required")
	}
	res, err := chromedp.CallBrowser(inst.ctx, target.CreateBrowserContext, params)
	if err != nil {
		return nil, WrapError(CodeBrowserUnavailable, err, "create browser context")
	}
	return m.newSession(inst, res.BrowserContextID, id, opts, ephemeral, ttl, proxyCreds), nil
}

// newSession builds the session of a browser context and tells the browser where the downloads of the context go.
func (m *SessionManager) newSession(inst *Instance, bctxID cdp.BrowserContextID, id string, opts SessionOptions, ephemeral bool, ttl time.Duration, proxyCreds *Credentials) *Session {
	now := time.Now()
	s := &Session{
		ID:           id,
		Name:         opts.Name,
		Owner:        opts.Owner,
		CreatedAt:    now,
		Options:      opts,
		Ephemeral:    ephemeral,
		engine:       m.engine,
		inst:         inst,
		bctxID:       bctxID,
		ttl:          ttl,
		proxyCreds:   proxyCreds,
		pages:        map[string]*Page{},
		lastActivity: now,
	}
	s.downloadDir = m.downloadDirFor(opts.Owner, id)
	if opts.AcceptDownloads == nil || *opts.AcceptDownloads {
		if err := os.MkdirAll(s.downloadDir, 0o750); err == nil {
			_, err := chromedp.CallBrowser(inst.ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
				Behavior:         browser.SetDownloadBehaviorBehaviorAllowAndName,
				BrowserContextID: s.bctxID,
				DownloadPath:     s.downloadDir,
				EventsEnabled:    ptr(true),
			})
			if err != nil {
				m.engine.log.Debug("download behaviour not configured", "error", err)
			}
		}
	} else {
		_, _ = chromedp.CallBrowser(inst.ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
			Behavior:         browser.SetDownloadBehaviorBehaviorDeny,
			BrowserContextID: s.bctxID,
		})
	}
	return s
}

// downloadDirFor is where the downloads of a session go: tenants get their own tree so files never mix.
func (m *SessionManager) downloadDirFor(owner, id string) string {
	if owner != "" {
		return filepath.Join(m.engine.downloadDir, "tenants", safePathSegment(owner), id)
	}
	return filepath.Join(m.engine.downloadDir, id)
}

// moveDownloads points the downloads of a session that started from a ready page, made before its owner was
// known, to the directory of its owner.
func (m *SessionManager) moveDownloads(s *Session) {
	dir := m.downloadDirFor(s.Owner, s.ID)
	old := s.DownloadDir()
	if dir == old {
		return
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return
	}
	_, err := chromedp.CallBrowser(s.inst.ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{
		Behavior:         browser.SetDownloadBehaviorBehaviorAllowAndName,
		BrowserContextID: s.bctxID,
		DownloadPath:     dir,
		EventsEnabled:    ptr(true),
	})
	if err != nil {
		m.engine.log.Debug("download behaviour not configured", "error", err)
		_ = os.Remove(dir)
		return
	}
	s.mu.Lock()
	s.downloadDir = dir
	s.mu.Unlock()
	_ = os.Remove(old)
}

// splitProxyCredentials removes user:password from a proxy URL, which
// Chromium does not accept in proxy settings, and returns them separately.
func splitProxyCredentials(raw string) (string, *Credentials, error) {
	if !strings.Contains(raw, "@") {
		return raw, nil, nil
	}
	withScheme := raw
	if !strings.Contains(raw, "://") {
		withScheme = "http://" + raw
	}
	u, err := url.Parse(withScheme)
	if err != nil {
		return "", nil, NewError(CodeInvalidArgument, "invalid proxy %q: %v", raw, err)
	}
	if u.User == nil {
		return raw, nil, nil
	}
	pass, _ := u.User.Password()
	creds := &Credentials{Username: u.User.Username(), Password: pass}
	u.User = nil
	server := u.String()
	if !strings.Contains(raw, "://") {
		server = strings.TrimPrefix(server, "http://")
	}
	return server, creds, nil
}

// redactProxy hides credentials embedded in a proxy URL.
func redactProxy(raw string) string {
	server, creds, err := splitProxyCredentials(raw)
	if err != nil || creds == nil {
		return raw
	}
	return server
}

// ProxyCredentials returns the credentials used for proxy challenges.
func (s *Session) ProxyCredentials() *Credentials { return s.proxyCreds }

// Get returns a session and refreshes its activity timestamp.
func (m *SessionManager) Get(id string) (*Session, error) {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return nil, NewError(CodeNotFound, "session %q not found", id)
	}
	s.Touch()
	return s, nil
}

// CountOwned returns the number of non-ephemeral sessions owned by owner.
func (m *SessionManager) CountOwned(owner string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, s := range m.sessions {
		if s.Owner == owner && !s.Ephemeral {
			n++
		}
	}
	return n
}

// CheckURL applies the engine's URL policy and the session's host
// restriction (tenants) to a navigation target.
func (s *Session) CheckURL(ctx context.Context, raw string) error {
	if err := s.engine.policy.Check(ctx, raw); err != nil {
		return err
	}
	for _, list := range s.allowedHosts() {
		if len(list) == 0 {
			continue
		}
		if err := urlpolicy.CheckHosts(raw, list); err != nil {
			return WrapError(CodeURLDenied, err, "url denied")
		}
	}
	return nil
}

// allowedHosts returns the host lists of the session. They are read under the lock because a session that starts
// from a ready page gets them after its page exists, and that page's listeners read them.
func (s *Session) allowedHosts() [][]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Options.AllowedHosts
}

// RestrictsHosts reports whether the session carries a host allow-list.
func (s *Session) RestrictsHosts() bool {
	for _, list := range s.allowedHosts() {
		if len(list) > 0 {
			return true
		}
	}
	return false
}

// safePathSegment reduces a name to characters safe in a directory name.
func safePathSegment(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "tenant"
	}
	return b.String()
}

// List returns all sessions sorted by creation time.
func (m *SessionManager) List(includeEphemeral bool) []*Session {
	m.mu.RLock()
	out := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		if s.Ephemeral && !includeEphemeral {
			continue
		}
		out = append(out, s)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// Close closes a session and disposes its browser context.
func (m *SessionManager) Close(id, reason string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return NewError(CodeNotFound, "session %q not found", id)
	}
	s.close(reason)
	return nil
}

// CloseAll closes every session.
func (m *SessionManager) CloseAll(reason string) int {
	m.mu.Lock()
	all := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		all = append(all, s)
	}
	m.sessions = map[string]*Session{}
	m.mu.Unlock()
	for _, s := range all {
		s.close(reason)
	}
	return len(all)
}

// Touch refreshes the activity timestamp.
func (s *Session) Touch() {
	s.mu.Lock()
	s.lastActivity = time.Now()
	s.mu.Unlock()
}

// LastActivity returns the last activity time.
func (s *Session) LastActivity() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastActivity
}

// TTL returns the idle TTL.
func (s *Session) TTL() time.Duration { return s.ttl }

// SetTTL changes the idle TTL within the configured maximum.
func (s *Session) SetTTL(d time.Duration) {
	max := s.engine.sessions.MaxTTL.Std()
	if d > max {
		d = max
	}
	if d <= 0 {
		return
	}
	s.mu.Lock()
	s.ttl = d
	s.lastActivity = time.Now()
	s.mu.Unlock()
}

// Instance returns the browser process hosting the session.
func (s *Session) Instance() *Instance { return s.inst }

// BrowserContextID returns the Chromium browser context id.
func (s *Session) BrowserContextID() cdp.BrowserContextID { return s.bctxID }

// DownloadDir returns the directory holding downloads of this session.
func (s *Session) DownloadDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.downloadDir
}

// Closed reports whether the session has been closed.
func (s *Session) Closed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.closed
}

// Info returns the JSON view.
func (s *Session) Info() SessionInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return SessionInfo{
		ID:           s.ID,
		Name:         s.Name,
		Owner:        s.Owner,
		Node:         s.engine.Sessions.node,
		CreatedAt:    s.CreatedAt,
		LastActivity: s.lastActivity,
		ExpiresAt:    s.lastActivity.Add(s.ttl),
		TTLMs:        s.ttl.Milliseconds(),
		PageCount:    len(s.order),
		Pages:        append([]string{}, s.order...),
		Instance:     s.inst.ID,
		ContextID:    string(s.bctxID),
		Proxy:        redactProxy(s.Options.Proxy),
		Metadata:     s.Options.Metadata,
		Ephemeral:    s.Ephemeral,
		Closed:       s.closed,
	}
}

// Pages returns the open pages in creation order.
func (s *Session) Pages() []*Page {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Page, 0, len(s.order))
	for _, id := range s.order {
		if p, ok := s.pages[id]; ok {
			out = append(out, p)
		}
	}
	return out
}

// Page returns a page by id.
func (s *Session) Page(id string) (*Page, error) {
	s.mu.RLock()
	p, ok := s.pages[id]
	s.mu.RUnlock()
	if !ok {
		return nil, NewError(CodeNotFound, "page %q not found in session %q", id, s.ID)
	}
	if p.Dead() {
		return nil, NewError(CodeSessionClosed, "page %q is closed: %s", id, p.deadReason())
	}
	s.Touch()
	return p, nil
}

// FirstPage returns the oldest open page or an error.
func (s *Session) FirstPage() (*Page, error) {
	pages := s.Pages()
	if len(pages) == 0 {
		return nil, NewError(CodeNotFound, "session %q has no pages", s.ID)
	}
	return pages[0], nil
}

// ClosePage closes one page.
func (s *Session) ClosePage(id string) error {
	s.mu.Lock()
	p, ok := s.pages[id]
	if ok {
		delete(s.pages, id)
		for i, pid := range s.order {
			if pid == id {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
	}
	s.mu.Unlock()
	if !ok {
		return NewError(CodeNotFound, "page %q not found in session %q", id, s.ID)
	}
	p.close("closed by client")
	return nil
}

func (s *Session) close(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.closeReason = reason
	pages := make([]*Page, 0, len(s.pages)+1)
	for _, p := range s.pages {
		pages = append(pages, p)
	}
	if s.ready != nil {
		pages = append(pages, s.ready)
		s.ready = nil
	}
	s.pages = map[string]*Page{}
	s.order = nil
	dir := s.downloadDir
	s.mu.Unlock()
	for _, p := range pages {
		p.close(reason)
	}
	s.dispose(dir)
	if !s.Ephemeral {
		s.engine.log.Info("session closed", "session", s.ID, "reason", reason)
	}
}

// dispose throws the browser context of the session away and removes the downloads that were made in it.
func (s *Session) dispose(downloads string) {
	if s.inst.healthy.Load() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, _ = chromedp.CallBrowser(ctxWithParent(ctx, s.inst.ctx), target.DisposeBrowserContext, target.DisposeBrowserContextParams{BrowserContextID: s.bctxID})
		cancel()
	}
	if downloads != "" && downloads != s.engine.downloadDir {
		_ = os.RemoveAll(downloads)
	}
}

// ctxWithParent returns a chromedp context derived from parent whose deadline
// is bounded by bound.
func ctxWithParent(bound context.Context, parent context.Context) context.Context {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-bound.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx
}

func ptr[T any](v T) *T { return &v }

func randomID(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))[:n]
	}
	return hex.EncodeToString(b)[:n]
}
