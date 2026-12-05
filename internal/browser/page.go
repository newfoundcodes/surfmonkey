package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/heapprofiler"
	cdpio "github.com/chromedp/cdproto/io"
	cdplog "github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/performance"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/cdproto/tracing"
	"github.com/chromedp/chromedp"
	"go.opentelemetry.io/otel/trace"
)

// PageOptions configure a new page.
type PageOptions struct {
	Emulation     *EmulationOptions `json:"emulation,omitempty" doc:"Emulation applied to the page on top of the session defaults."`
	DialogPolicy  *DialogPolicy     `json:"dialogPolicy,omitempty" doc:"How JavaScript dialogs are handled automatically. Defaults to accept."`
	RecordNetwork *bool             `json:"recordNetwork,omitempty" doc:"Buffer network activity (default true)."`
	RecordConsole *bool             `json:"recordConsole,omitempty" doc:"Buffer console messages (default true)."`
	URL           string            `json:"url,omitempty" doc:"Navigate to this URL right after creating the page."`
	Navigate      *NavigateOptions  `json:"navigate,omitempty" doc:"Full navigation options used when url is set."`

	// ID reuses a page id (snapshot restore); clients cannot set it.
	ID string `json:"-"`
}

// PageInfoSummary is the JSON view of a page.
type PageInfoSummary struct {
	ID            string    `json:"id" doc:"Page id." example:"pg_8c1d2e3f4a5b"`
	SessionID     string    `json:"sessionId" doc:"Owning session."`
	TargetID      string    `json:"targetId" doc:"Chromium target id."`
	URL           string    `json:"url" doc:"Current URL."`
	Title         string    `json:"title,omitempty" doc:"Current title."`
	CreatedAt     time.Time `json:"createdAt" doc:"Creation time."`
	Viewport      Viewport  `json:"viewport" doc:"Current viewport."`
	ConsoleCount  int       `json:"consoleCount" doc:"Buffered console messages."`
	NetworkCount  int       `json:"networkCount" doc:"Buffered network requests."`
	DialogCount   int       `json:"dialogCount" doc:"Recorded dialogs."`
	DownloadCount int       `json:"downloadCount" doc:"Recorded downloads."`
	Intercepting  bool      `json:"intercepting" doc:"Network interception is active."`
	RuleCount     int       `json:"interceptRuleCount" doc:"Active interception rules."`
	Closed        bool      `json:"closed,omitempty" doc:"Page is closed."`
	OpenerID      string    `json:"openerId,omitempty" doc:"Page that opened this one (popups and target=_blank links)."`
	PopupCount    int       `json:"popupCount,omitempty" doc:"Pages this page has opened."`
}

type subscriber struct {
	id int
	ch chan Event
}

// Page is a browser tab.
type Page struct {
	ID        string
	CreatedAt time.Time

	session *Session
	engine  *Engine
	inst    *Instance
	ctx     context.Context
	cancel  context.CancelFunc
	tid     target.ID
	frameID cdp.FrameID

	// mu serialises operations on the tab.
	mu sync.Mutex

	// evMu protects everything below that the event listener writes.
	evMu          sync.Mutex
	seq           int64
	console       []ConsoleEntry
	network       []*NetworkEntry
	netIndex      map[network.RequestID]*NetworkEntry
	websockets    []*WebSocketEntry
	wsIndex       map[network.RequestID]*WebSocketEntry
	dialogs       []DialogEntry
	downloads     []*DownloadEntry
	downloadIndex map[string]*DownloadEntry
	lifecycle     map[cdp.LoaderID]map[string]time.Time
	loaders       []cdp.LoaderID
	currentLoader cdp.LoaderID
	inflight      map[network.RequestID]struct{}
	lastActivity  time.Time
	url           string
	title         string
	history       []string
	mainResponse  map[cdp.LoaderID]*network.Response
	redirects     map[cdp.LoaderID][]RedirectHop
	// oversize counts responses that exceeded limits.maxResourceBytes and
	// stripped the requests sent without credentials (security.egress).
	oversize      int
	stripped      int
	traceChunks   []json.RawMessage
	traceDone     chan struct{}
	subscribers   map[int]*subscriber
	subSeq        int
	recordNetwork bool
	recordConsole bool
	frames        frameState
	openerID      string
	popups        []*Page
	popupSeq      int
	// temporary marks helper pages opened for internal work.
	temporary      bool
	heapChunks     []string
	heapCollecting bool
	screencast     *screencastState

	dialogPolicy DialogPolicy

	intercept interceptState

	stateMu         sync.Mutex
	emulation       EmulationOptions
	viewport        Viewport
	injectedScripts map[string]page.ScriptIdentifier
	recording       bool
	coverage        coverageState
	recordingStream cdpio.StreamHandle
	tracingActive   bool

	dead       atomic.Bool
	deadMsg    string
	closedOnce sync.Once
}

// NewPage opens a tab in the session.
func (s *Session) NewPage(ctx context.Context, opts PageOptions) (*Page, error) {
	return s.newPage(ctx, opts, "", nil)
}

// newPage creates a Page for a new tab, or adopts the existing target tid
// (a popup opened by opener) when tid is set. A session that started from a
// ready page (browser.warmPages) opens that page first.
func (s *Session) newPage(ctx context.Context, opts PageOptions, tid target.ID, opener *Page) (*Page, error) {
	if err := s.checkRoom(); err != nil {
		return nil, err
	}
	if tid == "" {
		if p, err := s.takeReady(opts); p != nil || err != nil {
			return p, err
		}
	}
	p, err := s.openPage(ctx, opts, tid, opener)
	if err != nil {
		return nil, err
	}
	if err := s.register(p, opener); err != nil {
		return nil, err
	}
	return p, nil
}

// checkRoom refuses a new page when the session, its browser process or the
// process hosting it cannot take one.
func (s *Session) checkRoom() error {
	s.mu.RLock()
	closed := s.closed
	count := len(s.order)
	s.mu.RUnlock()
	if closed {
		return NewError(CodeSessionClosed, "session %q is closed", s.ID)
	}
	limit := s.engine.sessions.MaxPagesPerSession
	if s.Options.MaxPages > 0 && s.Options.MaxPages < limit {
		limit = s.Options.MaxPages
	}
	if count >= limit {
		return NewError(CodeLimitExceeded, "page limit reached for session (%d)", limit)
	}
	if !s.inst.healthy.Load() {
		return NewError(CodeBrowserUnavailable, "browser process hosting the session is not available")
	}
	if max := s.engine.cfg.MaxPagesPerBrowser; max > 0 && int(s.inst.openPages.Load()) >= max {
		return NewError(CodeLimitExceeded, "the browser process hosting this session is at its page limit (%d)", max)
	}
	return nil
}

