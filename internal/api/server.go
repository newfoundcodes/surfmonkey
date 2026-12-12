// Package api implements the Surfmonkey HTTP API: routing, middleware,
// OpenAPI generation and every endpoint.
package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/audit"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/fairqueue"
	"github.com/newfoundcodes/surfmonkey/internal/guards"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/metrics"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
	"github.com/newfoundcodes/surfmonkey/internal/quota"
	"github.com/newfoundcodes/surfmonkey/internal/ratelimit"
	"github.com/newfoundcodes/surfmonkey/internal/redisx"
	"github.com/newfoundcodes/surfmonkey/internal/scripts"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// Server is the Surfmonkey HTTP server.
type Server struct {
	cfg     *config.Config
	engine  *browser.Engine
	log     *slog.Logger
	policy  *urlpolicy.Policy
	jobs    jobs.Service
	limiter ratelimit.Allower
	idem    *idempotencyStore
	rcache  *renderCache // cache.*: the answers to one-shot requests, kept for a while
	closers []func() error

	recordingOnce    sync.Once
	recordingMu      sync.Mutex
	recording        *bool
	slots            *fairqueue.Queue
	router           *Router
	spec             *openapi.Spec
	specJSON         []byte
	specYAML         []byte
	http             *http.Server
	started          time.Time
	sampling         atomic.Pointer[config.SamplingConfig] // logging.sampling, replaced on reload
	live             atomic.Pointer[config.Config]         // what the server runs with: the start configuration plus reloaded settings
	configSchema     []byte
	configSchemaErr  error
	configSchemaOnce sync.Once
	reloadMu         sync.Mutex
	logLevel         *slog.LevelVar
	loader           func() (*config.Config, error)
	node             string
	configPath       string

	drain        drainState
	shutdownReq  chan struct{}
	shutdownOnce sync.Once
	guard        *guards.Guard

	tenantLimiters map[string]ratelimit.Allower
	quotas         quota.Counter
	quotaErrors    atomic.Int64
	snapshots      snapshotState
	keys           *keys.Store
	tokens         *tokenSigner
	scripts        *scripts.Store
	tracing        string // span exporter name, "" or "none" when off
	keysStop       chan struct{}
	auditLog       *auditSink

	metrics         *metrics.Registry
	mRequests       *metrics.Counter
	mDuration       *metrics.Histogram
	mInflight       *metrics.Gauge
	mRateLimited    *metrics.Counter
	mAuthFail       *metrics.Counter
	mSlotWait       *metrics.Histogram
	mOps            *metrics.Counter
	mDiskFree       *metrics.Gauge
	mDiskTotal      *metrics.Gauge
	mReqBytes       *metrics.Counter
	mRespBytes      *metrics.Counter
	mNavDuration    *metrics.Histogram
	mNavigations    *metrics.Counter
	mJobQueueWait   *metrics.Histogram
	mJobRun         *metrics.Histogram
	mJobsFinished   *metrics.Counter
	mWebhooks       *metrics.Counter
	mPolicyDenials  *metrics.Counter
	mInstanceRSS    *metrics.Gauge
	mInstanceCPU    *metrics.Gauge
	mDirUsed        *metrics.Gauge
	mDirFiles       *metrics.Gauge
	mSamples        *metrics.Counter
	mTenantRequests *metrics.Counter
	mQuotaExceeded  *metrics.Counter
	mBreakerRefused *metrics.Counter
	mAborted        *metrics.Counter
	mCache          *metrics.Counter
	mCacheRemoved   *metrics.Gauge
}

// Options configure a Server.
type Options struct {
	Config     *config.Config
	Engine     *browser.Engine
	Logger     *slog.Logger
	Policy     *urlpolicy.Policy
	ConfigPath string
	// LogLevel is the level variable of the logger's handler; a reload
	// changes logging.level through it. Without it the log level needs a
	// restart.
	LogLevel *slog.LevelVar
	// ReloadConfig builds the configuration for a reload the way the server
	// built the one it started with (file, environment, flags). Without it
	// a reload re-reads ConfigPath only.
	ReloadConfig func() (*config.Config, error)
	// Tracing names the configured span exporter (none when tracing is off),
	// for capabilities and system info.
	Tracing string
}

