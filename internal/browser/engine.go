// Package browser drives headless Chromium through the Chrome DevTools
// Protocol. It manages a pool of browser processes, isolated sessions (browser
// contexts), pages (tabs) and the high level operations exposed by the API.
package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/newfoundcodes/surfmonkey/internal/breaker"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/outbound"
)

// URLPolicy decides whether a page may open a URL.
type URLPolicy interface {
	Check(ctx context.Context, rawURL string) error
}

// allowAll is the permissive policy used when none is configured.
type allowAll struct{}

func (allowAll) Check(context.Context, string) error { return nil }

// Stats are engine wide counters.
type Stats struct {
	PagesOpened   atomic.Int64
	Navigations   atomic.Int64
	Screenshots   atomic.Int64
	PDFs          atomic.Int64
	Evaluations   atomic.Int64
	Errors        atomic.Int64
	Restarts      atomic.Int64
	BytesCaptured atomic.Int64
	PoolGrowths   atomic.Int64
	PoolShrinks   atomic.Int64
	// WarmHits counts the sessions that started from a page that was ready (browser.warmPages), WarmMisses the ones
	// that could have and found none.
	WarmHits   atomic.Int64
	WarmMisses atomic.Int64
	// Egress controls: documents refused by the URL policy in flight
	// (redirects, frames), navigations cut at limits.maxRedirects,
	// responses refused or stopped at limits.maxResourceBytes and requests
	// sent to third parties without the client's credentials.
	URLDenied           atomic.Int64
	RedirectsCut        atomic.Int64
	Oversize            atomic.Int64
	CredentialsStripped atomic.Int64
}

// StatsSnapshot is a JSON friendly copy of Stats.
type StatsSnapshot struct {
	PagesOpened   int64 `json:"pagesOpened" doc:"Pages opened since start."`
	Navigations   int64 `json:"navigations" doc:"Navigations performed."`
	Screenshots   int64 `json:"screenshots" doc:"Screenshots captured."`
	PDFs          int64 `json:"pdfs" doc:"PDF documents generated."`
	Evaluations   int64 `json:"evaluations" doc:"Scripts evaluated."`
	Errors        int64 `json:"errors" doc:"Failed operations."`
	Restarts      int64 `json:"restarts" doc:"Browser process restarts."`
	BytesCaptured int64 `json:"bytesCaptured" doc:"Bytes of screenshots and PDFs produced."`
	PoolGrowths   int64 `json:"poolGrowths" doc:"Browser processes started on demand."`
	PoolShrinks   int64 `json:"poolShrinks" doc:"On-demand browser processes retired."`
	WarmHits      int64 `json:"warmPageHits" doc:"One-shot requests that started from a page that was ready (browser.warmPages)."`
	WarmMisses    int64 `json:"warmPageMisses" doc:"One-shot requests that could have started from a ready page and found none, so they made their own."`
	// Egress controls.
	URLDenied           int64 `json:"urlDenied" doc:"Document requests (redirects, frames) refused in flight by the URL policy."`
	RedirectsCut        int64 `json:"redirectsCut" doc:"Document requests stopped at limits.maxRedirects."`
	Oversize            int64 `json:"oversize" doc:"Responses refused or stopped at limits.maxResourceBytes."`
	CredentialsStripped int64 `json:"credentialsStripped" doc:"Requests sent to third parties without the client's credentials, and third-party authentication challenges cancelled (security.egress.thirdPartyCredentials: false)."`
}

// Snapshot copies the counters.
func (s *Stats) Snapshot() StatsSnapshot {
	return StatsSnapshot{
		PagesOpened:   s.PagesOpened.Load(),
		Navigations:   s.Navigations.Load(),
		Screenshots:   s.Screenshots.Load(),
		PDFs:          s.PDFs.Load(),
		Evaluations:   s.Evaluations.Load(),
		Errors:        s.Errors.Load(),
		Restarts:      s.Restarts.Load(),
		BytesCaptured: s.BytesCaptured.Load(),
		PoolGrowths:   s.PoolGrowths.Load(),
		PoolShrinks:   s.PoolShrinks.Load(),
		WarmHits:      s.WarmHits.Load(),
		WarmMisses:    s.WarmMisses.Load(),

		URLDenied:           s.URLDenied.Load(),
		RedirectsCut:        s.RedirectsCut.Load(),
		Oversize:            s.Oversize.Load(),
		CredentialsStripped: s.CredentialsStripped.Load(),
	}
}

// geteuid is os.Geteuid; tests replace it to take the unprivileged paths while
// running as root.
var geteuid = os.Geteuid

// earlyExitWindow is how soon after its launch a browser exit still counts as
// a failed start. Some Chromium builds (Alpine's, for one) only find out that
// they cannot build their sandbox when they spawn their first helper process,
// so they answer the DevTools handshake and abort a moment later.
const earlyExitWindow = 10 * time.Second

// States of Engine.earlyFallback.
const (
	earlyUntried     int32 = iota // no early exit seen yet
	earlyOnProbation              // restarted without the sandbox after an early exit
	earlySettled                  // decided; the engine does not change the setting again
)

// Engine owns the browser processes.
type Engine struct {
	cfg            config.BrowserConfig
	limits         atomic.Pointer[config.LimitsConfig]
	sessions       config.SessionsConfig
	log            *slog.Logger
	policy         URLPolicy
	egress         config.EgressConfig
	propagateTrace atomic.Bool
	// outbound is made on first use by Outbound.
	outbound     *outbound.Pool
	outboundOnce sync.Once
	// onNavigation observes finished navigations (metrics); may be nil.
	onNavigation atomic.Pointer[func(waitUntil string, d time.Duration, err error)]
	breaker      *breaker.Breaker // limits.breaker; nil when disabled

	execPath    string
	source      string // "bundled" or "system"
	bundle      *bundled.Installation
	downloadDir string
	ownTempDirs []string

	noSandbox       atomic.Bool // effective sandbox setting (config or fallback)
	sandboxFallback atomic.Bool // the sandbox was disabled automatically
	// earlyFallback tracks the fallback for a browser that dies right after a
	// successful start (see sandboxAfterEarlyExit); one of the early* values.
	earlyFallback atomic.Int32

	mu        sync.RWMutex
	instances []*Instance
	closed    bool
	nextInst  int
	growMu    sync.Mutex
	stopHouse chan struct{}

	Stats Stats

	// Sessions is the session manager bound to this engine.
	Sessions *SessionManager
}