// openPage makes a tab in the browser context of the session, or attaches to
// the existing target tid (a popup of opener), and sets it up. The page is not
// yet part of the session or counted against the browser process: register
// does that, so a page can be made ahead of the request that will use it.
func (s *Session) openPage(ctx context.Context, opts PageOptions, tid target.ID, opener *Page) (*Page, error) {
	pageID := opts.ID
	if pageID == "" {
		pageID = s.engine.nextID("pg")
	}
	p := &Page{
		ID:              pageID,
		CreatedAt:       time.Now(),
		session:         s,
		engine:          s.engine,
		inst:            s.inst,
		netIndex:        map[network.RequestID]*NetworkEntry{},
		downloadIndex:   map[string]*DownloadEntry{},
		lifecycle:       map[cdp.LoaderID]map[string]time.Time{},
		inflight:        map[network.RequestID]struct{}{},
		mainResponse:    map[cdp.LoaderID]*network.Response{},
		redirects:       map[cdp.LoaderID][]RedirectHop{},
		subscribers:     map[int]*subscriber{},
		injectedScripts: map[string]page.ScriptIdentifier{},
		dialogPolicy:    DialogPolicy{Action: "accept"},
		recordNetwork:   true,
		recordConsole:   true,
		lastActivity:    time.Now(),
	}
	if s.Options.DialogPolicy != nil {
		p.dialogPolicy = *s.Options.DialogPolicy
	}
	if opts.DialogPolicy != nil {
		p.dialogPolicy = *opts.DialogPolicy
	}
	if s.Options.RecordNetwork != nil {
		p.recordNetwork = *s.Options.RecordNetwork
	}
	if opts.RecordNetwork != nil {
		p.recordNetwork = *opts.RecordNetwork
	}
	if s.Options.RecordConsole != nil {
		p.recordConsole = *s.Options.RecordConsole
	}
	if opts.RecordConsole != nil {
		p.recordConsole = *opts.RecordConsole
	}

	ctxOpts := []chromedp.ContextOption{chromedp.WithListener(p.onEvent)}
	if tid != "" {
		// Adopting an existing target: it already lives in the session's
		// browser context, so only the target id is passed.
		ctxOpts = append(ctxOpts, chromedp.WithTargetID(tid))
		if opener != nil {
			p.openerID = opener.ID
		}
	} else {
		ctxOpts = append(ctxOpts, chromedp.WithExistingBrowserContext(s.bctxID), chromedp.WithNewWindow(false))
	}
	pctx, pcancel := chromedp.NewContext(s.inst.ctx, ctxOpts...)
	p.ctx = pctx
	p.cancel = pcancel

	// The first Do binds the tab's lifetime to the context it receives, so it
	// must be the long-lived page context. The timeout is enforced from the
	// outside instead.
	attached := make(chan error, 1)
	go func() { attached <- chromedp.Do(pctx) }()
	select {
	case err := <-attached:
		if err != nil {
			pcancel()
			return nil, WrapError(CodeBrowserUnavailable, err, "open page")
		}
	case <-time.After(s.engine.cfg.StartupTimeout.Std()):
		pcancel()
		return nil, NewError(CodeBrowserUnavailable, "page did not open within %s", s.engine.cfg.StartupTimeout)
	case <-ctx.Done():
		pcancel()
		return nil, WrapError(CodeCanceled, ctx.Err(), "open page")
	}
	attachCtx, cancel := context.WithTimeout(pctx, s.engine.cfg.StartupTimeout.Std())
	defer cancel()
	c := chromedp.FromContext(pctx)
	if c == nil || c.Target == nil {
		pcancel()
		return nil, NewError(CodeBrowserUnavailable, "page target missing after attach")
	}
	p.tid = c.Target.TargetID
	p.frameID = cdp.FrameID(p.tid)

	if err := p.init(attachCtx, opts); err != nil {
		pcancel()
		if s.inst.ctx.Err() != nil || !s.inst.healthy.Load() || ctx.Err() == nil && errors.Is(err, context.Canceled) {
			return nil, WrapError(CodeBrowserUnavailable, err, "browser process exited while the page was being opened")
		}
		return nil, err
	}
	if tid != "" {
		// The adopted target may have navigated before the listener was
		// installed; seed the URL and title from the target itself.
		if info, err := chromedp.CallBrowser(ctxWithParent(attachCtx, s.inst.ctx), target.GetTargetInfo, target.GetTargetInfoParams{TargetID: tid}); err == nil && info.TargetInfo != nil {
			p.evMu.Lock()
			if p.url == "" {
				p.url = info.TargetInfo.URL
				if p.url != "" {
					p.history = append(p.history, p.url)
				}
			}
			if p.title == "" {
				p.title = info.TargetInfo.Title
			}
			p.evMu.Unlock()
		}
	}
	return p, nil
}

// register makes a page that openPage made a page of the session and counts it
// against the browser process. opener is the page that opened it, for popups.
func (s *Session) register(p *Page, opener *Page) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		p.cancel()
		return NewError(CodeSessionClosed, "session %q is closed", s.ID)
	}
	s.pages[p.ID] = p
	s.order = append(s.order, p.ID)
	s.lastActivity = time.Now()
	s.mu.Unlock()

	s.inst.mu.Lock()
	s.inst.pages[p.tid] = p
	s.inst.mu.Unlock()
	s.inst.pagesOpened.Add(1)
	s.inst.openPages.Add(1)
	s.engine.Stats.PagesOpened.Add(1)

	go func() {
		<-p.ctx.Done()
		p.markDead("page context ended")
	}()
	if opener != nil {
		opener.evMu.Lock()
		opener.popups = append(opener.popups, p)
		opener.popupSeq++
		if len(opener.popups) > 100 {
			opener.popups = opener.popups[len(opener.popups)-100:]
		}
		opener.publish(opener.nextSeq(), "popup", map[string]any{"pageId": p.ID, "targetId": string(p.tid), "url": p.CurrentURL()})
		opener.evMu.Unlock()
	}
	return nil
}