// New creates a server and registers every route.
func New(opts Options) (*Server, error) {
	if opts.Config == nil {
		return nil, errors.New("config is required")
	}
	if opts.Engine == nil {
		return nil, errors.New("engine is required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Policy == nil {
		opts.Policy = urlpolicy.New(opts.Config.Security.URLPolicy)
	}
	s := &Server{
		cfg:         opts.Config,
		engine:      opts.Engine,
		log:         opts.Logger.With("component", "api"),
		policy:      opts.Policy,
		started:     time.Now(),
		configPath:  opts.ConfigPath,
		tracing:     opts.Tracing,
		logLevel:    opts.LogLevel,
		loader:      opts.ReloadConfig,
		shutdownReq: make(chan struct{}),
		node:        opts.Config.ResolvedNodeName(),
	}
	s.live.Store(opts.Config)
	sampling := opts.Config.Logging.Sampling
	s.sampling.Store(&sampling)
	s.engine.Sessions.SetNode(s.node)
	keyStore, err := keys.New(opts.Config.KeysFilePath(), configuredKeys(opts.Config))
	if err != nil {
		return nil, fmt.Errorf("api keys: %w", err)
	}
	s.keys = keyStore
	if err := CheckProfile(opts.Config, keyStore); err != nil {
		return nil, err
	}
	scriptStore, err := scripts.New(opts.Config.Security.Scripts.Dir, opts.Config.Limits.MaxScriptLength)
	if err != nil {
		return nil, fmt.Errorf("registered scripts: %w", err)
	}
	s.scripts = scriptStore
	if n := scriptStore.Count(); n > 0 {
		s.log.Info("registered scripts loaded", "count", n, "dir", opts.Config.Security.Scripts.Dir)
	}
	if s.tokens, err = newTokenSigner(opts.Config.Security.Tokens.Secret); err != nil {
		return nil, fmt.Errorf("token signer: %w", err)
	}
	if s.tokens.ephemeral && opts.Config.Security.Tokens.Enabled && opts.Config.AuthRequired() {
		s.log.Warn("security.tokens.secret is not set: short-lived tokens are signed with a per-process secret and stop working at a restart or on another node")
	}
	if ac := opts.Config.Logging.Audit; ac.Enabled {
		path := ""
		if !ac.Stdout || strings.TrimSpace(ac.Path) != "" {
			path = opts.Config.AuditLogPath()
		}
		al, err := audit.Open(audit.Options{Path: path, Stdout: ac.Stdout, MaxSize: int64(ac.MaxSizeMb) << 20, MaxFiles: ac.MaxFiles})
		if err != nil {
			return nil, err
		}
		s.auditLog = &auditSink{log: al, node: s.node}
		s.auditLog.cfg.includeReads = ac.IncludeReads
		s.closers = append(s.closers, al.Close)
		s.log.Info("audit log enabled", "path", path, "stdout", ac.Stdout)
	}
	slots := opts.Config.Security.MaxConcurrentRequests
	if slots <= 0 {
		slots = 4
	}
	s.slots = fairqueue.New(slots, opts.Config.Security.MaxConcurrentPerClient)
	s.setupTenants()
	if ic := opts.Config.Server.Idempotency; ic.Enabled {
		s.idem = newIdempotencyStore(ic.TTL.Std(), ic.MaxEntries, ic.MaxBodyBytes)
	}
	s.rcache = newRenderCache(opts.Config.Cache)
	s.closers = append(s.closers, s.rcache.Close)
	if opts.Config.Security.RateLimit.Enabled {
		rl := opts.Config.Security.RateLimit
		local := ratelimit.New(rl.RequestsPerSecond, rl.Burst, rl.MaxClients)
		if rl.Redis.Enabled {
			ropts := ratelimit.RedisOptions{
				Address:   rl.Redis.Address,
				Username:  rl.Redis.Username,
				Password:  rl.Redis.Password,
				DB:        rl.Redis.DB,
				KeyPrefix: rl.Redis.KeyPrefix,
				TLS:       rl.Redis.TLS,
				Timeout:   rl.Redis.Timeout.Std(),
				FailOpen:  rl.Redis.FailOpen,
			}
			if rl.Redis.FailOpen {
				ropts.Fallback = local
			}
			shared, err := ratelimit.NewRedis(context.Background(), rl.RequestsPerSecond, rl.Burst, ropts)
			if err != nil {
				return nil, err
			}
			s.limiter = shared
			s.closers = append(s.closers, shared.Close)
			s.log.Info("rate limiter shared through redis", "address", redactAddress(rl.Redis.Address), "failOpen", rl.Redis.FailOpen)
		} else {
			s.limiter = local
		}
	}
	s.guard = s.newGuard(opts.Config)
	counter, err := s.newQuotaCounter(opts.Config)
	if err != nil {
		return nil, err
	}
	s.quotas = counter
	s.setupMetrics()
	if opts.Config.Jobs.Enabled {
		queue := jobs.New(opts.Config.Jobs, opts.Logger, func(ctx context.Context, u string) error {
			return s.policy.CheckCallback(ctx, u, opts.Config.Jobs.AllowedCallbacks)
		}, version.UserAgent())
		s.jobs = queue
		s.jobs.SetNode(s.node)
		queue.SetTransport(s.callbackTransport(opts.Config.Jobs))
		queue.SetHooks(s.jobHooks())
		store, err := newResultStore(opts.Config.Jobs.Results)
		if err != nil {
			return nil, fmt.Errorf("job result store: %w", err)
		}
		if store != nil {
			s.jobs.SetResultStore(store, opts.Config.Jobs.Results.PresignTTL.Std())
		}
		switch {
		case strings.EqualFold(opts.Config.Jobs.Queue.Backend, "redis"):
			conn := opts.Config.JobQueueRedis()
			client, err := redisx.Connect(context.Background(), redisx.Options{Address: conn.Address, Username: conn.Username, Password: conn.Password, DB: conn.DB, TLS: conn.TLS, Timeout: conn.Timeout.Std()})
			if err != nil {
				return nil, fmt.Errorf("job queue: %w", err)
			}
			s.closers = append(s.closers, client.Close)
			cluster, err := jobs.NewCluster(queue, jobs.ClusterOptions{Client: client, KeyPrefix: opts.Config.Jobs.Queue.KeyPrefix, Group: opts.Config.Jobs.Queue.Group, Lease: opts.Config.Jobs.Queue.Lease.Std(), Node: s.node})
			if err != nil {
				return nil, fmt.Errorf("job queue: %w", err)
			}
			s.jobs = cluster
			s.log.Info("job queue shared through redis", "address", redisx.Redact(conn.Address), "group", opts.Config.Jobs.Queue.Group, "consumer", cluster.Consumer(), "lease", opts.Config.Jobs.Queue.Lease.Std())
		case strings.EqualFold(opts.Config.Jobs.Persistence.Backend, "sqlite"):
			path := opts.Config.JobDatabasePath()
			db, err := jobs.NewSQLiteStore(path)
			switch {
			case err == nil:
				s.jobs.SetStore(db)
				s.closers = append(s.closers, db.Close)
				s.log.Info("job records persisted", "store", "sqlite", "path", path)
			case strings.TrimSpace(opts.Config.Jobs.Persistence.Path) == "" && strings.TrimSpace(opts.Config.DataDir) == "":
				// The default location is a convenience; a read-only home or
				// an unwritable state directory must not stop the server.
				s.log.Warn("job database unavailable at the default location; jobs are kept in memory only (set dataDir or jobs.persistence.path)", "path", path, "error", err)
			default:
				return nil, fmt.Errorf("job database: %w", err)
			}
		}
		s.registerJobRunners()
		if s.guard != nil {
			// Workers wait instead of starting jobs that would fail on a
			// full disk; the jobs stay queued and resume when the guard clears.
			s.jobs.SetGate(func() error {
				if s.guard.OK() {
					return nil
				}
				return errors.New(strings.Join(s.guard.Reasons(), "; "))
			})
		}
	}
	s.router = newRouter(s)
	s.registerRoutes()
	spec := s.router.spec.Finish()
	spec.Extensions = map[string]any{
		"x-surfmonkey-actions":     s.actionCatalogue(),
		"x-surfmonkey-error-codes": decorateErrorCodes(errorCodes),
	}
	s.spec = spec
	if s.specJSON, err = spec.JSON(); err != nil {
		return nil, fmt.Errorf("render openapi json: %w", err)
	}
	if s.specYAML, err = spec.YAML(); err != nil {
		return nil, fmt.Errorf("render openapi yaml: %w", err)
	}
	return s, nil
}

// Handler returns the root HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	return s.wrap(s.compression(s.conditional(s.router.mux)))
}