// Options configure an Engine.
type Options struct {
	Browser  config.BrowserConfig
	Limits   config.LimitsConfig
	Sessions config.SessionsConfig
	Logger   *slog.Logger
	Policy   URLPolicy
	// Egress holds security.egress: what the browser sends to third parties.
	Egress config.EgressConfig
	// PropagateTrace sends traceparent with document requests to target sites.
	PropagateTrace bool
}

// New creates an engine. Call Start to launch the browsers.
func New(opts Options) (*Engine, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Policy == nil {
		opts.Policy = allowAll{}
	}
	e := &Engine{
		cfg:      opts.Browser,
		sessions: opts.Sessions,
		log:      opts.Logger.With("component", "browser"),
		policy:   opts.Policy,
		egress:   opts.Egress,
		breaker:  newBreaker(opts.Limits.Breaker),
	}
	e.SetLimits(opts.Limits)
	e.propagateTrace.Store(opts.PropagateTrace)
	e.Sessions = newSessionManager(e)
	return e, nil
}

// Outbound returns the connections that the server opens by itself, as opposed to the ones of the browser: the
// header and footer templates of a PDF, and the webhooks of the job queue, which share them. The pool opens its
// guarded connections through the URL policy, when the policy offers a DialContext (urlpolicy.Policy does), so that
// the address that a connection goes to is judged where it is made.
func (e *Engine) Outbound() *outbound.Pool {
	e.outboundOnce.Do(func() {
		var guard outbound.Dial
		if d, ok := e.policy.(interface {
			DialContext(ctx context.Context, network, addr string) (net.Conn, error)
		}); ok {
			guard = d.DialContext
		}
		e.outbound = outbound.New(outbound.Options{Guard: guard})
	})
	return e.outbound
}

// ExecPath returns the resolved browser executable.
func (e *Engine) ExecPath() string { return e.execPath }

// RuntimeInfo describes the browser executable the engine runs.
type RuntimeInfo struct {
	Source          string            `json:"source" doc:"bundled when the browser embedded in the Surfmonkey binary is used, system for a separately installed browser." example:"bundled"`
	Executable      string            `json:"executable,omitempty" doc:"Resolved browser executable."`
	Product         string            `json:"product,omitempty" doc:"Browser product string reported by the DevTools protocol." example:"HeadlessChrome/158.0.8127.36"`
	Sandbox         bool              `json:"sandbox" doc:"The Chromium sandbox is active."`
	SandboxFallback bool              `json:"sandboxFallback" doc:"The sandbox was disabled automatically because the environment does not support it."`
	Hardened        bool              `json:"hardened" doc:"The browser runs with the hardening profile (browser.hardened): no self-initiated network traffic, no local integrations, no prompts."`
	Embedded        *bundled.Manifest `json:"embedded,omitempty" doc:"Details of the embedded browser when source is bundled."`
	InstallDir      string            `json:"installDir,omitempty" doc:"Directory the embedded browser was unpacked into."`
}

// Runtime returns details about the browser executable in use.
func (e *Engine) Runtime() RuntimeInfo {
	info := RuntimeInfo{
		Source:          e.source,
		Executable:      e.execPath,
		Sandbox:         !e.noSandbox.Load(),
		SandboxFallback: e.sandboxFallback.Load(),
		Hardened:        e.cfg.Hardened,
	}
	if e.bundle != nil {
		m := e.bundle.Manifest
		info.Embedded = &m
		info.InstallDir = e.bundle.Dir
	}
	info.Product = e.Version().Product
	return info
}

// Source reports where the browser comes from: "bundled" or "system".
func (e *Engine) Source() string { return e.source }

// ResolveExecutable decides which browser executable to run according to
// browser.source, browser.path and whether this build embeds a browser. The
// embedded browser is unpacked on first use. The returned source is
// "bundled" or "system"; the installation is nil for system browsers.
func ResolveExecutable(ctx context.Context, cfg config.BrowserConfig, log *slog.Logger) (string, string, *bundled.Installation, error) {
	if log == nil {
		log = slog.Default()
	}
	useBundled := func() (string, string, *bundled.Installation, error) {
		inst, err := bundled.Install(ctx, cfg.BundleDir, log)
		if err != nil {
			return "", "", nil, fmt.Errorf("prepare embedded browser: %w", err)
		}
		return inst.Executable, "bundled", inst, nil
	}
	// The embedded chrome-headless-shell has no window; a request for a visible
	// browser must go to a full build.
	headfulWanted := !cfg.Headless && !bundledSupportsHeadful()
	switch strings.ToLower(strings.TrimSpace(cfg.Source)) {
	case "bundled", "embedded":
		if !bundled.Available() {
			return "", "", nil, bundled.ErrNotBundled
		}
		if headfulWanted {
			return "", "", nil, errHeadfulNotEmbedded
		}
		return useBundled()
	case "system":
		p, err := FindExecutable(cfg.Path)
		return p, "system", nil, err
	default: // auto
		if cfg.Path != "" {
			p, err := FindExecutable(cfg.Path)
			return p, "system", nil, err
		}
		if bundled.Available() {
			if headfulWanted {
				p, err := FindExecutable("")
				if err != nil {
					return "", "", nil, errHeadfulNotEmbedded
				}
				log.Warn("browser.headless=false: the embedded browser is headless-only, using the system browser instead", "executable", p)
				return p, "system", nil, nil
			}
			return useBundled()
		}
		p, err := FindExecutable("")
		if err != nil {
			return "", "", nil, fmt.Errorf("%w; this build has no embedded browser", err)
		}
		if bundled.Supported(runtime.GOOS, runtime.GOARCH) {
			log.Warn("this build has no embedded browser; using a system installation", "executable", p)
		} else {
			log.Info("using the system's browser: Chrome for Testing has no build for this platform", "executable", p, "platform", runtime.GOOS+"/"+runtime.GOARCH)
		}
		return p, "system", nil, nil
	}
}