// takeReady turns the blank page that came with the context of the session
// into the page opts describe, or returns nil, nil when the session has none
// or opts ask for what a ready page was not made with (its own id, or what is
// recorded). The page was set up like any other, with the defaults of the
// server; what is left is what only the request knows: its emulation, its
// dialog policy and the restriction of the session to some hosts.
func (s *Session) takeReady(opts PageOptions) (*Page, error) {
	s.mu.Lock()
	p := s.ready
	if p == nil || opts.ID != "" || opts.RecordNetwork != nil || opts.RecordConsole != nil {
		s.mu.Unlock()
		return nil, nil
	}
	s.ready = nil
	s.mu.Unlock()
	if p.dead.Load() || p.ctx.Err() != nil || !s.inst.healthy.Load() {
		// The browser lost the tab while it waited; the context is still the session's own, so a page of the
		// ordinary way takes its place.
		p.cancel()
		return nil, nil
	}
	now := time.Now()
	p.CreatedAt = now
	p.evMu.Lock()
	p.lastActivity = now
	if s.Options.DialogPolicy != nil {
		p.dialogPolicy = *s.Options.DialogPolicy
	}
	if opts.DialogPolicy != nil {
		p.dialogPolicy = *opts.DialogPolicy
	}
	p.evMu.Unlock()
	ctx, cancel := context.WithTimeout(p.ctx, s.engine.cfg.StartupTimeout.Std())
	defer cancel()
	if opts.Emulation != nil {
		if err := p.applyEmulation(ctx, *opts.Emulation); err != nil {
			p.cancel()
			return nil, err
		}
	}
	// Tenants and keys that are limited to some hosts need the URL policy on the documents of the page, which
	// the default setup of a page only turns on when the server has a policy of its own.
	if s.RestrictsHosts() {
		p.intercept.mu.Lock()
		changed := !p.intercept.policy
		p.intercept.policy = true
		p.intercept.mu.Unlock()
		if changed {
			if err := p.syncIntercept(ctx); err != nil {
				p.cancel()
				return nil, err
			}
		}
	}
	if err := s.register(p, nil); err != nil {
		return nil, err
	}
	return p, nil
}

// adoptPopup attaches to a target that one of the session's pages opened
// (window.open, target=_blank, form target). It runs off the event loop.
func (s *Session) adoptPopup(info *target.Info, opener *Page) {
	ctx, cancel := context.WithTimeout(context.Background(), s.engine.cfg.StartupTimeout.Std())
	defer cancel()
	p, err := s.newPage(ctx, PageOptions{}, info.TargetID, opener)
	if err != nil {
		s.engine.log.Warn("popup not adopted", "session", s.ID, "opener", opener.ID, "url", info.URL, "error", err)
		// Do not leave orphan tabs behind when the page limit is reached.
		_, _ = chromedp.CallBrowser(ctxWithParent(ctx, s.inst.ctx), target.CloseTarget, target.CloseTargetParams{TargetID: info.TargetID})
		return
	}
	s.engine.log.Debug("popup adopted", "session", s.ID, "opener", opener.ID, "page", p.ID, "url", info.URL)
}

// Popups lists the pages this page opened, oldest first.
func (p *Page) Popups() []*Page {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	out := make([]*Page, 0, len(p.popups))
	for _, c := range p.popups {
		if !c.dead.Load() {
			out = append(out, c)
		}
	}
	return out
}

// PopupCount returns how many popups this page has opened so far, including
// closed ones; WaitForPopup uses it as a cursor.
func (p *Page) PopupCount() int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.popupSeq
}

// WaitForPopup blocks until the page has opened more than after popups and
// returns the newest one. Pass the PopupCount observed before an action to
// wait for the popup that action opens, or 0 for any popup.
func (p *Page) WaitForPopup(ctx context.Context, after int, timeout time.Duration) (*Page, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if max := p.engine.lim().MaxWaitTimeout.Std(); max > 0 && timeout > max {
		return nil, NewError(CodeInvalidArgument, "timeout exceeds the maximum of %s", max)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		p.evMu.Lock()
		var found *Page
		if p.popupSeq > after && len(p.popups) > 0 {
			found = p.popups[len(p.popups)-1]
		}
		p.evMu.Unlock()
		if found != nil {
			return found, nil
		}
		if p.dead.Load() {
			return nil, NewError(CodeSessionClosed, "page is closed: %s", p.deadReason())
		}
		select {
		case <-ctx.Done():
			return nil, waitErr(ctx, "a popup")
		case <-ticker.C:
		}
	}
}

// init enables the domains the page relies on and applies default emulation.
func (p *Page) init(ctx context.Context, opts PageOptions) error {
	t := chromedp.FromContext(p.ctx).Target
	steps := []struct {
		cmd    string
		params any
	}{
		{page.SetLifecycleEventsEnabled.Method, page.SetLifecycleEventsEnabledParams{Enabled: true}},
		{performance.Enable.Method, performance.EnableParams{}},
		{page.AddScriptToEvaluateOnNewDocument.Method, page.AddScriptToEvaluateOnNewDocumentParams{Source: jsLCPObserver}},
	}
	for _, st := range steps {
		var res json.RawMessage
		if err := t.Call(ctx, st.cmd, st.params, &res); err != nil {
			p.engine.log.Debug("page init step failed", "method", st.cmd, "error", err)
		}
	}
	cfg := p.engine.cfg
	vp := Viewport{Width: cfg.DefaultViewport.Width, Height: cfg.DefaultViewport.Height, DeviceScaleFactor: cfg.DefaultViewport.DeviceScaleFactor, Mobile: cfg.DefaultViewport.Mobile}
	if err := p.setViewport(ctx, vp); err != nil {
		return WrapError(CodeInternal, err, "apply default viewport")
	}
	defaults := EmulationOptions{}
	if cfg.DefaultTimezone != "" {
		defaults.Timezone = cfg.DefaultTimezone
	}
	if cfg.DefaultLocale != "" {
		defaults.Locale = cfg.DefaultLocale
	}
	if len(cfg.BlockedURLs) > 0 {
		defaults.BlockURLs = cfg.BlockedURLs
	}
	if cfg.Language != "" {
		defaults.AcceptLanguage = cfg.Language
	}
	if err := p.applyEmulation(ctx, defaults); err != nil {
		return err
	}
	if p.session.Options.Emulation != nil {
		if err := p.applyEmulation(ctx, *p.session.Options.Emulation); err != nil {
			return err
		}
	}
	if opts.Emulation != nil {
		if err := p.applyEmulation(ctx, *opts.Emulation); err != nil {
			return err
		}
	}
	// Enforce the URL policy on documents (navigations, redirects, frames)
	// and answer proxy authentication challenges for the session.
	if _, ok := p.engine.policy.(allowAll); !ok || p.session.RestrictsHosts() {
		p.intercept.policy = true
	}
	if p.egressActive() {
		p.intercept.egressOn = true
		p.intercept.response = p.responseStage()
	}
	if creds := p.session.proxyCreds; creds != nil {
		p.intercept.proxyAuth = creds
	}
	if p.intercept.policy || p.intercept.proxyAuth != nil || p.intercept.egressOn {
		if err := p.syncIntercept(ctx); err != nil {
			return err
		}
	}
	return nil
}

// Session returns the owning session.
func (p *Page) Session() *Session { return p.session }

// TargetID returns the Chromium target id.
func (p *Page) TargetID() target.ID { return p.tid }

// Context returns the chromedp context of the tab.
func (p *Page) Context() context.Context { return p.ctx }