// Spec returns the OpenAPI document.
func (s *Server) Spec() *openapi.Spec { return s.spec }

// SpecJSON returns the rendered OpenAPI JSON.
func (s *Server) SpecJSON() []byte { return s.specJSON }

// Router returns the router (for tests and tooling).
func (s *Server) Router() *Router { return s.router }

// Start begins serving on the configured address. It blocks until the
// listener fails or Shutdown is called.
func (s *Server) Start() error {
	s.startBackground()
	srv := &http.Server{
		Addr:              s.cfg.Server.Addr(),
		Handler:           s.Handler(),
		ReadTimeout:       s.cfg.Server.ReadTimeout.Std(),
		ReadHeaderTimeout: 15 * time.Second,
		WriteTimeout:      s.cfg.Server.WriteTimeout.Std(),
		IdleTimeout:       s.cfg.Server.IdleTimeout.Std(),
		MaxHeaderBytes:    s.cfg.Server.MaxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
	s.http = srv
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", srv.Addr, err)
	}
	scheme := "http"
	if s.cfg.Server.TLS.Enabled {
		scheme = "https"
		tc, err := s.TLSConfig()
		if err != nil {
			_ = ln.Close()
			return err
		}
		srv.TLSConfig = tc
		if tc.ClientAuth != tls.NoClientCert {
			s.log.Info("mutual TLS enabled", "clientAuth", s.cfg.Server.TLS.ClientAuth, "identities", len(s.cfg.Security.ClientCertificates))
		}
	}
	s.log.Info("surfmonkey listening", "url", fmt.Sprintf("%s://%s", scheme, ln.Addr()), "version", version.Version, "operations", s.spec.Stats().Operations, "auth", s.cfg.AuthRequired())
	if s.cfg.Server.TLS.Enabled {
		err = srv.ServeTLS(ln, s.cfg.Server.TLS.CertFile, s.cfg.Server.TLS.KeyFile)
	} else {
		err = srv.Serve(ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// startBackground starts the guard, restores snapshotted sessions and starts
// the job workers; Start calls it before the listener opens.
func (s *Server) startBackground() {
	if s.guard != nil {
		s.guard.Start()
	}
	if s.keysStop == nil {
		s.keysStop = make(chan struct{})
		go s.flushKeys(s.keysStop)
	}
	s.startSnapshots()
	if s.jobs != nil {
		s.jobs.Start()
	}
}

// StartBackground starts what Start starts besides the listener: the
// resource guard, the restoration of snapshotted sessions and the job
// workers. A server that is driven through Handler instead of Start (the MCP
// server of surfmonkey mcp, which has no listener) calls it once.
func (s *Server) StartBackground() { s.startBackground() }

// Shutdown stops the HTTP server, the job queue and the browser engine.
func (s *Server) Shutdown(ctx context.Context) error {
	var errs []error
	s.drain.mu.Lock()
	if s.drain.timer != nil {
		s.drain.timer.Stop()
	}
	s.drain.active, s.drain.done = true, true
	s.drain.mu.Unlock()
	if s.http != nil {
		if err := s.http.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.jobs != nil {
		s.jobs.Stop(ctx)
	}
	if s.guard != nil {
		s.guard.Stop()
	}
	if s.keysStop != nil {
		close(s.keysStop)
		s.keysStop = nil
	}
	if err := s.keys.Flush(); err != nil {
		s.log.Warn("flushing key usage failed", "error", err)
	}
	if err := s.stopSnapshots(ctx); err != nil {
		s.log.Error("session snapshot at shutdown failed", "error", err)
		errs = append(errs, err)
	}
	if err := s.engine.Stop(ctx); err != nil {
		errs = append(errs, err)
	}
	for _, c := range s.closers {
		if err := c(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// tracingExporter names the span exporter for capabilities and system info.
func (s *Server) tracingExporter() string {
	if s.tracing == "" {
		return "none"
	}
	return s.tracing
}

// redactAddress hides credentials embedded in a redis:// style URL.
func redactAddress(addr string) string {
	if i := strings.Index(addr, "://"); i >= 0 {
		if at := strings.LastIndex(addr, "@"); at > i {
			return addr[:i+3] + "***@" + addr[at+1:]
		}
	}
	return addr
}

// PublicURL returns the externally visible base URL.
func (s *Server) PublicURL() string {
	if s.cfg.Server.PublicURL != "" {
		return strings.TrimRight(s.cfg.Server.PublicURL, "/")
	}
	host := s.cfg.Server.Host
	if host == "0.0.0.0" || host == "::" || host == "" {
		host = "localhost"
	}
	scheme := "http"
	if s.cfg.Server.TLS.Enabled {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, fmt.Sprint(s.cfg.Server.Port)))
}

func (s *Server) setupMetrics() {
	r := metrics.NewRegistry()
	s.metrics = r
	s.mRequests = r.Counter("surfmonkey_http_requests_total", "HTTP requests by operation and status class.", "operation", "status")
	s.mDuration = r.Histogram("surfmonkey_http_request_duration_seconds", "HTTP request latency.", metrics.DefaultDurationBuckets, "operation")
	s.mInflight = r.Gauge("surfmonkey_http_requests_in_flight", "HTTP requests currently being served.")
	s.mRateLimited = r.Counter("surfmonkey_rate_limited_total", "Requests rejected by the rate limiter.")
	s.mAuthFail = r.Counter("surfmonkey_auth_failures_total", "Requests rejected for missing or invalid API keys.")
	s.mSlotWait = r.Histogram("surfmonkey_browser_slot_wait_seconds", "Time requests waited for a browser slot.", metrics.DefaultDurationBuckets)
	s.mOps = r.Counter("surfmonkey_browser_operations_total", "Browser operations by kind.", "kind")
	s.mTenantRequests = r.Counter("surfmonkey_tenant_requests_total", "Authenticated requests by tenant (security.tenants).", "tenant")
	s.mQuotaExceeded = r.Counter("surfmonkey_quota_exceeded_total", "Operations refused because a daily or monthly quota was exhausted.", "tenant")
	s.mBreakerRefused = r.Counter("surfmonkey_breaker_refused_total", "Requests answered 503 host_circuit_open because the target host is short-circuited.")
	s.mAborted = r.Counter("surfmonkey_responses_aborted_total", "Responses cut off after they had started: the document could not be read to its end, or the client stopped reading.", "operation")
	s.mSamples = r.Counter("surfmonkey_request_samples_total", "Slow and failing requests whose body was logged (logging.sampling), by reason.", "reason")
	s.mReqBytes = r.Counter("surfmonkey_http_request_bytes_total", "Request body bytes received, by operation.", "operation")
	s.mRespBytes = r.Counter("surfmonkey_http_response_bytes_total", "Response body bytes sent, by operation.", "operation")
	s.mNavDuration = r.Histogram("surfmonkey_navigation_duration_seconds", "Time from the navigation request to the requested lifecycle event, by waitUntil.", metrics.DefaultDurationBuckets, "wait_until")
	s.mNavigations = r.Counter("surfmonkey_navigations_outcome_total", "Navigations by waitUntil and outcome (ok, error).", "wait_until", "outcome")
	s.engine.OnNavigation(func(waitUntil string, d time.Duration, err error) {
		s.mNavDuration.Observe(d.Seconds(), waitUntil)
		outcome := "ok"
		if err != nil {
			outcome = "error"
		}
		s.mNavigations.Inc(waitUntil, outcome)
	})
	s.mJobQueueWait = r.Histogram("surfmonkey_jobs_queue_latency_seconds", "Time jobs waited between submission (or notBefore) and start.", metrics.DefaultDurationBuckets)
	s.mJobRun = r.Histogram("surfmonkey_jobs_run_duration_seconds", "Run time of finished jobs, by type and outcome.", metrics.DefaultDurationBuckets, "type", "outcome")
	s.mJobsFinished = r.Counter("surfmonkey_jobs_finished_total", "Jobs that reached a final state, by type and outcome (succeeded, failed, canceled).", "type", "outcome")
	s.mWebhooks = r.Counter("surfmonkey_webhook_deliveries_total", "Webhook delivery attempts by outcome: delivered, failed (will be retried), gave_up.", "outcome")
	s.mPolicyDenials = r.Counter("surfmonkey_url_policy_denials_total", "URLs refused by the URL policy and the per-key and per-tenant host lists, by reason.", "reason")
	s.mInstanceRSS = r.Gauge("surfmonkey_browser_instance_rss_bytes", "Resident memory of one browser process tree (Linux).", "browser")
	s.mInstanceCPU = r.ObservedCounter("surfmonkey_browser_instance_cpu_seconds_total", "CPU time used by one browser process tree, user plus system (Linux).", "browser")
	s.mDirUsed = r.Gauge("surfmonkey_directory_used_bytes", "Bytes held by the files of a watched directory (downloads, data).", "path")
	s.mDirFiles = r.Gauge("surfmonkey_directory_files", "Files in a watched directory (downloads, data).", "path")
	metrics.RegisterRuntime(r, s.started)
	var lastDenials map[string]int64
	r.BeforeCollect(func() {
		// Per-instance series come and go with the pool; the gauges are
		// rewritten from the current instances at every scrape.
		for _, i := range s.engine.Instances() {
			info := i.Info()
			id := strconv.Itoa(info.ID)
			s.mInstanceRSS.Set(float64(info.RSSBytes), id)
			s.mInstanceCPU.Set(info.CPUSeconds, id)
		}
		// The policy counts denials itself; the counter follows it.
		now := s.policy.Denials()
		for reason, n := range now {
			if d := n - lastDenials[reason]; d > 0 {
				s.mPolicyDenials.Add(d, reason)
			}
		}
		lastDenials = now
	})
	if b := s.engine.Breaker(); b != nil {
		r.GaugeFunc("surfmonkey_breaker_open_hosts", "Hosts whose circuit is open right now (limits.breaker).", func() float64 { return float64(b.OpenCount()) })
		r.CounterFunc("surfmonkey_breaker_trips_total", "Times a host's circuit opened since start.", func() float64 { t, _ := b.Counters(); return float64(t) })
		r.CounterFunc("surfmonkey_breaker_short_circuits_total", "Navigations refused by the circuit breaker since start.", func() float64 { _, sc := b.Counters(); return float64(sc) })
	}
	st := &s.engine.Stats
	r.CounterFunc("surfmonkey_egress_url_denied_total", "Document requests (redirects, frames) refused in flight by the URL policy.", func() float64 { return float64(st.URLDenied.Load()) })
	r.CounterFunc("surfmonkey_egress_redirects_cut_total", "Document requests stopped at limits.maxRedirects.", func() float64 { return float64(st.RedirectsCut.Load()) })
	r.CounterFunc("surfmonkey_egress_oversize_total", "Responses refused or stopped at limits.maxResourceBytes.", func() float64 { return float64(st.Oversize.Load()) })
	r.CounterFunc("surfmonkey_egress_credentials_stripped_total", "Requests sent to third parties without the client's credentials (security.egress.thirdPartyCredentials: false).", func() float64 { return float64(st.CredentialsStripped.Load()) })
	r.GaugeFunc("surfmonkey_sessions_active", "Live browser sessions.", func() float64 { return float64(s.engine.Sessions.Count()) })
	r.GaugeFunc("surfmonkey_browser_instances_healthy", "Healthy browser processes.", func() float64 {
		n := 0
		for _, i := range s.engine.Instances() {
			if i.Healthy() {
				n++
			}
		}
		return float64(n)
	})
	r.GaugeFunc("surfmonkey_browser_pages_open", "Open pages across the pool.", func() float64 {
		n := int64(0)
		for _, i := range s.engine.Instances() {
			n += i.Info().OpenPages
		}
		return float64(n)
	})
	r.GaugeFunc("surfmonkey_browser_warm_pages", "Blank pages ready for one-shot requests across the pool (browser.warmPages).", func() float64 {
		n := 0
		for _, i := range s.engine.Instances() {
			n += i.WarmPages()
		}
		return float64(n)
	})
	r.CounterFunc("surfmonkey_browser_warm_page_hits_total", "One-shot requests that started from a page that was ready.", func() float64 { return float64(s.engine.Stats.WarmHits.Load()) })
	r.CounterFunc("surfmonkey_browser_warm_page_misses_total", "One-shot requests that could have started from a ready page and found none, so they made their own.", func() float64 { return float64(s.engine.Stats.WarmMisses.Load()) })
	r.GaugeFunc("surfmonkey_browser_slots_in_use", "Browser slots currently in use.", func() float64 { return float64(s.slots.InUse()) })
	r.GaugeFunc("surfmonkey_browser_slot_queue_length", "Requests waiting for a browser slot.", func() float64 { return float64(s.slots.Waiting()) })
	r.GaugeFunc("surfmonkey_browser_slots_capacity", "Browser slots this instance offers (security.maxConcurrentRequests).", func() float64 { return float64(s.slots.Capacity()) })
	r.GaugeFunc("surfmonkey_sessions_capacity", "Sessions this instance accepts at the same time (sessions.max).", func() float64 { return float64(s.cfg.Sessions.Max) })
	r.GaugeFunc("surfmonkey_ready", "1 while /readyz answers 200: a healthy browser, no drain and no resource guard tripped.", func() float64 {
		if s.engine.Healthy() && !s.Draining() && s.resourcesOK() {
			return 1
		}
		return 0
	})
	r.CounterFunc("surfmonkey_outbound_requests_total", "Requests the server sends by itself: webhook deliveries and the fetches of PDF header and footer templates.", func() float64 { return float64(s.engine.Outbound().Stats().Requests) })
	r.CounterFunc("surfmonkey_outbound_connections_opened_total", "Connections opened for them; the difference to the requests is what reusing connections saved.", func() float64 { return float64(s.engine.Outbound().Stats().Dials) })
	s.mCache = r.Counter("surfmonkey_cache_requests_total", "Requests to an operation whose answers the render cache can keep, while it is on, by what it did: hit (answered without opening the page), miss (rendered and kept), refresh (rendered and kept because the request asked for a fresh answer) or bypass (rendered and not kept: not a request whose answer can be kept).", "operation", "result")
	r.GaugeFunc("surfmonkey_cache_entries", "Answers the render cache holds.", func() float64 { return float64(s.rcache.store.Stats().Entries) })
	r.GaugeFunc("surfmonkey_cache_bytes", "Memory the answers in the render cache take: bodies, headers and what each entry costs (cache.maxBytes bounds it).", func() float64 { return float64(s.rcache.store.Stats().Bytes) })
	s.mCacheRemoved = r.ObservedCounter("surfmonkey_cache_evictions_total", "Answers removed from the render cache, by reason: expired (they reached cache.ttl), capacity (the cache was over cache.maxEntries or cache.maxBytes) or purged (an administrator's purge, a reload that changed what answers depend on, or the cache being switched off).", "reason")
	r.BeforeCollect(func() {
		st := s.rcache.store.Stats()
		s.mCacheRemoved.Set(float64(st.Expired), "expired")
		s.mCacheRemoved.Set(float64(st.Evicted), "capacity")
		s.mCacheRemoved.Set(float64(st.Purged), "purged")
	})
	r.CounterFunc("surfmonkey_browser_pages_opened_total", "Pages opened since start.", func() float64 { return float64(s.engine.Stats.PagesOpened.Load()) })
	r.CounterFunc("surfmonkey_browser_navigations_total", "Navigations since start.", func() float64 { return float64(s.engine.Stats.Navigations.Load()) })
	r.CounterFunc("surfmonkey_browser_screenshots_total", "Screenshots since start.", func() float64 { return float64(s.engine.Stats.Screenshots.Load()) })
	r.CounterFunc("surfmonkey_browser_pdfs_total", "PDFs since start.", func() float64 { return float64(s.engine.Stats.PDFs.Load()) })
	r.CounterFunc("surfmonkey_browser_errors_total", "Failed browser operations since start.", func() float64 { return float64(s.engine.Stats.Errors.Load()) })
	r.CounterFunc("surfmonkey_browser_restarts_total", "Browser process restarts since start.", func() float64 { return float64(s.engine.Stats.Restarts.Load()) })
	r.GaugeFunc("surfmonkey_uptime_seconds", "Server uptime.", func() float64 { return time.Since(s.started).Seconds() })
	r.GaugeFunc("surfmonkey_draining", "1 while the instance refuses new work (drain in progress).", func() float64 {
		if s.Draining() {
			return 1
		}
		return 0
	})
	if s.guard != nil {
		r.GaugeFunc("surfmonkey_resource_guard_tripped", "1 while a resource guard (disk, shared memory, browser memory) refuses new work.", func() float64 {
			if s.guard.OK() {
				return 0
			}
			return 1
		})
		r.GaugeFunc("surfmonkey_browser_rss_bytes", "Resident memory of all browser process trees (Linux).", func() float64 {
			return float64(s.guard.Status().BrowserRSSBytes)
		})
		s.mDiskFree = r.Gauge("surfmonkey_disk_free_bytes", "Free bytes on the filesystem of a watched directory.", "path")
		s.mDiskTotal = r.Gauge("surfmonkey_disk_total_bytes", "Size of the filesystem of a watched directory.", "path")
		s.publishGuardSample(s.guard.Status())
	}
	r.GaugeFunc("surfmonkey_jobs_queued", "Queued jobs.", func() float64 {
		if s.jobs == nil {
			return 0
		}
		return float64(s.jobs.Stats().Queued)
	})
	r.GaugeFunc("surfmonkey_jobs_workers", "Job workers this instance runs (jobs.workers).", func() float64 {
		if s.jobs == nil {
			return 0
		}
		return float64(s.cfg.Jobs.Workers)
	})
	r.GaugeFunc("surfmonkey_jobs_running", "Running jobs.", func() float64 {
		if s.jobs == nil {
			return 0
		}
		return float64(s.jobs.Stats().Running)
	})
}

// callbackTransport is what carries the webhooks: the connections that the server shares with the fetches of PDF
// templates. With jobs.allowedCallbacks the operator named the hosts, and a receiver may well be on a private
// network, so the connection goes where the name leads. Without the list the URL policy judges the address that each
// connection goes to, as it judged the URL when the job was submitted, so that a name that moved since then does not
// lead the delivery somewhere that the policy refuses.
func (s *Server) callbackTransport(cfg config.JobsConfig) http.RoundTripper {
	if len(cfg.AllowedCallbacks) > 0 {
		return s.engine.Outbound().Open()
	}
	return s.engine.Outbound().Guarded()
}

// limits is the live limits snapshot: the engine holds it so that a
// configuration reload changes what the API checks and what the browser
// enforces in one step.
func (s *Server) limits() config.LimitsConfig { return s.engine.Limits() }

// acquireSlot waits for a browser slot. Waiting requests are served
// round-robin between clients (API key, or IP without keys) so one busy
// caller cannot starve the others; security.maxConcurrentPerClient
// additionally caps the slots a single client may hold.
func (s *Server) acquireSlot(ctx context.Context, client string) (func(), error) {
	start := time.Now()
	wait := s.cfg.Security.QueueTimeout.Std()
	if wait <= 0 {
		wait = 30 * time.Second
	}
	_, endSpan := traceSlotWait(ctx, client)
	release, err := s.slots.Acquire(ctx, client, wait)
	endSpan(err, time.Since(start))
	if t := timingsFrom(ctx); t != nil {
		t.add("slot", time.Since(start))
	}
	switch {
	case err == nil:
		s.mSlotWait.Observe(time.Since(start).Seconds())
		return release, nil
	case errors.Is(err, fairqueue.ErrTimeout):
		if cap := s.slots.CapFor(client); cap > 0 && s.slots.Held(client) >= cap {
			return nil, Errorf(http.StatusTooManyRequests, "too_many_concurrent", "this client already holds %d of its %d browser slots; wait for a request to finish", s.slots.Held(client), cap)
		}
		return nil, Errorf(http.StatusServiceUnavailable, browser.CodeBrowserUnavailable, "all %d browser slots are busy; retry later", s.slots.Capacity())
	default:
		return nil, Errorf(499, browser.CodeCanceled, "request canceled while waiting for a browser slot")
	}
}

// slotClient identifies the caller for fair queuing: the API key when there
// is one, the client IP otherwise.
func (s *Server) slotClient(c *Ctx) string {
	if c.Tenant != nil {
		return tenantClient(c.Tenant.Name)
	}
	return c.callerID()
}

// newResultStore builds the configured job result backend; nil keeps the
// queue's in-memory default.
func newResultStore(cfg config.ResultsConfig) (jobs.ResultStore, error) {
	switch strings.ToLower(cfg.Backend) {
	case "", "memory":
		return nil, nil
	case "dir":
		return jobs.NewDirStore(cfg.Dir)
	case "s3":
		return jobs.NewS3Store(jobs.S3Options{
			Endpoint: cfg.S3.Endpoint, Region: cfg.S3.Region, Bucket: cfg.S3.Bucket, Prefix: cfg.S3.Prefix,
			AccessKey: cfg.S3.AccessKey, SecretKey: cfg.S3.SecretKey, SessionToken: cfg.S3.SessionToken,
			PathStyle: cfg.S3.PathStyle, PublicBase: cfg.S3.PublicBase,
		})
	default:
		return nil, fmt.Errorf("unknown backend %q", cfg.Backend)
	}
}

// flushKeys persists last-used times of API keys now and then.
func (s *Server) flushKeys(stop <-chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if err := s.keys.Flush(); err != nil {
				s.log.Warn("flushing key usage failed", "error", err)
			}
		}
	}
}