// errHeadfulNotEmbedded explains why browser.headless=false cannot use the
// embedded browser.
var errHeadfulNotEmbedded = errors.New("browser.headless=false needs a full browser: the embedded chrome-headless-shell cannot show a window and no system browser was found; set browser.path to a Chrome/Chromium executable or embed the chrome flavour (go run ./tools/bundle fetch --flavor chrome)")

// bundledSupportsHeadful reports whether the embedded browser, if any, can
// show a window (the full chrome flavour can, chrome-headless-shell cannot).
func bundledSupportsHeadful() bool {
	m, err := bundled.Get()
	return err == nil && m.Name != "chrome-headless-shell"
}

// bundledFlavor returns the embedded browser's name ("chrome-headless-shell",
// "chrome") or "" when none is embedded.
func bundledFlavor() string {
	m, err := bundled.Get()
	if err != nil {
		return ""
	}
	return m.Name
}

// DownloadDir returns the directory used for downloads.
func (e *Engine) DownloadDir() string { return e.downloadDir }

// Config returns the browser configuration.
func (e *Engine) Config() config.BrowserConfig { return e.cfg }

// Limits returns the configured limits.
func (e *Engine) Limits() config.LimitsConfig { return *e.limits.Load() }

// lim is the live limits snapshot; SetLimits swaps it without a lock.
func (e *Engine) lim() *config.LimitsConfig { return e.limits.Load() }

// SetLimits replaces the limits for every operation that starts after it
// returns (configuration reload). Operations in flight keep the snapshot
// they read. The circuit breaker and the resource guard are not rebuilt.
func (e *Engine) SetLimits(l config.LimitsConfig) { e.limits.Store(&l) }

// Logger returns the engine logger.
func (e *Engine) Logger() *slog.Logger { return e.log }

// Policy returns the URL policy.
func (e *Engine) Policy() URLPolicy { return e.policy }

// Start launches the configured number of browser processes.
func (e *Engine) Start(ctx context.Context) error {
	path, source, inst, err := ResolveExecutable(ctx, e.cfg, e.log)
	if err != nil {
		return err
	}
	e.execPath, e.source, e.bundle = path, source, inst
	e.noSandbox.Store(e.cfg.NoSandbox)
	e.sandboxFallback.Store(false)
	e.earlyFallback.Store(earlyUntried)
	if !e.cfg.NoSandbox && runtime.GOOS != "windows" && geteuid() == 0 {
		// Chromium refuses to start its sandbox as root, so the process runs
		// without it; say so instead of pretending the sandbox is active.
		e.noSandbox.Store(true)
		e.sandboxFallback.Store(true)
		e.log.Warn("running as root: the Chromium sandbox is disabled", "hint", "run Surfmonkey as an unprivileged user to keep the sandbox, or set browser.noSandbox=true to acknowledge this")
	}
	if source == "bundled" && e.cfg.CleanOnStart {
		if removed, err := bundled.CleanStale(e.cfg.BundleDir); err != nil {
			e.log.Warn("could not remove stale browser unpack directories", "error", err)
		} else if len(removed) > 0 {
			e.log.Info("removed stale browser unpack directories", "count", len(removed))
		}
	}

	if e.cfg.DownloadDir != "" {
		if err := os.MkdirAll(e.cfg.DownloadDir, 0o750); err != nil {
			return fmt.Errorf("create download directory: %w", err)
		}
		e.downloadDir = e.cfg.DownloadDir
	} else {
		dir, err := os.MkdirTemp("", "surfmonkey-downloads-")
		if err != nil {
			return fmt.Errorf("create temporary download directory: %w", err)
		}
		e.downloadDir = dir
		e.ownTempDirs = append(e.ownTempDirs, dir)
	}

	size := e.cfg.PoolSize
	if size <= 0 {
		size = 1
	}
	for i := 0; i < size; i++ {
		inst, err := e.launch(ctx, i)
		if err != nil && i == 0 && e.canFallBackWithoutSandbox() {
			e.log.Warn("browser failed to start with the sandbox enabled; retrying without it (set browser.sandboxFallback=false to fail instead)", "error", err)
			e.noSandbox.Store(true)
			e.sandboxFallback.Store(true)
			if inst, err = e.launch(ctx, i); err != nil {
				e.noSandbox.Store(e.cfg.NoSandbox)
				e.sandboxFallback.Store(false)
			} else {
				e.log.Warn("running without the Chromium sandbox", "reason", "sandbox unavailable in this environment", "hint", "run as a non-root user with user namespaces enabled, or set browser.noSandbox=true to silence this warning")
			}
		}
		if err != nil {
			_ = e.Stop(context.Background())
			return fmt.Errorf("launch browser %d: %w", i, err)
		}
		e.mu.Lock()
		e.instances = append(e.instances, inst)
		e.nextInst = i + 1
		e.mu.Unlock()
		inst.warm.start()
	}
	e.mu.Lock()
	e.stopHouse = make(chan struct{})
	e.mu.Unlock()
	go e.housekeeping()
	e.Sessions.start()
	e.log.Info("browser pool started", "executable", path, "source", source, "instances", size, "version", e.instances[0].Version().Product, "sandbox", !e.noSandbox.Load())
	return nil
}

