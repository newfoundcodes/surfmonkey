package browser

import (
	"context"
	"sync"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

// A one-shot request starts from a throwaway browser context with one page in it. Making them is a handful of
// protocol round trips (a context, a tab, the domains of the tab, the viewport and the defaults of the emulation),
// about 40 ms with the embedded browser, and every request pays them before it can load its URL. With
// browser.warmPages above zero each browser process keeps that many pages ready, every one in a context of its own,
// and a request takes one instead.
//
// What makes it safe is that a ready page is used once. It has no history, cookies or storage of its own, because it
// is blank and its context is new; the request that takes it brings it to the state that the request asks for (the
// emulation of the request, the dialog policy, the restriction to hosts) and the context is disposed with the
// session, as a context is that was made for the request. Nothing is ever put back, so nothing carries over from one
// request to the next.

// warmSlot is a ready page: a browser context nobody has used, the session object that goes with it (not yet in
// the session manager, so it is not listed and not counted against sessions.max) and the blank page, initialised
// like any page and not yet registered with the browser process.
type warmSlot struct {
	sess *Session
	page *Page
}

// alive reports whether the page can still be handed out.
func (s *warmSlot) alive() bool {
	return !s.page.dead.Load() && s.page.ctx.Err() == nil && s.sess.inst.healthy.Load()
}

// discard throws the slot away: the tab ends and the browser context is disposed.
func (s *warmSlot) discard() {
	s.page.cancel()
	s.sess.dispose(s.sess.DownloadDir())
}

// warmPool is the ready pages of one browser process. A single goroutine keeps it filled, one page at a time, so the
// burst of work after a few requests took pages is spread out and never competes with them for more than one page
// being made.
type warmPool struct {
	inst *Instance
	want int

	mu      sync.Mutex
	ready   []*warmSlot
	started bool
	stopped bool
	wake    chan struct{} // a page was taken or the instance changed: look at what is missing
	quit    chan struct{} // closed by stop
	done    chan struct{} // closed when the goroutine has returned
}

func newWarmPool(inst *Instance, want int) *warmPool {
	return &warmPool{inst: inst, want: want, wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
}

// start begins keeping the pool filled. It does nothing for a nil pool (browser.warmPages is zero) and when
// called a second time.
func (w *warmPool) start() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.started || w.stopped {
		w.mu.Unlock()
		return
	}
	w.started = true
	w.mu.Unlock()
	go w.run()
}

// stop lets go of the ready pages and ends the goroutine. With wait it also waits for the goroutine, which is only
// bounded when the browser process is going away too.
func (w *warmPool) stop(wait bool) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	w.stopped = true
	started := w.started
	slots := w.ready
	w.ready = nil
	close(w.quit)
	w.mu.Unlock()
	for _, s := range slots {
		s.discard()
	}
	if wait && started {
		select {
		case <-w.done:
		case <-time.After(10 * time.Second):
		}
	}
}

// enabled reports whether pages are being kept ready.
func (w *warmPool) enabled() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.started && !w.stopped
}

// count returns how many pages are ready.
func (w *warmPool) count() int {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.ready)
}

// take hands out a ready page, or nil when there is none. The pool is refilled in the background either way.
func (w *warmPool) take() *warmSlot {
	if w == nil {
		return nil
	}
	var dead []*warmSlot
	var slot *warmSlot
	w.mu.Lock()
	for len(w.ready) > 0 && slot == nil {
		cur := w.ready[0]
		w.ready = w.ready[1:]
		if cur.alive() && !w.inst.draining.Load() {
			slot = cur
		} else {
			dead = append(dead, cur)
		}
	}
	w.mu.Unlock()
	w.signal()
	for _, s := range dead {
		s.discard()
	}
	return slot
}

func (w *warmPool) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// missing reports whether a page should be made now.
func (w *warmPool) missing() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.stopped && len(w.ready) < w.want && w.inst.healthy.Load() && !w.inst.draining.Load()
}