// Dead reports whether the page is gone.
func (p *Page) Dead() bool { return p.dead.Load() }

func (p *Page) deadReason() string {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.deadMsg
}

// crashed reports whether the page died without anyone asking for it to be closed.
func (p *Page) crashed() bool {
	switch p.deadReason() {
	case "browser process exited", "renderer crashed", "page context ended":
		return true
	}
	return false
}

func (p *Page) markDead(reason string) {
	if !p.dead.CompareAndSwap(false, true) {
		return
	}
	p.evMu.Lock()
	p.deadMsg = reason
	subs := p.subscribers
	p.subscribers = map[int]*subscriber{}
	p.evMu.Unlock()
	for _, s := range subs {
		close(s.ch)
	}
	p.inst.mu.Lock()
	if _, ok := p.inst.pages[p.tid]; ok {
		delete(p.inst.pages, p.tid)
		p.inst.openPages.Add(-1)
	}
	p.inst.mu.Unlock()
	p.engine.maybeRecycle(p.inst)
}

// close closes the tab.
func (p *Page) close(reason string) {
	p.closedOnce.Do(func() {
		p.markDead(reason)
		p.cancel()
	})
}

// Close closes the tab and removes it from the session.
func (p *Page) Close() error {
	return p.session.ClosePage(p.ID)
}

// Summary returns the JSON view.
func (p *Page) Summary() PageInfoSummary {
	p.evMu.Lock()
	url, title := p.url, p.title
	cc, nc, dc, dlc := len(p.console), len(p.network), len(p.dialogs), len(p.downloads)
	popups := len(p.popups)
	p.evMu.Unlock()
	p.stateMu.Lock()
	vp := p.viewport
	p.stateMu.Unlock()
	p.intercept.mu.Lock()
	rules := len(p.intercept.rules)
	enabled := p.intercept.enabled
	p.intercept.mu.Unlock()
	return PageInfoSummary{
		ID:            p.ID,
		SessionID:     p.session.ID,
		TargetID:      string(p.tid),
		URL:           url,
		Title:         title,
		CreatedAt:     p.CreatedAt,
		Viewport:      vp,
		ConsoleCount:  cc,
		NetworkCount:  nc,
		DialogCount:   dc,
		DownloadCount: dlc,
		Intercepting:  enabled,
		RuleCount:     rules,
		Closed:        p.dead.Load(),
		OpenerID:      p.openerID,
		PopupCount:    popups,
	}
}

// Do runs fn with exclusive access to the tab. The context passed to fn is
// derived from the tab context, bounded by the caller context and timeout.
func (p *Page) Do(ctx context.Context, timeout time.Duration, fn func(ctx context.Context) error) error {
	if p.dead.Load() {
		return NewError(CodeSessionClosed, "page is closed: %s", p.deadReason())
	}
	// Acquire the tab lock without blocking forever when the caller gives up.
	acquired := make(chan struct{})
	go func() {
		p.mu.Lock()
		close(acquired)
	}()
	select {
	case <-acquired:
	case <-ctx.Done():
		go func() {
			<-acquired
			p.mu.Unlock()
		}()
		return WrapError(CodeTimeout, ctx.Err(), "waiting for the page to become available")
	}
	defer p.mu.Unlock()
	if p.dead.Load() {
		return NewError(CodeSessionClosed, "page is closed: %s", p.deadReason())
	}
	p.session.Touch()
	opCtx, cancel := p.opContext(ctx, timeout)
	defer cancel()
	err := fn(opCtx)
	if err != nil {
		p.engine.Stats.Errors.Add(1)
		return p.classify(ctx, opCtx, timeout, err)
	}
	return err
}

// classify maps the error of a failed operation to what really happened:
// the client gave up, the browser process died, or the budget ran out.
func (p *Page) classify(ctx, opCtx context.Context, timeout time.Duration, err error) error {
	if ctx != nil && ctx.Err() != nil && opCtx.Err() != nil {
		return WrapError(CodeTimeout, err, "operation aborted")
	}
	if TargetGone(err) && p.inst.healthy.Load() {
		// The browser ended the tab without the context of the page ending with it, as a popup that closes
		// itself does. Nothing else tells the server, so the first command that finds out says so for all.
		p.markDead("closed by the page")
	}
	if p.dead.Load() || p.ctx.Err() != nil || !p.inst.healthy.Load() {
		var typed *Error
		if errors.As(err, &typed) && typed.Code == CodeSessionClosed {
			return err
		}
		if p.dead.Load() && p.inst.healthy.Load() && !p.crashed() {
			// Someone closed the page or its session while the operation ran: that is a conflict with
			// that request, not a browser that went away.
			return WrapError(CodeSessionClosed, err, "page was closed during the operation: %s", p.deadReason())
		}
		return WrapError(CodeBrowserUnavailable, err, "the browser process hosting the page exited during the operation")
	}
	var typed *Error
	if errors.As(err, &typed) && (typed.Code == CodeTimeout || typed.Code == CodeCanceled) {
		return err
	}
	if errors.Is(opCtx.Err(), context.DeadlineExceeded) {
		// The operation's own budget ran out while the tab is alive: a
		// timeout, whatever the underlying call reported.
		return WrapError(CodeTimeout, err, "operation timed out after %s", timeout)
	}
	return err
}

// opContext derives an operation context from the tab context.
func (p *Page) opContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	var opCtx context.Context
	var cancel context.CancelFunc
	if timeout > 0 {
		opCtx, cancel = context.WithTimeout(p.ctx, timeout)
	} else {
		opCtx, cancel = context.WithCancel(p.ctx)
	}
	if parent != nil {
		// The operation context descends from the page's context (so the
		// tab outlives the request), but the caller's trace span travels
		// with the operation so browser spans nest under the request.
		opCtx = trace.ContextWithSpan(opCtx, trace.SpanFromContext(parent))
		stop := context.AfterFunc(parent, cancel)
		return opCtx, func() { stop(); cancel() }
	}
	return opCtx, cancel
}

// target returns the chromedp target of the page.
func (p *Page) target() *chromedp.Target {
	return chromedp.FromContext(p.ctx).Target
}

// call sends a typed CDP command on the tab.
func call[P, R any](ctx context.Context, p *Page, cmd cdp.Command[P, R], params P) (R, error) {
	return cdp.Call(ctx, p.target(), cmd, params)
}

// nextSeq returns the next event sequence number. Callers hold evMu.
func (p *Page) nextSeq() int64 {
	p.seq++
	return p.seq
}