// canFallBackWithoutSandbox reports whether a failed start may be retried
// with --no-sandbox: Linux only, when the sandbox was requested and the
// fallback is enabled.
func (e *Engine) canFallBackWithoutSandbox() bool {
	return runtime.GOOS == "linux" && e.cfg.SandboxFallback && !e.noSandbox.Load()
}

// allocatorOptions builds the Chromium command line.
func (e *Engine) allocatorOptions(instance int) []chromedp.ExecAllocatorOption {
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		chromedp.ExecPath(e.execPath),
		chromedp.WindowSize(e.cfg.DefaultViewport.Width, e.cfg.DefaultViewport.Height),
		chromedp.Flag("hide-scrollbars", false),
		chromedp.Flag("mute-audio", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.Flag("disable-search-engine-choice-screen", true),
		chromedp.Flag("disable-component-update", true),
		chromedp.Flag("disable-domain-reliability", true),
		chromedp.Flag("no-pings", true),
		chromedp.Flag("disable-notifications", true),
		chromedp.Flag("autoplay-policy", "no-user-gesture-required"),
		chromedp.Flag("font-render-hinting", "none"),
	)
	switch {
	case !e.cfg.Headless:
		opts = append(opts, chromedp.Flag("headless", false))
	case e.source == "bundled" && bundledFlavor() == "chrome":
		// The full Chrome build implements the new headless mode; the shell
		// only understands the bare switch set by DefaultExecAllocatorOptions.
		opts = append(opts, chromedp.Flag("headless", "new"))
	}
	if e.noSandbox.Load() {
		opts = append(opts, chromedp.NoSandbox)
	} else {
		// chromedp adds --no-sandbox by itself in a process running as root.
		// The engine decides (Start already switches the sandbox off for
		// root), so say so explicitly.
		opts = append(opts, chromedp.Flag("no-sandbox", false))
	}
	if e.cfg.DisableGPU {
		opts = append(opts, chromedp.DisableGPU)
	}
	if e.cfg.IgnoreCertificateErrors {
		opts = append(opts, chromedp.IgnoreCertErrors)
	}
	disabledFeatures := defaultDisabledFeatures
	if e.cfg.Hardened {
		opts = append(opts, hardenedOptions(disabledFeatures)...)
		disabledFeatures = mergeFeatures(disabledFeatures, hardenedFeatures)
	}
	if e.cfg.UserAgent != "" {
		opts = append(opts, chromedp.UserAgent(e.cfg.UserAgent))
	}
	if e.cfg.Language != "" {
		opts = append(opts, chromedp.Flag("lang", strings.Split(e.cfg.Language, ",")[0]), chromedp.Flag("accept-lang", e.cfg.Language))
	}
	if e.cfg.Proxy != "" {
		opts = append(opts, chromedp.ProxyServer(e.cfg.Proxy))
		if e.cfg.ProxyBypass != "" {
			opts = append(opts, chromedp.Flag("proxy-bypass-list", e.cfg.ProxyBypass))
		}
	}
	if len(e.cfg.HostRules) > 0 {
		opts = append(opts, chromedp.Flag("host-resolver-rules", config.HostRulesFlag(e.cfg.HostRules)))
	}
	if e.cfg.UserDataDir != "" {
		dir := e.cfg.UserDataDir
		if e.cfg.PoolSize > 1 || e.cfg.MaxPoolSize > 1 {
			dir = filepath.Join(dir, fmt.Sprintf("instance-%d", instance))
		}
		opts = append(opts, chromedp.UserDataDir(dir))
	}
	if len(e.cfg.Env) > 0 {
		opts = append(opts, chromedp.Env(e.cfg.Env...))
	}
	for _, arg := range e.cfg.Args {
		name, value := parseArg(arg)
		if name == "" {
			continue
		}
		// A --disable-features in browser.args adds to the list rather than
		// replacing the defaults and the hardening profile.
		if name == "disable-features" {
			if s, ok := value.(string); ok {
				value = strings.Join(mergeFeatures(disabledFeatures, []string{s}), ",")
			}
		}
		opts = append(opts, chromedp.Flag(name, value))
	}
	if e.log.Enabled(context.Background(), slog.LevelDebug) {
		opts = append(opts, chromedp.CombinedOutput(&slogWriter{log: e.log.With("source", "chromium")}))
	}
	return opts
}

// parseArg splits "--name=value" / "name=value" / "--flag" into name and value.
func parseArg(arg string) (string, any) {
	arg = strings.TrimSpace(arg)
	arg = strings.TrimLeft(arg, "-")
	if arg == "" {
		return "", nil
	}
	if i := strings.IndexByte(arg, '='); i >= 0 {
		v := arg[i+1:]
		switch strings.ToLower(v) {
		case "true":
			return arg[:i], true
		case "false":
			return arg[:i], false
		}
		return arg[:i], v
	}
	return arg, true
}

type slogWriter struct {
	log *slog.Logger
}

func (w *slogWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			w.log.Debug(line)
		}
	}
	return len(p), nil
}

