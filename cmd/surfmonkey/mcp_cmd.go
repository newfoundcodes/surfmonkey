package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/mcp"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// cmdMCP is "surfmonkey mcp": a Model Context Protocol server on standard
// input and output. Its tools send requests to the one-shot operations of the
// API, either of a private server that lives inside this process or of the
// server at --url.
func cmdMCP(args []string, stdout, stderr io.Writer) int {
	fs, bind := newFlagSet("mcp", stderr)
	var rf remoteFlags
	rf.register(bind, false)
	var maxImage, maxText, concurrency int
	bind.Int(&maxImage, "max-image-bytes")
	bind.Int(&maxText, "max-text-bytes")
	bind.Int(&concurrency, "concurrency")
	cfg, _, err := loadConfig(fs, args)
	if err != nil {
		return configFailure(err, stderr)
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "mcp: unexpected argument %q\n\n%s", fs.Arg(0), helpText(lookupCommand("mcp"), nil))
		return 2
	}
	if maxImage < 0 || maxText < 0 || rf.timeout < 0 || concurrency < 1 {
		fmt.Fprintln(stderr, "mcp: --max-image-bytes, --max-text-bytes and --timeout cannot be negative, and --concurrency is at least 1")
		return 2
	}

	// Standard output belongs to the protocol. Whatever else in this process
	// prints to it (a library, an audit log that writes to standard output)
	// goes to standard error instead, where a client keeps the log.
	protocol := stdout
	if f, ok := stdout.(*os.File); ok && f == os.Stdout {
		os.Stdout = os.Stderr
		defer func() { os.Stdout = f }()
	}

	log, _ := newLogger(cfg.Logging, stderr)
	remoteURL := strings.TrimSpace(rf.url)
	if remoteURL == "" {
		remoteURL = strings.TrimSpace(os.Getenv("SURFMONKEY_URL"))
	}
	key := strings.TrimSpace(rf.key)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("SURFMONKEY_API_KEY"))
	}
	if key == "" && len(cfg.Security.APIKeys) > 0 {
		key = cfg.Security.APIKeys[0]
	}
	header := cfg.Security.APIKeyHeader
	if header == "" {
		header = "X-API-Key"
	}

	var caller mcp.Caller
	mode := "in-process"
	if remoteURL != "" {
		u, err := url.Parse(remoteURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			fmt.Fprintf(stderr, "mcp: --url must be an http or https address such as https://render.example.com, not %q\n", remoteURL)
			return 2
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if rf.insecure {
			transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit operator choice
		}
		caller = &mcp.HTTPCaller{BaseURL: remoteURL, Key: key, KeyHeader: header, Client: &http.Client{Transport: transport}, UserAgent: version.UserAgent()}
		mode = "remote"
	} else {
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
			return 2
		}
		proc := &inProcessServer{cfg: cfg, log: log}
		defer proc.close()
		caller = &mcp.HandlerCaller{Handler: proc.handler, Key: key, KeyHeader: header, UserAgent: version.UserAgent()}
	}

	limits := mcp.DefaultLimits()
	limits.MaxImageBytes, limits.MaxTextBytes = maxImage, maxText
	server := &mcp.Server{
		Name:        "surfmonkey",
		Title:       "Surfmonkey",
		Version:     version.Version,
		Caller:      caller,
		Limits:      limits,
		Concurrency: concurrency,
		CallTimeout: rf.timeout,
		Log:         log,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if mode == "remote" {
		log.Info("mcp server ready", "mode", mode, "server", remoteURL, "tools", len(mcp.DefaultTools()))
	} else {
		log.Info("mcp server ready", "mode", mode, "tools", len(mcp.DefaultTools()), "browser", "starts with the first tool call")
	}
	if err := server.Serve(ctx, stdinReader, protocol); err != nil {
		fmt.Fprintf(stderr, "mcp: %v\n", err)
		return 1
	}
	return 0
}

// inProcessServer is the Surfmonkey server of a surfmonkey mcp that was not
// given a --url: the browser engine and the API handler, started when the
// first tool call needs them and stopped with the process.
//
// It belongs to this process alone. Its data directory is a temporary one,
// its browser profile is a temporary one, and it takes no part in what a
// server on the same machine keeps: no job queue (a shared one included), no
// session snapshots. The URL policy, the limits and the browser settings of
// the configuration apply as they do to a server.
type inProcessServer struct {
	cfg *config.Config
	log *slog.Logger

	mu  sync.Mutex
	h   http.Handler
	srv *api.Server
	dir string
}

// isolated is the configuration of the private server: cfg, with the settings
// that would tie it to other processes switched off and a fresh data
// directory.
func isolated(cfg *config.Config, dir string) *config.Config {
	next := *cfg
	// The tools use the one-shot operations: no jobs, whatever their queue.
	next.Jobs.Enabled = false
	next.Sessions.Persistence.Enabled = false
	// The keys managed through a server's admin API are read from where that
	// server keeps them, when it keeps any, so that a key made for it works.
	// When there is no such file none is made.
	next.Security.KeysFile = ""
	if keysFile := cfg.KeysFilePath(); keysFile != "" {
		if _, err := os.Stat(keysFile); err == nil {
			next.Security.KeysFile = keysFile
		}
	}
	next.DataDir = dir
	next.Browser.UserDataDir = ""
	return &next
}

// handler returns the handler of the private server, starting it the first
// time. A failure to start is returned to the caller and tried again by the
// next one.
func (p *inProcessServer) handler(_ context.Context) (http.Handler, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.h != nil {
		return p.h, nil
	}
	dir, err := os.MkdirTemp("", "surfmonkey-mcp-")
	if err != nil {
		return nil, fmt.Errorf("cannot create a data directory: %w", err)
	}
	cfg := isolated(p.cfg, dir)
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: p.log, Policy: policy, Egress: cfg.Security.Egress})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("the browser could not be set up: %w", err)
	}
	// The browser is not tied to the call that happened to need it first.
	startCtx, cancel := context.WithTimeout(context.Background(), cfg.Browser.StartupTimeout.Std()+10*time.Second)
	err = engine.Start(startCtx)
	cancel()
	if err != nil {
		_ = os.RemoveAll(dir)
		if hint := browser.StartHint(err); hint != "" {
			return nil, fmt.Errorf("the browser did not start: %w (%s)", err, hint)
		}
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	srv, err := api.New(api.Options{Config: cfg, Engine: engine, Logger: p.log, Policy: policy})
	if err != nil {
		_ = engine.Stop(context.Background())
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("the server could not be set up: %w", err)
	}
	srv.StartBackground()
	p.srv, p.h, p.dir = srv, srv.Handler(), dir
	return p.h, nil
}

// close stops the private server and its browser and removes its data.
func (p *inProcessServer) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		timeout := p.cfg.Server.ShutdownTimeout.Std()
		if timeout < 5*time.Second {
			timeout = 5 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		if err := p.srv.Shutdown(ctx); err != nil {
			p.log.Warn("shutdown finished with errors", "error", err)
		}
		cancel()
		p.srv, p.h = nil, nil
	}
	if p.dir != "" {
		_ = os.RemoveAll(p.dir)
		p.dir = ""
	}
}