// publish fans an event out to subscribers. Callers hold evMu.
func (p *Page) publish(seq int64, typ string, data any) {
	if len(p.subscribers) == 0 {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	ev := Event{Seq: seq, Type: typ, Timestamp: time.Now(), Data: raw}
	for _, s := range p.subscribers {
		select {
		case s.ch <- ev:
		default:
			// Slow subscriber: drop the event rather than block the browser loop.
		}
	}
}

// Subscribe registers an SSE subscriber. The returned function unsubscribes.
func (p *Page) Subscribe() (<-chan Event, func(), error) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	if p.dead.Load() {
		return nil, nil, NewError(CodeSessionClosed, "page is closed")
	}
	max := p.engine.sessions.MaxEventSubscribers
	if max > 0 && len(p.subscribers) >= max {
		return nil, nil, NewError(CodeLimitExceeded, "too many event subscribers for this page (%d)", max)
	}
	size := p.engine.sessions.EventBufferSize
	if size <= 0 {
		size = 128
	}
	p.subSeq++
	s := &subscriber{id: p.subSeq, ch: make(chan Event, size)}
	p.subscribers[s.id] = s
	unsub := func() {
		p.evMu.Lock()
		if cur, ok := p.subscribers[s.id]; ok && cur == s {
			delete(p.subscribers, s.id)
			close(s.ch)
		}
		p.evMu.Unlock()
	}
	return s.ch, unsub, nil
}

// onEvent runs on the target loop. It must return quickly and run no command.
func (p *Page) onEvent(ev any) {
	defer func() {
		if r := recover(); r != nil {
			p.engine.log.Error("page event listener panicked", "page", p.ID, "event", fmt.Sprintf("%T", ev), "panic", r, "stack", string(debug.Stack()))
		}
	}()
	now := time.Now()
	switch e := ev.(type) {
	case *runtime.EventConsoleAPICalled:
		p.evMu.Lock()
		p.lastActivity = now
		if p.recordConsole {
			entry := ConsoleEntry{Seq: p.nextSeq(), Type: string(e.Type), Text: consoleText(e.Args), Timestamp: now}
			if args, err := json.Marshal(summarizeArgs(e.Args)); err == nil {
				entry.Args = args
			}
			if e.StackTrace != nil && len(e.StackTrace.CallFrames) > 0 {
				f := e.StackTrace.CallFrames[0]
				entry.URL, entry.Line, entry.Column = f.URL, f.LineNumber+1, f.ColumnNumber+1
				if st, err := json.Marshal(e.StackTrace.CallFrames); err == nil {
					entry.Stack = st
				}
			}
			p.appendConsole(entry)
			p.publish(entry.Seq, "console", entry)
		}
		p.evMu.Unlock()
	case *runtime.EventExceptionThrown:
		p.evMu.Lock()
		p.lastActivity = now
		if p.recordConsole && e.ExceptionDetails != nil {
			d := e.ExceptionDetails
			text := d.Text
			if d.Exception != nil && d.Exception.Description != "" {
				text = d.Exception.Description
			}
			entry := ConsoleEntry{Seq: p.nextSeq(), Type: "exception", Text: text, URL: d.URL, Line: d.LineNumber + 1, Column: d.ColumnNumber + 1, Timestamp: now}
			if d.StackTrace != nil {
				if st, err := json.Marshal(d.StackTrace.CallFrames); err == nil {
					entry.Stack = st
				}
			}
			p.appendConsole(entry)
			p.publish(entry.Seq, "exception", entry)
		}
		p.evMu.Unlock()
	case *cdplog.EventEntryAdded:
		if e.Entry == nil {
			return
		}
		p.evMu.Lock()
		if p.recordConsole {
			entry := ConsoleEntry{Seq: p.nextSeq(), Type: string(e.Entry.Level), Text: e.Entry.Text, URL: e.Entry.URL, Line: e.Entry.LineNumber, Source: string(e.Entry.Source), Timestamp: now}
			p.appendConsole(entry)
			p.publish(entry.Seq, "console", entry)
		}
		p.evMu.Unlock()
	case *network.EventRequestWillBeSent:
		p.onRequestWillBeSent(e, now)
	case *network.EventResponseReceived:
		p.onResponseReceived(e, now)
	case *network.EventDataReceived:
		p.onDataReceived(e)
	case *network.EventLoadingFinished:
		p.evMu.Lock()
		delete(p.inflight, e.RequestID)
		p.lastActivity = now
		if entry, ok := p.netIndex[e.RequestID]; ok {
			entry.Finished = true
			t := now
			entry.FinishedAt = &t
			entry.EncodedDataLength = int64(e.EncodedDataLength)
			entry.DurationMs = float64(now.Sub(entry.StartedAt).Microseconds()) / 1000
			p.publish(p.nextSeq(), "requestFinished", entry)
		}
		p.evMu.Unlock()
	case *network.EventLoadingFailed:
		p.evMu.Lock()
		delete(p.inflight, e.RequestID)
		p.lastActivity = now
		if entry, ok := p.netIndex[e.RequestID]; ok {
			entry.Finished, entry.Failed = true, true
			entry.Canceled = e.Canceled
			entry.ErrorText = e.ErrorText
			entry.BlockedReason = string(e.BlockedReason)
			t := now
			entry.FinishedAt = &t
			entry.DurationMs = float64(now.Sub(entry.StartedAt).Microseconds()) / 1000
			p.publish(p.nextSeq(), "requestFailed", entry)
		}
		p.evMu.Unlock()
	case *network.EventWebSocketCreated:
		p.evMu.Lock()
		p.lastActivity = now
		p.onWebSocketCreated(e, now)
		p.evMu.Unlock()
	case *network.EventWebSocketWillSendHandshakeRequest:
		p.evMu.Lock()
		p.onWebSocketHandshakeRequest(e)
		p.evMu.Unlock()
	case *network.EventWebSocketHandshakeResponseReceived:
		p.evMu.Lock()
		p.lastActivity = now
		p.onWebSocketHandshakeResponse(e, now)
		p.evMu.Unlock()
	case *network.EventWebSocketFrameSent:
		p.evMu.Lock()
		p.lastActivity = now
		p.onWebSocketFrame(e.RequestID, e.Response, "sent", now)
		p.evMu.Unlock()
	case *network.EventWebSocketFrameReceived:
		p.evMu.Lock()
		p.lastActivity = now
		p.onWebSocketFrame(e.RequestID, e.Response, "received", now)
		p.evMu.Unlock()
	case *network.EventWebSocketFrameError:
		p.evMu.Lock()
		p.onWebSocketError(e)
		p.evMu.Unlock()
	case *network.EventWebSocketClosed:
		p.evMu.Lock()
		p.onWebSocketClosed(e.RequestID, now)
		p.evMu.Unlock()
	case *network.EventRequestServedFromCache:
		p.evMu.Lock()
		if entry, ok := p.netIndex[e.RequestID]; ok {
			entry.FromCache = true
		}
		p.evMu.Unlock()
	case *page.EventLifecycleEvent:
		if e.FrameID != p.frameID {
			return
		}
		p.evMu.Lock()
		m, ok := p.lifecycle[e.LoaderID]
		if !ok {
			m = map[string]time.Time{}
			p.lifecycle[e.LoaderID] = m
			p.loaders = append(p.loaders, e.LoaderID)
			if len(p.loaders) > 32 {
				old := p.loaders[0]
				p.loaders = p.loaders[1:]
				delete(p.lifecycle, old)
				delete(p.mainResponse, old)
				delete(p.redirects, old)
			}
		}
		m[e.Name] = now
		if e.Name == "init" || e.Name == "commit" {
			p.currentLoader = e.LoaderID
		}
		p.publish(p.nextSeq(), "lifecycle", map[string]any{"name": e.Name, "loaderId": string(e.LoaderID), "frameId": string(e.FrameID)})
		p.evMu.Unlock()
	case *page.EventFrameNavigated:
		if e.Frame == nil || e.Frame.ID != p.frameID {
			return
		}
		p.evMu.Lock()
		p.url = e.Frame.URL
		if e.Frame.URLFragment != "" {
			p.url += e.Frame.URLFragment
		}
		p.history = append(p.history, p.url)
		if len(p.history) > 200 {
			p.history = p.history[len(p.history)-200:]
		}
		p.publish(p.nextSeq(), "navigation", map[string]any{"url": p.url, "loaderId": string(e.Frame.LoaderID), "type": string(e.Type)})
		p.evMu.Unlock()
	case *page.EventNavigatedWithinDocument:
		if e.FrameID != p.frameID {
			return
		}
		p.evMu.Lock()
		p.url = e.URL
		p.publish(p.nextSeq(), "navigation", map[string]any{"url": e.URL, "sameDocument": true})
		p.evMu.Unlock()
	case *page.EventJavascriptDialogOpening:
		p.onDialog(e, now)
	case *page.EventFrameAttached:
		p.evMu.Lock()
		p.publish(p.nextSeq(), "frame", map[string]any{"event": "attached", "frameId": string(e.FrameID), "parentFrameId": string(e.ParentFrameID)})
		p.evMu.Unlock()
	case *page.EventFrameDetached:
		p.evMu.Lock()
		p.publish(p.nextSeq(), "frame", map[string]any{"event": "detached", "frameId": string(e.FrameID), "reason": string(e.Reason)})
		p.evMu.Unlock()
	case *fetch.EventRequestPaused:
		go p.handlePaused(e)
	case *fetch.EventAuthRequired:
		go p.handleAuthRequired(e)
	case *tracing.EventDataCollected:
		p.evMu.Lock()
		for _, v := range e.Value {
			p.traceChunks = append(p.traceChunks, json.RawMessage(v))
		}
		p.evMu.Unlock()
	case *tracing.EventTracingComplete:
		p.evMu.Lock()
		if p.traceDone != nil {
			close(p.traceDone)
			p.traceDone = nil
		}
		p.evMu.Unlock()
	case *css.EventStyleSheetAdded:
		if e.Header != nil {
			p.onStyleSheetAdded(e.Header.StyleSheetID, e.Header.SourceURL)
		}
	case *page.EventScreencastFrame:
		p.evMu.Lock()
		p.onScreencastFrame(e, now)
		p.evMu.Unlock()
	case *heapprofiler.EventAddHeapSnapshotChunk:
		p.evMu.Lock()
		if p.heapCollecting {
			p.heapChunks = append(p.heapChunks, e.Chunk)
		}
		p.evMu.Unlock()
	case *runtime.EventExecutionContextCreated:
		p.evMu.Lock()
		p.onExecutionContextCreated(e)
		p.evMu.Unlock()
	case *runtime.EventExecutionContextDestroyed:
		p.evMu.Lock()
		p.onExecutionContextDestroyed(e.ExecutionContextUniqueID)
		p.evMu.Unlock()
	case *runtime.EventExecutionContextsCleared:
		p.evMu.Lock()
		p.onExecutionContextsCleared()
		p.evMu.Unlock()
	case *target.EventTargetCrashed:
		p.markDead("renderer crashed")
	}
}