// launch starts one browser process and waits until it answers.
func (e *Engine) launch(ctx context.Context, id int) (*Instance, error) {
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), e.allocatorOptions(id)...)
	logf := func(format string, args ...any) { e.log.Debug(fmt.Sprintf(format, args...), "instance", id) }
	errf := func(format string, args ...any) { e.log.Warn(fmt.Sprintf(format, args...), "instance", id) }
	bctx, bcancel := chromedp.NewContext(allocCtx, chromedp.WithLogf(logf), chromedp.WithErrorf(errf))

	inst := &Instance{
		ID:          id,
		engine:      e,
		allocCtx:    allocCtx,
		allocCancel: allocCancel,
		ctx:         bctx,
		cancel:      bcancel,
		startedAt:   time.Now(),
		unsandboxed: e.noSandbox.Load(),
		pages:       map[target.ID]*Page{},
	}
	if e.cfg.WarmPages > 0 {
		inst.warm = newWarmPool(inst, e.cfg.WarmPages)
	}
	inst.idleSince.Store(time.Now().UnixNano())

	startCtx, cancel := context.WithTimeout(ctx, e.cfg.StartupTimeout.Std())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- chromedp.Do(bctx) }()
	select {
	case err := <-done:
		if err != nil {
			bcancel()
			allocCancel()
			return nil, fmt.Errorf("start browser: %w", err)
		}
	case <-startCtx.Done():
		bcancel()
		allocCancel()
		return nil, fmt.Errorf("browser did not start within %s", e.cfg.StartupTimeout)
	}

	ver, err := chromedp.CallBrowser(bctx, browser.GetVersion, cdp.Empty{})
	if err != nil {
		bcancel()
		allocCancel()
		return nil, fmt.Errorf("query browser version: %w", err)
	}
	inst.version = ver
	inst.healthy.Store(true)

	// Route browser level events (downloads) to pages.
	if err := chromedp.ListenBrowser(bctx, inst.onBrowserEvent); err != nil {
		e.log.Warn("browser event listener not installed", "error", err)
	}
	go inst.watch()
	return inst, nil
}

// Instance is one Chromium process.
type Instance struct {
	ID int

	engine      *Engine
	allocCtx    context.Context
	allocCancel context.CancelFunc
	ctx         context.Context
	cancel      context.CancelFunc
	startedAt   time.Time
	// unsandboxed is whether the process was launched with --no-sandbox.
	unsandboxed bool
	version     browser.GetVersionResult
	healthy     atomic.Bool
	pagesOpened atomic.Int64
	openPages   atomic.Int64
	// draining stops the instance from taking new pages; it is replaced or
	// retired once the last page closes.
	draining atomic.Bool
	// onDemand marks processes started above poolSize.
	onDemand bool
	// idleSince is when the instance last had no open pages (unix nanos).
	idleSince atomic.Int64
	rssBytes  atomic.Int64
	// cpuSeconds holds the process tree's CPU time as float64 bits.
	cpuSeconds atomic.Uint64

	mu    sync.Mutex
	pages map[target.ID]*Page

	// warm keeps blank pages ready (browser.warmPages); nil when it is off.
	warm *warmPool
}

// Draining reports whether the instance is being retired.
func (i *Instance) Draining() bool { return i.draining.Load() }

// startDraining stops the instance from taking new pages, and from keeping any ready, until it is replaced. It
// reports false when the instance was draining already.
func (i *Instance) startDraining() bool {
	if !i.draining.CompareAndSwap(false, true) {
		return false
	}
	i.warm.stop(false)
	return true
}

// RSSBytes returns the last measured resident memory of the process tree.
func (i *Instance) RSSBytes() int64 { return i.rssBytes.Load() }

// CPUSeconds returns the last measured CPU time of the process tree (user
// plus system, Linux only).
func (i *Instance) CPUSeconds() float64 { return math.Float64frombits(i.cpuSeconds.Load()) }

// Version returns the browser version information.
func (i *Instance) Version() browser.GetVersionResult { return i.version }

// Healthy reports whether the process is alive.
func (i *Instance) Healthy() bool { return i.healthy.Load() }

// WarmPages returns how many blank pages are ready in the process (browser.warmPages).
func (i *Instance) WarmPages() int { return i.warm.count() }

// Context returns the browser level chromedp context.
func (i *Instance) Context() context.Context { return i.ctx }

// InstanceInfo is the JSON view of an instance.
type InstanceInfo struct {
	ID              int       `json:"id" doc:"Instance index in the pool."`
	Healthy         bool      `json:"healthy" doc:"Process is alive and answering."`
	Product         string    `json:"product" doc:"Browser product string." example:"Chrome/120.0.6099.109"`
	ProtocolVersion string    `json:"protocolVersion" doc:"DevTools protocol version."`
	JSVersion       string    `json:"jsVersion" doc:"V8 version."`
	UserAgent       string    `json:"userAgent" doc:"Default user agent."`
	StartedAt       time.Time `json:"startedAt" doc:"Process start time."`
	UptimeSeconds   float64   `json:"uptimeSeconds" doc:"Uptime in seconds."`
	PagesOpened     int64     `json:"pagesOpened" doc:"Pages opened by this process."`
	OpenPages       int64     `json:"openPages" doc:"Currently open pages."`
	PID             int       `json:"pid,omitempty" doc:"Operating system process id."`
	RSSBytes        int64     `json:"rssBytes,omitempty" doc:"Resident memory of the process tree in bytes (Linux)."`
	CPUSeconds      float64   `json:"cpuSeconds,omitempty" doc:"CPU time used by the process tree in seconds, user plus system (Linux)."`
	Draining        bool      `json:"draining,omitempty" doc:"Not accepting new pages; replaced when the last page closes."`
	OnDemand        bool      `json:"onDemand,omitempty" doc:"Started above poolSize and retired when idle."`
	WarmPages       int       `json:"warmPages,omitempty" doc:"Blank pages ready for one-shot requests (browser.warmPages); they are not counted in openPages."`
}

// Info returns the JSON view.
func (i *Instance) Info() InstanceInfo {
	info := InstanceInfo{
		ID:              i.ID,
		Healthy:         i.healthy.Load(),
		Product:         i.version.Product,
		ProtocolVersion: i.version.ProtocolVersion,
		JSVersion:       i.version.JsVersion,
		UserAgent:       i.version.UserAgent,
		StartedAt:       i.startedAt,
		UptimeSeconds:   time.Since(i.startedAt).Seconds(),
		PagesOpened:     i.pagesOpened.Load(),
		OpenPages:       i.openPages.Load(),
		RSSBytes:        i.rssBytes.Load(),
		CPUSeconds:      i.CPUSeconds(),
		Draining:        i.draining.Load(),
		OnDemand:        i.onDemand,
		WarmPages:       i.WarmPages(),
	}
	if c := chromedp.FromContext(i.ctx); c != nil && c.Browser != nil {
		if p := c.Browser.Process(); p != nil {
			info.PID = p.Pid
		}
	}
	return info
}