func (w *warmPool) run() {
	defer close(w.done)
	failures := 0
	for {
		for w.missing() {
			if err := w.fill(); err != nil {
				failures++
				// A browser that cannot make a page says so to the requests that need one; this only has to
				// keep from asking again at once, and to say it once per run of failures.
				log := w.inst.engine.log
				if failures == 1 {
					log.Warn("could not keep a page ready", "instance", w.inst.ID, "error", err)
				} else {
					log.Debug("could not keep a page ready", "instance", w.inst.ID, "error", err, "failures", failures)
				}
				select {
				case <-time.After(warmBackoff(failures)):
				case <-w.quit:
					return
				}
				continue
			}
			failures = 0
		}
		select {
		case <-w.wake:
		case <-w.quit:
			return
		}
	}
}

// warmBackoff is the wait after the n-th failure in a row: a quarter of a second, doubling up to half a minute.
func warmBackoff(n int) time.Duration {
	d := 250 * time.Millisecond
	for i := 1; i < n && d < 30*time.Second; i++ {
		d *= 2
	}
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

// fill makes one page and keeps it, unless the pool has changed in the meantime.
func (w *warmPool) fill() error {
	e := w.inst.engine
	ctx, cancel := context.WithTimeout(w.inst.ctx, e.cfg.StartupTimeout.Std())
	defer cancel()
	slot, err := e.Sessions.newWarmSlot(ctx, w.inst)
	if err != nil {
		return err
	}
	w.mu.Lock()
	keep := !w.stopped && len(w.ready) < w.want && w.inst.healthy.Load() && !w.inst.draining.Load()
	if keep {
		w.ready = append(w.ready, slot)
	}
	w.mu.Unlock()
	if !keep {
		slot.discard()
	}
	return nil
}

// warmEligible reports whether a session with these options can start from a ready page: nothing in them may
// belong to the browser context (a proxy, downloads that are refused) or to the setup of the first page (the
// emulation of the session, what is recorded, the state to seed), because those are applied before the first
// request, and a ready page was made without them. The rest (the name, the owner, the hosts, the dialog policy) is
// only the bookkeeping of the session, and the request supplies it.
func warmEligible(o SessionOptions) bool {
	return o.Proxy == "" && o.ProxyBypass == "" && o.ProxyCredentials == nil &&
		o.Emulation == nil && o.StorageState == nil &&
		o.RecordNetwork == nil && o.RecordConsole == nil &&
		(o.AcceptDownloads == nil || *o.AcceptDownloads)
}

// newWarmSlot makes a ready page on inst: a browser context, the session object of it, and the blank page.
func (m *SessionManager) newWarmSlot(ctx context.Context, inst *Instance) (*warmSlot, error) {
	res, err := chromedp.CallBrowser(inst.ctx, target.CreateBrowserContext, target.CreateBrowserContextParams{DisposeOnDetach: ptr(true)})
	if err != nil {
		return nil, WrapError(CodeBrowserUnavailable, err, "create browser context")
	}
	s := m.newSession(inst, res.BrowserContextID, m.engine.nextID("ses"), SessionOptions{}, true, 0, nil)
	p, err := s.openPage(ctx, PageOptions{}, "", nil)
	if err != nil {
		s.dispose(s.DownloadDir())
		return nil, err
	}
	return &warmSlot{sess: s, page: p}, nil
}

// claimWarm hands the first free ready page of inst to a new session with these options: the session of the slot
// becomes the session of the request. It returns nil when the options cannot start from a ready page, or when none
// is ready, and the caller makes a context of its own.
func (m *SessionManager) claimWarm(inst *Instance, opts SessionOptions, ttl time.Duration) *Session {
	if !inst.warm.enabled() || !warmEligible(opts) {
		return nil
	}
	slot := inst.warm.take()
	if slot == nil {
		m.engine.Stats.WarmMisses.Add(1)
		return nil
	}
	m.engine.Stats.WarmHits.Add(1)
	s := slot.sess
	now := time.Now()
	// Nothing else holds the session yet but its own page, whose listeners read the hosts and the download
	// directory through the session lock.
	s.mu.Lock()
	s.Name, s.Owner, s.Options = opts.Name, opts.Owner, opts
	s.CreatedAt, s.lastActivity, s.ttl = now, now, ttl
	s.ready = slot.page
	s.mu.Unlock()
	if opts.Owner != "" {
		m.moveDownloads(s)
	}
	return s
}