func (p *Page) appendConsole(entry ConsoleEntry) {
	max := p.engine.sessions.MaxConsoleEntries
	if max <= 0 {
		max = 500
	}
	p.console = append(p.console, entry)
	if len(p.console) > max {
		p.console = p.console[len(p.console)-max:]
	}
}

func (p *Page) onRequestWillBeSent(e *network.EventRequestWillBeSent, now time.Time) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	p.lastActivity = now
	p.inflight[e.RequestID] = struct{}{}
	// Redirect bookkeeping for the main document.
	if e.RedirectResponse != nil && e.Type == network.ResourceTypeDocument && e.FrameID == p.frameID {
		hop := RedirectHop{URL: e.RedirectResponse.URL, Status: int(e.RedirectResponse.Status)}
		if e.Request != nil {
			hop.Location = e.Request.URL
		}
		p.redirects[e.LoaderID] = append(p.redirects[e.LoaderID], hop)
	}
	if !p.recordNetwork || e.Request == nil {
		return
	}
	entry := &NetworkEntry{
		Seq:            p.nextSeq(),
		RequestID:      string(e.RequestID),
		URL:            e.Request.URL,
		Method:         e.Request.Method,
		ResourceType:   string(e.Type),
		RequestHeaders: headersToMap(e.Request.Headers),
		FrameID:        string(e.FrameID),
		DocumentURL:    e.DocumentURL,
		StartedAt:      now,
	}
	if e.Request.HasPostData {
		for _, pd := range e.Request.PostDataEntries {
			if pd != nil && len(pd.Bytes) > 0 {
				entry.PostData += string(pd.Bytes)
			}
		}
	}
	if e.Initiator != nil {
		entry.Initiator = string(e.Initiator.Type)
		entry.InitiatorURL = e.Initiator.URL
		if entry.InitiatorURL == "" && e.Initiator.Stack != nil && len(e.Initiator.Stack.CallFrames) > 0 {
			entry.InitiatorURL = e.Initiator.Stack.CallFrames[0].URL
		}
	}
	if e.RedirectResponse != nil {
		entry.RedirectedFrom = e.RedirectResponse.URL
		if prev, ok := p.netIndex[e.RequestID]; ok {
			prev.Finished = true
			prev.Status = int(e.RedirectResponse.Status)
			prev.StatusText = e.RedirectResponse.StatusText
			prev.ResponseHeaders = headersToMap(e.RedirectResponse.Headers)
			t := now
			prev.FinishedAt = &t
			prev.DurationMs = float64(now.Sub(prev.StartedAt).Microseconds()) / 1000
		}
	}
	p.netIndex[e.RequestID] = entry
	p.network = append(p.network, entry)
	max := p.engine.sessions.MaxNetworkEntries
	if max <= 0 {
		max = 1000
	}
	if len(p.network) > max {
		drop := p.network[:len(p.network)-max]
		for _, d := range drop {
			if cur, ok := p.netIndex[network.RequestID(d.RequestID)]; ok && cur == d {
				delete(p.netIndex, network.RequestID(d.RequestID))
			}
		}
		p.network = p.network[len(p.network)-max:]
	}
	p.publish(entry.Seq, "request", entry)
}