// watch marks the instance unhealthy when its context ends and schedules a
// restart.
func (i *Instance) watch() {
	<-i.ctx.Done()
	wasHealthy := i.healthy.Swap(false)
	i.engine.mu.RLock()
	closed := i.engine.closed
	i.engine.mu.RUnlock()
	if closed || !wasHealthy {
		return
	}
	i.engine.log.Error("browser process exited unexpectedly", "instance", i.ID)
	i.engine.sandboxAfterEarlyExit(i)
	i.engine.Stats.Restarts.Add(1)
	i.closePages()
	go i.engine.restart(i)
}

func (i *Instance) closePages() {
	i.warm.stop(false)
	i.mu.Lock()
	pages := make([]*Page, 0, len(i.pages))
	for _, p := range i.pages {
		pages = append(pages, p)
	}
	i.mu.Unlock()
	for _, p := range pages {
		p.markDead("browser process exited")
	}
}

// sandboxAfterEarlyExit decides whether a browser that died right after it
// started was killed by the sandbox, and so whether its replacement should run
// without it. Start only retries a launch that fails; a browser that answers
// the DevTools handshake and then aborts looks like a successful start.
//
// The first early exit of a sandboxed process switches the sandbox off (when
// browser.sandboxFallback allows it) and puts that choice on probation. If the
// unsandboxed replacement also dies within the window, the sandbox was not the
// cause: the configured setting is restored, so an unrelated crash cannot
// leave the sandbox off. Either way the engine decides once.
func (e *Engine) sandboxAfterEarlyExit(dead *Instance) {
	early := time.Since(dead.startedAt) < earlyExitWindow
	switch e.earlyFallback.Load() {
	case earlyUntried:
		if early && !dead.unsandboxed && e.canFallBackWithoutSandbox() && e.earlyFallback.CompareAndSwap(earlyUntried, earlyOnProbation) {
			e.log.Warn("browser exited right after it started with the sandbox enabled; restarting without it (set browser.sandboxFallback=false to fail instead)",
				"instance", dead.ID, "uptime", time.Since(dead.startedAt).Round(time.Millisecond).String())
			e.noSandbox.Store(true)
			e.sandboxFallback.Store(true)
		}
	case earlyOnProbation:
		if !dead.unsandboxed {
			return // launched before the switch; says nothing about it
		}
		if early && e.earlyFallback.CompareAndSwap(earlyOnProbation, earlySettled) {
			e.log.Warn("browser exits right after it starts without the sandbox as well; the sandbox is not the cause, so its configured setting is restored",
				"instance", dead.ID, "uptime", time.Since(dead.startedAt).Round(time.Millisecond).String())
			e.noSandbox.Store(e.cfg.NoSandbox)
			e.sandboxFallback.Store(false)
		} else if !early {
			e.earlyFallback.CompareAndSwap(earlyOnProbation, earlySettled)
		}
	}
}

// restart replaces a dead instance.
func (e *Engine) restart(dead *Instance) {
	backoff := e.cfg.RestartBackoff.Std()
	if backoff <= 0 {
		backoff = time.Second
	}
	for attempt := 1; ; attempt++ {
		e.mu.RLock()
		closed := e.closed
		e.mu.RUnlock()
		if closed {
			return
		}
		time.Sleep(backoff)
		ctx, cancel := context.WithTimeout(context.Background(), e.cfg.StartupTimeout.Std()+5*time.Second)
		inst, err := e.launch(ctx, dead.ID)
		cancel()
		if err != nil {
			e.log.Error("browser restart failed", "instance", dead.ID, "attempt", attempt, "error", err)
			if backoff < time.Minute {
				backoff *= 2
			}
			continue
		}
		e.mu.Lock()
		for idx, cur := range e.instances {
			if cur == dead {
				e.instances[idx] = inst
			}
		}
		e.mu.Unlock()
		inst.warm.start()
		dead.cancel()
		dead.allocCancel()
		e.log.Info("browser process restarted", "instance", dead.ID, "attempt", attempt)
		return
	}
}

// Instances returns the current pool.
func (e *Engine) Instances() []*Instance {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return append([]*Instance{}, e.instances...)
}

// pick returns the healthy instance with the fewest open pages, starting an
// extra process when the pool may grow and every process is full.
func (e *Engine) pick(ctx context.Context) (*Instance, error) {
	if inst, err := e.pickExisting(); err == nil || AsError(err).Code != CodeLimitExceeded {
		return inst, err
	}
	// Every healthy process is full: grow when allowed. growMu serialises
	// launches so a burst of requests does not overshoot maxPoolSize.
	e.growMu.Lock()
	defer e.growMu.Unlock()
	if inst, err := e.pickExisting(); err == nil {
		return inst, nil
	}
	e.mu.RLock()
	count := len(e.instances)
	closed := e.closed
	id := e.nextInst
	e.mu.RUnlock()
	if closed {
		return nil, NewError(CodeBrowserUnavailable, "engine is shutting down")
	}
	if e.cfg.MaxPoolSize <= 0 || count >= e.cfg.MaxPoolSize {
		return nil, NewError(CodeLimitExceeded, "all browser processes are at their page limit (%d pages)", e.cfg.MaxPagesPerBrowser)
	}
	lctx, cancel := context.WithTimeout(ctx, e.cfg.StartupTimeout.Std()+5*time.Second)
	defer cancel()
	inst, err := e.launch(lctx, id)
	if err != nil {
		return nil, WrapError(CodeBrowserUnavailable, err, "start additional browser process")
	}
	inst.onDemand = true
	e.mu.Lock()
	e.instances = append(e.instances, inst)
	e.nextInst = id + 1
	e.mu.Unlock()
	e.Stats.PoolGrowths.Add(1)
	e.log.Info("browser pool grew", "instance", inst.ID, "instances", count+1, "max", e.cfg.MaxPoolSize)
	return inst, nil
}