func (p *Page) onResponseReceived(e *network.EventResponseReceived, now time.Time) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	p.lastActivity = now
	if e.Response == nil {
		return
	}
	if e.Type == network.ResourceTypeDocument && e.FrameID == p.frameID {
		p.mainResponse[e.LoaderID] = e.Response
	}
	entry, ok := p.netIndex[e.RequestID]
	if !ok {
		return
	}
	entry.Status = int(e.Response.Status)
	entry.StatusText = e.Response.StatusText
	entry.ResponseHeaders = headersToMap(e.Response.Headers)
	entry.MimeType = e.Response.MimeType
	entry.RemoteIP = e.Response.RemoteIPAddress
	entry.Protocol = e.Response.Protocol
	entry.FromCache = entry.FromCache || e.Response.FromDiskCache || e.Response.FromPrefetchCache
	entry.FromServiceWorker = e.Response.FromServiceWorker
	if e.Response.Timing != nil {
		if b, err := json.Marshal(e.Response.Timing); err == nil {
			entry.Timing = b
		}
	}
	p.publish(p.nextSeq(), "response", entry)
}

func (p *Page) onDialog(e *page.EventJavascriptDialogOpening, now time.Time) {
	p.evMu.Lock()
	policy := p.dialogPolicy
	accept := policy.Action != "dismiss"
	entry := DialogEntry{Seq: p.nextSeq(), Type: string(e.Type), Message: e.Message, DefaultPrompt: e.DefaultPrompt, URL: e.URL, Accepted: accept, Timestamp: now}
	if accept && e.Type == page.DialogTypePrompt {
		entry.PromptText = policy.PromptText
		if entry.PromptText == "" {
			entry.PromptText = e.DefaultPrompt
		}
	}
	p.dialogs = append(p.dialogs, entry)
	max := p.engine.sessions.MaxDialogEntries
	if max <= 0 {
		max = 100
	}
	if len(p.dialogs) > max {
		p.dialogs = p.dialogs[len(p.dialogs)-max:]
	}
	p.publish(entry.Seq, "dialog", entry)
	p.evMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
		defer cancel()
		params := page.HandleJavaScriptDialogParams{Accept: accept}
		if accept && e.Type == page.DialogTypePrompt {
			params.PromptText = entry.PromptText
		}
		if _, err := call(ctx, p, page.HandleJavaScriptDialog, params); err != nil {
			p.engine.log.Debug("dialog not handled", "page", p.ID, "error", err)
		}
	}()
}

// onBrowserEvent routes browser level events to pages.
func (i *Instance) onBrowserEvent(ev any) {
	switch e := ev.(type) {
	case *target.EventTargetCreated:
		info := e.TargetInfo
		if info == nil || info.Type != "page" || info.OpenerID == "" {
			return
		}
		i.mu.Lock()
		opener := i.pages[info.OpenerID]
		_, known := i.pages[info.TargetID]
		i.mu.Unlock()
		if opener == nil || known || opener.dead.Load() {
			return
		}
		if info.BrowserContextID != "" && info.BrowserContextID != opener.session.bctxID {
			return
		}
		go opener.session.adoptPopup(info, opener)
	case *browser.EventDownloadWillBegin:
		i.mu.Lock()
		p := i.pages[target.ID(e.FrameID)]
		i.mu.Unlock()
		if p == nil {
			p = i.findPageByFrame(e.FrameID)
		}
		if p == nil {
			return
		}
		p.evMu.Lock()
		d := &DownloadEntry{GUID: e.GUID, URL: e.URL, SuggestedFilename: e.SuggestedFilename, State: "inProgress", StartedAt: time.Now()}
		p.downloads = append(p.downloads, d)
		p.downloadIndex[e.GUID] = d
		if len(p.downloads) > 100 {
			old := p.downloads[0]
			delete(p.downloadIndex, old.GUID)
			p.downloads = p.downloads[1:]
		}
		p.publish(p.nextSeq(), "download", d)
		p.evMu.Unlock()
	case *browser.EventDownloadProgress:
		i.mu.Lock()
		pages := make([]*Page, 0, len(i.pages))
		for _, p := range i.pages {
			pages = append(pages, p)
		}
		i.mu.Unlock()
		for _, p := range pages {
			p.evMu.Lock()
			d, ok := p.downloadIndex[e.GUID]
			if ok {
				d.TotalBytes = int64(e.TotalBytes)
				d.ReceivedBytes = int64(e.ReceivedBytes)
				d.State = string(e.State)
				if e.FilePath != "" {
					d.Path = e.FilePath
				} else if d.Path == "" && e.State == browser.DownloadProgressStateCompleted {
					d.Path = p.session.DownloadDir() + "/" + e.GUID
				}
				if e.State != browser.DownloadProgressStateInProgress {
					t := time.Now()
					d.FinishedAt = &t
				}
				p.publish(p.nextSeq(), "download", d)
			}
			p.evMu.Unlock()
			if ok {
				return
			}
		}
	}
}

// findPageByFrame locates the page owning a (possibly child) frame.
func (i *Instance) findPageByFrame(id cdp.FrameID) *Page {
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, p := range i.pages {
		if p.frameID == id {
			return p
		}
	}
	return nil
}

func headersToMap(h network.Headers) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		switch val := v.(type) {
		case string:
			out[k] = val
		default:
			out[k] = fmt.Sprint(val)
		}
	}
	return out
}

// consoleText renders console arguments as DevTools would.
func consoleText(args []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		parts = append(parts, remoteObjectText(a))
	}
	return strings.Join(parts, " ")
}

func remoteObjectText(a *runtime.RemoteObject) string {
	if a == nil {
		return ""
	}
	if a.Type == runtime.RemoteObjectTypeString && len(a.Value) > 0 {
		var s string
		if err := json.Unmarshal(a.Value, &s); err == nil {
			return s
		}
	}
	if len(a.Value) > 0 {
		return string(a.Value)
	}
	if a.Description != "" {
		return a.Description
	}
	if a.UnserializableValue != "" {
		return string(a.UnserializableValue)
	}
	return string(a.Type)
}