// pickExisting chooses among running instances.
func (e *Engine) pickExisting() (*Instance, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, NewError(CodeBrowserUnavailable, "engine is shutting down")
	}
	var best *Instance
	for _, inst := range e.instances {
		if !inst.healthy.Load() || inst.draining.Load() {
			continue
		}
		if int(inst.openPages.Load()) >= e.cfg.MaxPagesPerBrowser {
			continue
		}
		if best == nil || inst.openPages.Load() < best.openPages.Load() {
			best = inst
		}
	}
	if best == nil {
		for _, inst := range e.instances {
			if inst.healthy.Load() {
				return nil, NewError(CodeLimitExceeded, "all browser processes are at their page limit (%d pages)", e.cfg.MaxPagesPerBrowser)
			}
		}
		return nil, NewError(CodeBrowserUnavailable, "no healthy browser process available")
	}
	return best, nil
}

// housekeeping retires idle on-demand processes and drains processes that
// exceeded their age or memory budget.
func (e *Engine) housekeeping() {
	e.mu.RLock()
	stop := e.stopHouse
	e.mu.RUnlock()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		e.mu.RLock()
		closed := e.closed
		instances := append([]*Instance{}, e.instances...)
		e.mu.RUnlock()
		if closed {
			return
		}
		now := time.Now()
		for _, inst := range instances {
			if !inst.healthy.Load() {
				continue
			}
			if open := inst.openPages.Load(); open > 0 {
				inst.idleSince.Store(0)
			} else if inst.idleSince.Load() == 0 {
				inst.idleSince.Store(now.UnixNano())
			}
			// Memory and CPU of the process tree, for metrics and the memory
			// budget.
			if rss, cpu := processTreeStats(instancePID(inst)); rss > 0 {
				inst.rssBytes.Store(rss)
				inst.cpuSeconds.Store(math.Float64bits(cpu))
				if e.cfg.MaxRSSMB > 0 && rss > int64(e.cfg.MaxRSSMB)<<20 && inst.startDraining() {
					e.log.Warn("browser process exceeds its memory budget; draining", "instance", inst.ID, "rssMb", rss>>20, "limitMb", e.cfg.MaxRSSMB, "openPages", inst.openPages.Load())
				}
			}
			if max := e.cfg.RecycleAfter.Std(); max > 0 && now.Sub(inst.startedAt) > max && inst.startDraining() {
				e.log.Info("browser process reached its maximum age; draining", "instance", inst.ID, "age", now.Sub(inst.startedAt).Round(time.Second))
			}
			idle := inst.idleSince.Load()
			if inst.openPages.Load() == 0 && idle > 0 {
				idleFor := now.Sub(time.Unix(0, idle))
				switch {
				case inst.draining.Load():
					e.replaceOrRetire(inst)
				case inst.onDemand && e.cfg.IdleRetireAfter.Std() > 0 && idleFor > e.cfg.IdleRetireAfter.Std():
					e.retire(inst, "idle")
				}
			}
		}
	}
}

// replaceOrRetire swaps a draining instance for a fresh one, or simply stops
// it when it was started on demand and the pool is above its minimum.
func (e *Engine) replaceOrRetire(inst *Instance) {
	e.mu.RLock()
	count := len(e.instances)
	e.mu.RUnlock()
	if inst.onDemand && count > e.cfg.PoolSize {
		e.retire(inst, "drained")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), e.cfg.StartupTimeout.Std()+5*time.Second)
	defer cancel()
	if err := e.recycle(ctx, inst); err != nil {
		e.log.Warn("browser recycle failed", "instance", inst.ID, "error", err)
		return
	}
	e.log.Info("browser process replaced", "instance", inst.ID)
}

// retire stops an on-demand instance and removes it from the pool.
func (e *Engine) retire(inst *Instance, reason string) {
	if !inst.healthy.CompareAndSwap(true, false) {
		return
	}
	e.Stats.PoolShrinks.Add(1)
	e.mu.Lock()
	kept := e.instances[:0]
	for _, cur := range e.instances {
		if cur != inst {
			kept = append(kept, cur)
		}
	}
	e.instances = kept
	remaining := len(kept)
	e.mu.Unlock()
	inst.closePages()
	inst.cancel()
	inst.allocCancel()
	e.log.Info("browser process retired", "instance", inst.ID, "reason", reason, "instances", remaining)
}

// instancePID returns the browser process id, or 0.
func instancePID(inst *Instance) int {
	if c := chromedp.FromContext(inst.ctx); c != nil && c.Browser != nil {
		if p := c.Browser.Process(); p != nil {
			return p.Pid
		}
	}
	return 0
}

// Healthy reports whether at least one instance is alive.
func (e *Engine) Healthy() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, inst := range e.instances {
		if inst.healthy.Load() {
			return true
		}
	}
	return false
}

// Version returns the version of the first healthy browser.
func (e *Engine) Version() browser.GetVersionResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, inst := range e.instances {
		if inst.healthy.Load() {
			return inst.version
		}
	}
	if len(e.instances) > 0 {
		return e.instances[0].version
	}
	return browser.GetVersionResult{}
}