func summarizeArgs(args []*runtime.RemoteObject) []any {
	out := make([]any, 0, len(args))
	for _, a := range args {
		if a == nil {
			out = append(out, nil)
			continue
		}
		if len(a.Value) > 0 {
			out = append(out, json.RawMessage(a.Value))
			continue
		}
		if a.Preview != nil {
			props := map[string]any{}
			for _, pr := range a.Preview.Properties {
				props[pr.Name] = pr.Value
			}
			out = append(out, map[string]any{"type": a.Type, "subtype": a.Subtype, "description": a.Description, "preview": props})
			continue
		}
		out = append(out, map[string]any{"type": a.Type, "subtype": a.Subtype, "description": a.Description})
	}
	return out
}

// Console returns buffered console entries after seq.
func (p *Page) Console(afterSeq int64, limit int) []ConsoleEntry {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	out := make([]ConsoleEntry, 0, len(p.console))
	for _, c := range p.console {
		if c.Seq > afterSeq {
			out = append(out, c)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// ClearConsole drops buffered console entries.
func (p *Page) ClearConsole() int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	n := len(p.console)
	p.console = nil
	return n
}

// NetworkFilter filters buffered requests.
type NetworkFilter struct {
	AfterSeq     int64
	URLPattern   string
	ResourceType string // comma separated list accepted
	Method       string // comma separated list accepted
	MinStatus    int
	MaxStatus    int
	FailedOnly   bool
	Text         string // substring of the URL (case insensitive)
	Since, Until time.Time
	Limit        int
	// Forward keeps the first Limit entries after AfterSeq (cursor
	// pagination) instead of the newest Limit entries.
	Forward bool
}

// matchList reports whether v is in a comma separated, case insensitive list.
func matchList(list, v string) bool {
	if list == "" {
		return true
	}
	for _, item := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(item), v) {
			return true
		}
	}
	return false
}

// Network returns buffered network entries matching the filter.
func (p *Page) Network(f NetworkFilter) []NetworkEntry {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	out := make([]NetworkEntry, 0, len(p.network))
	for _, e := range p.network {
		if e.Seq <= f.AfterSeq {
			continue
		}
		if f.URLPattern != "" && !globMatch(f.URLPattern, e.URL) {
			continue
		}
		if !matchList(f.ResourceType, e.ResourceType) {
			continue
		}
		if !matchList(f.Method, e.Method) {
			continue
		}
		if f.MinStatus > 0 && e.Status < f.MinStatus {
			continue
		}
		if f.MaxStatus > 0 && (e.Status > f.MaxStatus || e.Status == 0) {
			continue
		}
		if f.FailedOnly && !e.Failed {
			continue
		}
		if f.Text != "" && !strings.Contains(strings.ToLower(e.URL), strings.ToLower(f.Text)) {
			continue
		}
		if !f.Since.IsZero() && e.StartedAt.Before(f.Since) {
			continue
		}
		if !f.Until.IsZero() && !e.StartedAt.Before(f.Until) {
			continue
		}
		out = append(out, *e)
	}
	if f.Limit > 0 && len(out) > f.Limit {
		if f.Forward {
			out = out[:f.Limit]
		} else {
			out = out[len(out)-f.Limit:]
		}
	}
	return out
}

// ConsoleFilter selects console entries.
type ConsoleFilter struct {
	AfterSeq     int64
	Types        string // comma separated
	Text         string
	Since, Until time.Time
	Limit        int
	Forward      bool
}

// ConsoleFiltered returns buffered console entries matching the filter.
func (p *Page) ConsoleFiltered(f ConsoleFilter) []ConsoleEntry {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	out := make([]ConsoleEntry, 0, len(p.console))
	for _, c := range p.console {
		if c.Seq <= f.AfterSeq || !matchList(f.Types, c.Type) {
			continue
		}
		if f.Text != "" && !strings.Contains(strings.ToLower(c.Text), strings.ToLower(f.Text)) {
			continue
		}
		if !f.Since.IsZero() && c.Timestamp.Before(f.Since) {
			continue
		}
		if !f.Until.IsZero() && !c.Timestamp.Before(f.Until) {
			continue
		}
		out = append(out, c)
	}
	if f.Limit > 0 && len(out) > f.Limit {
		if f.Forward {
			out = out[:f.Limit]
		} else {
			out = out[len(out)-f.Limit:]
		}
	}
	return out
}

// NetworkEntry returns one buffered request.
func (p *Page) NetworkEntry(requestID string) (NetworkEntry, bool) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	e, ok := p.netIndex[network.RequestID(requestID)]
	if !ok {
		return NetworkEntry{}, false
	}
	return *e, true
}

// ClearNetwork drops buffered network entries.
func (p *Page) ClearNetwork() int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	n := len(p.network)
	p.network = nil
	p.netIndex = map[network.RequestID]*NetworkEntry{}
	p.websockets = nil
	p.wsIndex = nil
	return n
}

// Dialogs returns recorded dialogs.
func (p *Page) Dialogs() []DialogEntry {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return append([]DialogEntry{}, p.dialogs...)
}

// ClearDialogs drops recorded dialogs.
func (p *Page) ClearDialogs() int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	n := len(p.dialogs)
	p.dialogs = nil
	return n
}

// DialogPolicy returns the current policy.
func (p *Page) DialogPolicy() DialogPolicy {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.dialogPolicy
}

// SetDialogPolicy changes automatic dialog handling.
func (p *Page) SetDialogPolicy(d DialogPolicy) error {
	switch d.Action {
	case "accept", "dismiss":
	case "":
		d.Action = "accept"
	default:
		return NewError(CodeInvalidArgument, "dialog action must be accept or dismiss")
	}
	p.evMu.Lock()
	p.dialogPolicy = d
	p.evMu.Unlock()
	return nil
}

// Downloads returns recorded downloads.
func (p *Page) Downloads() []DownloadEntry {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	out := make([]DownloadEntry, 0, len(p.downloads))
	for _, d := range p.downloads {
		out = append(out, *d)
	}
	return out
}

// Download returns one download.
func (p *Page) Download(guid string) (DownloadEntry, bool) {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	d, ok := p.downloadIndex[guid]
	if !ok {
		return DownloadEntry{}, false
	}
	return *d, true
}

// History returns the URLs the main frame navigated to.
func (p *Page) History() []string {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return append([]string{}, p.history...)
}

// CurrentURL returns the last known URL of the main frame.
func (p *Page) CurrentURL() string {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.url
}

// InflightRequests returns how many requests are pending.
func (p *Page) InflightRequests() int {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return len(p.inflight)
}

// lifecycleReached reports whether the loader saw the lifecycle event.
func (p *Page) lifecycleReached(loader cdp.LoaderID, name string) bool {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	m, ok := p.lifecycle[loader]
	if !ok {
		return false
	}
	_, ok = m[name]
	return ok
}

// currentLoaderID returns the loader of the current document.
func (p *Page) currentLoaderID() cdp.LoaderID {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.currentLoader
}