// TargetInfo is a JSON view of a browser target.
type TargetInfo struct {
	TargetID         string `json:"targetId" doc:"Target id."`
	Type             string `json:"type" doc:"Target type (page, iframe, service_worker, ...)."`
	Title            string `json:"title" doc:"Target title."`
	URL              string `json:"url" doc:"Target URL."`
	Attached         bool   `json:"attached" doc:"A client is attached."`
	BrowserContextID string `json:"browserContextId,omitempty" doc:"Owning browser context."`
	Instance         int    `json:"instance" doc:"Browser process index."`
}

// Targets lists all targets across the pool.
func (e *Engine) Targets(ctx context.Context) ([]TargetInfo, error) {
	var out []TargetInfo
	for _, inst := range e.Instances() {
		if !inst.healthy.Load() {
			continue
		}
		res, err := chromedp.CallBrowser(inst.ctx, target.GetTargets, target.GetTargetsParams{})
		if err != nil {
			return nil, WrapError(CodeBrowserUnavailable, err, "list targets")
		}
		for _, t := range res.TargetInfos {
			out = append(out, TargetInfo{
				TargetID:         string(t.TargetID),
				Type:             t.Type,
				Title:            t.Title,
				URL:              t.URL,
				Attached:         t.Attached,
				BrowserContextID: string(t.BrowserContextID),
				Instance:         inst.ID,
			})
		}
	}
	return out, nil
}

// RestartAll gracefully recycles every browser process. Sessions are closed.
func (e *Engine) RestartAll(ctx context.Context) error {
	e.Sessions.CloseAll("browser restart")
	for _, inst := range e.Instances() {
		if err := e.recycle(ctx, inst); err != nil {
			return err
		}
	}
	return nil
}

// recycle replaces inst with a fresh process.
func (e *Engine) recycle(ctx context.Context, inst *Instance) error {
	e.mu.RLock()
	closed := e.closed
	e.mu.RUnlock()
	if closed {
		return NewError(CodeBrowserUnavailable, "engine is shutting down")
	}
	fresh, err := e.launch(ctx, inst.ID)
	if err != nil {
		return WrapError(CodeBrowserUnavailable, err, "launch replacement browser")
	}
	e.mu.Lock()
	for idx, cur := range e.instances {
		if cur == inst {
			e.instances[idx] = fresh
		}
	}
	// Counted under the lock so an observer that sees the replacement in
	// Instances() also sees the restart.
	e.Stats.Restarts.Add(1)
	e.mu.Unlock()
	fresh.warm.start()
	inst.healthy.Store(false)
	inst.closePages()
	inst.cancel()
	inst.allocCancel()
	return nil
}

// maybeRecycle recycles an instance that exceeded its page budget and has no
// open pages left.
func (e *Engine) maybeRecycle(inst *Instance) {
	if inst.openPages.Load() > 0 {
		return
	}
	if inst.draining.Load() {
		go e.replaceOrRetire(inst)
		return
	}
	if e.cfg.RecycleAfterPages <= 0 {
		return
	}
	if inst.pagesOpened.Load() < int64(e.cfg.RecycleAfterPages) {
		return
	}
	if !inst.healthy.CompareAndSwap(true, false) {
		return
	}
	inst.healthy.Store(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), e.cfg.StartupTimeout.Std()+5*time.Second)
		defer cancel()
		if err := e.recycle(ctx, inst); err != nil {
			e.log.Warn("browser recycle failed", "instance", inst.ID, "error", err)
		} else {
			e.log.Info("browser process recycled", "instance", inst.ID, "pagesOpened", inst.pagesOpened.Load())
		}
	}()
}

// Stop closes every session and browser process.
func (e *Engine) Stop(ctx context.Context) error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	instances := append([]*Instance{}, e.instances...)
	if e.stopHouse != nil {
		close(e.stopHouse)
	}
	e.mu.Unlock()

	if e.Sessions != nil {
		e.Sessions.stop()
	}
	e.Outbound().CloseIdleConnections()
	var errs []error
	for _, inst := range instances {
		inst.healthy.Store(false)
		inst.warm.stop(true)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := chromedp.Cancel(inst.ctx); err != nil && !errors.Is(err, context.Canceled) {
				errs = append(errs, err)
			}
			inst.allocCancel()
		}()
		select {
		case <-done:
		case <-ctx.Done():
			inst.cancel()
			inst.allocCancel()
		}
	}
	for _, dir := range e.ownTempDirs {
		_ = os.RemoveAll(dir)
	}
	return errors.Join(errs...)
}

// nextID returns a unique identifier.
func (e *Engine) nextID(prefix string) string {
	return fmt.Sprintf("%s_%s", prefix, randomID(12))
}

// newBreaker builds the per-host circuit breaker from limits.breaker.
func newBreaker(cfg config.BreakerConfig) *breaker.Breaker {
	if !cfg.Enabled {
		return nil
	}
	return breaker.New(breaker.Config{
		Window:            cfg.Window.Std(),
		MinRequests:       cfg.MinRequests,
		FailureRatio:      cfg.FailureRatio,
		Cooldown:          cfg.Cooldown.Std(),
		MaxCooldown:       cfg.MaxCooldown.Std(),
		HalfOpenProbes:    cfg.HalfOpenProbes,
		CountServerErrors: cfg.CountServerErrors,
		MaxHosts:          cfg.MaxHosts,
		Exempt:            cfg.ExemptHosts,
	}, nil)
}

// Breaker returns the per-host circuit breaker, or nil when disabled.
func (e *Engine) Breaker() *breaker.Breaker { return e.breaker }

// SetPropagateTrace turns traceparent propagation to target sites on or off
// at run time (telemetry.tracing.propagateToTargets).
func (e *Engine) SetPropagateTrace(on bool) { e.propagateTrace.Store(on) }

// OnNavigation installs an observer called after every navigation with the
// requested lifecycle event, the time it took and the error, if any.
func (e *Engine) OnNavigation(fn func(waitUntil string, d time.Duration, err error)) {
	e.onNavigation.Store(&fn)
}
