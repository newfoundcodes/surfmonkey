// Command surfmonkey runs the Surfmonkey browser automation server and a few
// helper commands.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/devices"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/redisx"
	"github.com/newfoundcodes/surfmonkey/internal/telemetry"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

const usage = `Surfmonkey - headless Chromium as an HTTP API

Usage:
  surfmonkey [serve] [flags]        Start the HTTP server (default command)
  surfmonkey version                Print build information
  surfmonkey openapi [-o file] [--yaml]
                                    Print the OpenAPI document
  surfmonkey config init [-o file]  Write a commented default configuration file
  surfmonkey config show            Print the effective configuration
  surfmonkey config validate        Validate the configuration and exit
  surfmonkey config env             List environment variables and flags
  surfmonkey config schema [-o file]
                                    Print the JSON Schema of the configuration file
  surfmonkey devices [query]        List device presets
  surfmonkey reference [--json] [-o file]
                                    Print every catalogue (devices, actions, error codes, config, ...)
  surfmonkey doctor                 Check the environment (browser, config)
  surfmonkey browser <info|install|path|verify|clean|lock>
                                    Inspect or unpack the Chromium build embedded in this binary
  surfmonkey health [--url URL]     Probe a running server (exit code 0 when healthy)
  surfmonkey proxy --node URL ...   Front several nodes, routing sessions to the node that holds them
  surfmonkey keys generate|hash     Mint an API key or hash an existing one for security.keys
  surfmonkey profile <kind>         Capture a CPU, heap or other Go profile from a running server
  surfmonkey shot <url> [-o file]   Take a screenshot without starting the server
  surfmonkey pdf <url> [-o file]    Print a page to PDF without starting the server
  surfmonkey help                   Show this help

Global flags (also accepted by serve):
  --config <path>                   Configuration file (YAML or JSON)
  --<section>.<key> <value>         Override any configuration value, e.g. --server.port 8080

Environment:
  SURFMONKEY_CONFIG                 Configuration file path
  SURFMONKEY_<SECTION>_<KEY>        Override any configuration value, e.g. SURFMONKEY_SERVER_PORT=8080

Run "surfmonkey config env" to list every setting.
`

func main() {
	bundled.SetInstalledBy("surfmonkey " + version.Version)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "serve", "server", "run", "start":
		return cmdServe(args, stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, version.String())
		if m, err := bundled.Get(); err == nil {
			fmt.Fprintf(stdout, "embedded browser: %s %s (%s)\n", m.Name, m.Version, m.Platform)
		} else {
			fmt.Fprintln(stdout, "embedded browser: none (uses a system installation)")
		}
		return 0
	case "browser", "chromium", "chrome":
		return cmdBrowser(args, stdout, stderr)
	case "openapi", "spec":
		return cmdOpenAPI(args, stdout, stderr)
	case "config":
		return cmdConfig(args, stdout, stderr)
	case "devices":
		return cmdDevices(args, stdout)
	case "reference", "ref":
		return cmdReference(args, stdout, stderr)
	case "doctor", "check":
		return cmdDoctor(args, stdout, stderr)
	case "health", "healthcheck":
		return cmdHealth(args, stdout, stderr)
	case "proxy":
		return cmdProxy(args, stdout, stderr)
	case "keys":
		return cmdKeys(args, stdout, stderr)
	case "sessions", "session":
		return cmdSessions(args, stdout, stderr)
	case "jobs", "job":
		return cmdJobs(args, stdout, stderr)
	case "reload":
		return cmdReload(args, stdout, stderr)
	case "profile", "pprof":
		return cmdProfile(args, stdout, stderr)
	case "shot", "screenshot":
		return cmdCapture(args, stdout, stderr, false)
	case "pdf":
		return cmdCapture(args, stdout, stderr, true)
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
	return 2
}

// loadConfig builds the configuration from file, environment and flags. The
// --config flag is read first so that the remaining flags override the file.
func loadConfig(fs *flag.FlagSet, args []string) (*config.Config, string, error) {
	cfg, path, _, err := loadConfigArgs(fs, args, false)
	return cfg, path, err
}

// loadConfigInterspersed is loadConfig for commands that take operands among
// their flags (sessions kill ID --url ...): it returns the operands in order.
// Everything after a bare -- is an operand.
func loadConfigInterspersed(fs *flag.FlagSet, args []string) (*config.Config, []string, error) {
	cfg, _, operands, err := loadConfigArgs(fs, args, true)
	return cfg, operands, err
}

func loadConfigArgs(fs *flag.FlagSet, args []string, interspersed bool) (*config.Config, string, []string, error) {
	path := scanConfigFlag(args)
	cfg, usedPath, err := config.Load(path, true)
	if err != nil {
		return nil, usedPath, nil, err
	}
	var ignore string
	fs.StringVar(&ignore, "config", "", "configuration file (YAML or JSON)")
	config.RegisterFlags(cfg, fs)
	var operands []string
	if interspersed {
		operands, err = parseInterspersed(fs, args)
	} else {
		err = fs.Parse(args)
	}
	if err != nil {
		return nil, usedPath, nil, err
	}
	if err := config.ResolveSecrets(cfg); err != nil {
		return nil, usedPath, nil, err
	}
	return cfg, usedPath, operands, nil
}

// parseInterspersed parses flags that may come before, between or after the
// operands, which the flag package alone does not (it stops at the first
// operand).
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var operands []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return operands, nil
		}
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(operands, rest...), nil
		}
		operands = append(operands, rest[0])
		args = rest[1:]
	}
}

// scanConfigFlag extracts the value of --config from the raw arguments.
func scanConfigFlag(args []string) string {
	for i, a := range args {
		switch {
		case a == "--config" || a == "-config":
			if i+1 < len(args) {
				return args[i+1]
			}
		case strings.HasPrefix(a, "--config="):
			return strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-config="):
			return strings.TrimPrefix(a, "-config=")
		}
	}
	return ""
}

// newLogger builds the logger and the level variable behind it, so a
// configuration reload can change logging.level without a new handler.
func newLogger(cfg config.LoggingConfig, w io.Writer) (*slog.Logger, *slog.LevelVar) {
	if cfg.File != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.File), 0o755); err == nil {
			if f, err := os.OpenFile(cfg.File, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
				w = f
			} else {
				fmt.Fprintf(w, "cannot open log file %s: %v; logging to stderr\n", cfg.File, err)
			}
		}
	}
	level := new(slog.LevelVar)
	level.Set(cfg.SlogLevel())
	opts := &slog.HandlerOptions{Level: level, AddSource: cfg.AddSource}
	if strings.ToLower(cfg.Format) == "json" {
		return slog.New(slog.NewJSONHandler(w, opts)), level
	}
	return slog.New(slog.NewTextHandler(w, opts)), level
}

// serveEnv is what the server needs besides its configuration: the log level
// variable and a way to build the configuration again for a reload.
type serveEnv struct {
	Level  *slog.LevelVar
	Reload func() (*config.Config, error)
}

func cmdServe(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
	}
	cfg, path, err := loadConfig(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 2
	}
	log, level := newLogger(cfg.Logging, stderr)
	slog.SetDefault(log)
	if path != "" {
		log.Info("configuration loaded", "file", path)
	}
	// A reload builds the configuration the way it was built now: the same
	// file, the environment and the same flags.
	env := serveEnv{Level: level, Reload: func() (*config.Config, error) {
		rfs := flag.NewFlagSet("reload", flag.ContinueOnError)
		rfs.SetOutput(io.Discard)
		fresh, _, err := loadConfig(rfs, args)
		return fresh, err
	}}
	if isWindowsService() {
		return runWindowsService(cfg, path, log, env)
	}
	return serve(context.Background(), cfg, path, log, env)
}

// serve starts the engine and the HTTP server and blocks until a signal or
// ctx cancellation.
func serve(ctx context.Context, cfg *config.Config, configPath string, log *slog.Logger, env serveEnv) int {
	if ctx == nil {
		ctx = context.Background()
	}
	tracing, err := setupTracing(ctx, cfg, log)
	if err != nil {
		log.Error("tracing setup failed", "error", err)
		return 1
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tracing.Shutdown(flushCtx)
	}()
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: log, Policy: policy, Egress: cfg.Security.Egress, PropagateTrace: cfg.Telemetry.Tracing.Enabled && cfg.Telemetry.Tracing.PropagateToTargets})
	if err != nil {
		log.Error("engine setup failed", "error", err)
		return 1
	}
	startCtx, cancel := context.WithTimeout(ctx, cfg.Browser.StartupTimeout.Std()+10*time.Second)
	err = engine.Start(startCtx)
	cancel()
	if err != nil {
		log.Error("browser start failed", "error", err)
		if hint := browser.StartHint(err); hint != "" {
			log.Error("hint", "message", hint)
		}
		return 1
	}
	srv, err := api.New(api.Options{Config: cfg, Engine: engine, Logger: log, Policy: policy, ConfigPath: configPath, Tracing: tracing.Exporter(), LogLevel: env.Level, ReloadConfig: env.Reload})
	if err != nil {
		log.Error("server setup failed", "error", err)
		_ = engine.Stop(context.Background())
		return 1
	}

	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	stopReload := watchReload(srv, log)
	defer stopReload()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Start() }()
	select {
	case err := <-errCh:
		if err != nil {
			log.Error("server failed", "error", err)
			_ = engine.Stop(context.Background())
			return 1
		}
		return 0
	case <-srv.ShutdownRequests():
		log.Info("shutting down (requested through the drain API)")
	case <-sigCtx.Done():
		// Rolling restart etiquette: fail readiness first and keep serving
		// while load balancers notice (drainDelay), then give open sessions
		// a chance to finish (sessionHandoff), then close.
		drainDelay, handoff := cfg.Server.DrainDelay.Std(), cfg.Server.SessionHandoff.Std()
		log.Info("shutting down", "drainDelay", drainDelay.String(), "sessionHandoff", handoff.String())
		srv.StartDrain(drainDelay+handoff, "shutting down", "signal", false, false)
		stop() // a second signal interrupts the drain and shuts down at once
		second, cancelSecond := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		if drainDelay > 0 {
			select {
			case <-time.After(drainDelay):
			case <-second.Done():
				log.Warn("second signal received; skipping the drain delay")
			}
		}
		if second.Err() == nil && handoff > 0 {
			if left := srv.WaitForHandoff(second, handoff); left > 0 {
				log.Warn("hand-off period over with sessions still open; closing them", "sessions", left)
			}
		}
		cancelSecond()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout.Std())
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Warn("shutdown finished with errors", "error", err)
	}
	log.Info("goodbye")
	return 0
}

// offlineServer builds a server without starting browsers, for commands that
// only need the route table.
func offlineServer(cfg *config.Config) (*api.Server, error) {
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		return nil, err
	}
	return api.New(api.Options{Config: cfg, Engine: engine, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

func cmdOpenAPI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("openapi", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var out string
	var asYAML bool
	fs.StringVar(&out, "o", "", "write the document to this file instead of stdout")
	fs.BoolVar(&asYAML, "yaml", false, "render YAML instead of JSON")
	cfg, _, err := loadConfig(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	if out != "" && (strings.HasSuffix(out, ".yaml") || strings.HasSuffix(out, ".yml")) {
		asYAML = true
	}
	srv, err := offlineServer(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	var data []byte
	if asYAML {
		data, err = srv.Spec().YAML()
	} else {
		data, err = srv.Spec().JSON()
		data = append(data, '\n')
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if out == "" {
		_, _ = stdout.Write(data)
		return 0
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	st := srv.Spec().Stats()
	fmt.Fprintf(stdout, "wrote %s (%d paths, %d operations, %d schemas)\n", out, st.Paths, st.Operations, st.Schemas)
	return 0
}

func cmdConfig(args []string, stdout, stderr io.Writer) int {
	sub := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("config "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var out string
	fs.StringVar(&out, "o", "", "output file")
	switch sub {
	case "init":
		if err := fs.Parse(args); err != nil {
			return 2
		}
		doc, err := config.Default().MarshalYAMLDocument()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		// The first line makes editors with a YAML language server validate
		// and complete the file against the published schema.
		data := append([]byte(config.SchemaHeader+"\n"), doc...)
		if out == "" {
			_, _ = stdout.Write(data)
			return 0
		}
		if _, err := os.Stat(out); err == nil {
			fmt.Fprintf(stderr, "refusing to overwrite existing file %s\n", out)
			return 1
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "wrote %s\n", out)
		return 0
	case "show", "validate":
		cfg, path, err := loadConfig(fs, args)
		if err != nil {
			fmt.Fprintf(stderr, "configuration error: %v\n", err)
			return 2
		}
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
			return 2
		}
		if sub == "validate" {
			if path != "" {
				fmt.Fprintf(stdout, "%s is valid\n", path)
			} else {
				fmt.Fprintln(stdout, "configuration is valid (defaults, environment and flags)")
			}
			return 0
		}
		data, err := cfg.Redacted().MarshalYAMLDocument()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if path != "" {
			fmt.Fprintf(stdout, "# loaded from %s\n", path)
		}
		_, _ = stdout.Write(data)
		return 0
	case "schema":
		if err := fs.Parse(args); err != nil {
			return 2
		}
		data, err := config.Schema()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if out == "" {
			_, _ = stdout.Write(data)
			return 0
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "wrote %s\n", out)
		return 0
	case "env", "vars", "flags":
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "FLAG\tENVIRONMENT VARIABLE\tTYPE\tDEFAULT\tDESCRIPTION")
		for _, f := range config.Fields(config.Default()) {
			fmt.Fprintf(tw, "--%s\t%s\t%s\t%s\t%s\n", f.Flag, f.Env, f.Type, f.Default, f.Doc)
		}
		_ = tw.Flush()
		return 0
	}
	fmt.Fprintf(stderr, "unknown config subcommand %q (init, show, validate, env, schema)\n", sub)
	return 2
}

func cmdDevices(args []string, stdout io.Writer) int {
	q := strings.Join(args, " ")
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCATEGORY\tVIEWPORT\tSCALE\tTOUCH")
	for _, d := range devices.Search(q, "") {
		fmt.Fprintf(tw, "%s\t%s\t%dx%d\t%g\t%v\n", d.Name, d.Category, d.Width, d.Height, d.DeviceScaleFactor, d.HasTouch)
	}
	_ = tw.Flush()
	return 0
}

func cmdReference(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reference", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var out string
	var asJSON bool
	fs.StringVar(&out, "o", "", "write the catalogue to this file instead of stdout")
	fs.BoolVar(&asJSON, "json", false, "print JSON instead of a summary")
	cfg, _, err := loadConfig(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	srv, err := offlineServer(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	ref := srv.Reference()
	if out != "" || asJSON {
		data, err := json.MarshalIndent(ref, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		data = append(data, '\n')
		if out == "" {
			_, _ = stdout.Write(data)
			return 0
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "wrote %s (%d devices, %d actions, %d error codes, %d config fields)\n", out, len(ref.Devices), len(ref.Actions), len(ref.ErrorCodes), len(ref.Config))
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "CATALOGUE\tENTRIES\tENDPOINT\n")
	fmt.Fprintf(tw, "devices\t%d\tGET /api/v1/reference/devices\n", len(ref.Devices))
	fmt.Fprintf(tw, "network presets\t%d\tGET /api/v1/reference/network-presets\n", len(ref.NetworkPresets))
	fmt.Fprintf(tw, "keys\t%d\tGET /api/v1/reference/keys\n", len(ref.Keys.Keys))
	fmt.Fprintf(tw, "resource types\t%d\tGET /api/v1/reference/resource-types\n", len(ref.ResourceTypes))
	fmt.Fprintf(tw, "error reasons\t%d\tGET /api/v1/reference/error-reasons\n", len(ref.ErrorReasons))
	fmt.Fprintf(tw, "paper formats\t%d\tGET /api/v1/reference/paper-formats\n", len(ref.PaperFormats))
	fmt.Fprintf(tw, "wait strategies\t%d\tGET /api/v1/reference/wait-until\n", len(ref.WaitUntil))
	fmt.Fprintf(tw, "actions\t%d\tGET /api/v1/reference/actions\n", len(ref.Actions))
	fmt.Fprintf(tw, "denied cdp methods\t%d\tGET /api/v1/reference/cdp-denied\n", len(ref.DeniedCDP))
	fmt.Fprintf(tw, "error codes\t%d\tGET /api/v1/reference/error-codes\n", len(ref.ErrorCodes))
	fmt.Fprintf(tw, "permissions\t%d\tGET /api/v1/reference/permissions\n", len(ref.Permissions))
	fmt.Fprintf(tw, "config fields\t%d\tsurfmonkey config env\n", len(ref.Config))
	fmt.Fprintf(tw, "metrics\t%d\tGET /metrics\n", len(ref.Metrics))
	fmt.Fprintf(tw, "api tags\t%d\tGET /openapi.json\n", len(ref.Tags))
	_ = tw.Flush()
	fmt.Fprintln(stdout, "\nUse --json for the full catalogue.")
	return 0
}

func cmdDoctor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg, path, err := loadConfig(fs, args)
	if err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	ok := true
	report := func(name string, err error, detail string) {
		if err != nil {
			ok = false
			fmt.Fprintf(stdout, "[FAIL] %-14s %v\n", name, err)
			return
		}
		fmt.Fprintf(stdout, "[ OK ] %-14s %s\n", name, detail)
	}
	fmt.Fprintln(stdout, version.String())
	if path != "" {
		report("config", nil, path)
	} else {
		report("config", nil, "defaults (no file found)")
	}
	report("validate", cfg.Validate(), "configuration is valid")
	reportUser(stdout)
	if cfg.Jobs.Enabled && strings.EqualFold(cfg.Jobs.Queue.Backend, "redis") {
		conn := cfg.JobQueueRedis()
		rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
		client, err := redisx.Connect(rctx, redisx.Options{Address: conn.Address, Username: conn.Username, Password: conn.Password, DB: conn.DB, TLS: conn.TLS, Timeout: conn.Timeout.Std()})
		if err != nil {
			report("job queue", err, "")
		} else {
			n, _ := jobs.NewRedisStore(client, cfg.Jobs.Queue.KeyPrefix, cfg.Jobs.Retention.Std()).Count(rctx)
			_ = client.Close()
			report("job queue", nil, fmt.Sprintf("redis %s, group %s (%d stored jobs)", redisx.Redact(conn.Address), cfg.Jobs.Queue.Group, n))
		}
		rcancel()
	} else if cfg.Jobs.Enabled && strings.EqualFold(cfg.Jobs.Persistence.Backend, "sqlite") {
		dbPath := cfg.JobDatabasePath()
		if st, err := jobs.NewSQLiteStore(dbPath); err != nil {
			report("job store", err, "")
		} else {
			n, _ := st.Count(context.Background())
			_ = st.Close()
			report("job store", nil, fmt.Sprintf("sqlite %s (%d stored jobs)", dbPath, n))
		}
	}
	if m, err := bundled.Verify(); err == nil {
		report("embedded", nil, fmt.Sprintf("%s %s (%s), unpacks into %s", m.Name, m.Version, m.Platform, bundled.Dir(cfg.Browser.BundleDir)))
	} else if errors.Is(err, bundled.ErrNotBundled) {
		fmt.Fprintln(stdout, "[WARN] embedded        this build has no embedded browser; a system installation is required")
	} else {
		report("embedded", err, "")
	}
	rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Minute)
	exe, source, _, err := browser.ResolveExecutable(rctx, cfg.Browser, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rcancel()
	report("browser", err, fmt.Sprintf("%s (%s)", exe, source))
	if err == nil {
		engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), cfg.Browser.StartupTimeout.Std())
			err = engine.Start(ctx)
			cancel()
			if err == nil {
				v := engine.Version()
				report("launch", nil, fmt.Sprintf("%s (protocol %s, V8 %s)", v.Product, v.ProtocolVersion, v.JsVersion))
				switch rt := engine.Runtime(); {
				case rt.SandboxFallback:
					fmt.Fprintln(stdout, "[WARN] sandbox        the Chromium sandbox is unavailable here; the browser runs without it (browser.sandboxFallback)")
				case !rt.Sandbox:
					fmt.Fprintln(stdout, "[WARN] sandbox        browser.noSandbox is enabled")
				case cfg.Browser.SandboxFallback && runtime.GOOS == "linux":
					fmt.Fprintln(stdout, "[ OK ] sandbox        on (browser.sandboxFallback is true: a host that cannot sandbox would run without it; the packages set it to false)")
				default:
					fmt.Fprintln(stdout, "[ OK ] sandbox        on")
				}
				if cfg.Browser.Hardened {
					fmt.Fprintln(stdout, "[ OK ] hardened       browser.hardened is on: no self-initiated network traffic, no local integrations, no prompts")
				} else {
					fmt.Fprintln(stdout, "[INFO] hardened       browser.hardened is off; turn it on when rendering pages you do not control (surfmonkey browser flags lists the switches)")
				}
				sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
				sess, serr := engine.Sessions.Create(sctx, browser.SessionOptions{}, true)
				if serr == nil {
					pg, perr := sess.NewPage(sctx, browser.PageOptions{})
					if perr == nil {
						_, nerr := pg.Navigate(sctx, browser.NavigateOptions{HTML: "<html><body><h1>Surfmonkey</h1></body></html>"})
						report("render", nerr, "rendered a test document")
						if nerr == nil {
							shot, cerr := pg.Screenshot(sctx, browser.ScreenshotOptions{})
							if cerr == nil {
								report("screenshot", nil, fmt.Sprintf("%dx%d png, %d bytes", shot.Width, shot.Height, shot.Size))
							} else {
								report("screenshot", cerr, "")
							}
						}
					} else {
						report("render", perr, "")
					}
					_ = engine.Sessions.Close(sess.ID, "doctor")
				} else {
					report("render", serr, "")
				}
				scancel()
				stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
				_ = engine.Stop(stopCtx)
				stopCancel()
			} else {
				report("launch", err, "")
				if hint := browser.StartHint(err); hint != "" {
					fmt.Fprintf(stdout, "       hint: %s\n", hint)
				}
			}
		}
	}
	if cfg.Security.APIKeys == nil {
		fmt.Fprintln(stdout, "[WARN] auth           no API keys configured; the API is open to anyone who can reach it")
	}
	if cfg.Server.Host != "127.0.0.1" && cfg.Server.Host != "localhost" && !cfg.AuthRequired() {
		fmt.Fprintln(stdout, "[WARN] exposure       the server binds to a non-loopback address without authentication")
	}
	if !ok {
		return 1
	}
	fmt.Fprintln(stdout, "all checks passed")
	return 0
}

// cmdHealth probes the health endpoint of a running server.
func cmdHealth(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var rawURL string
	var timeout time.Duration
	fs.StringVar(&rawURL, "url", "", "health endpoint URL (defaults to the configured server address)")
	fs.DurationVar(&timeout, "timeout", 5*time.Second, "request timeout")
	cfg, _, err := loadConfig(fs, args)
	if err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	if rawURL == "" {
		host := cfg.Server.Host
		if host == "0.0.0.0" || host == "::" || host == "" {
			host = "127.0.0.1"
		}
		scheme := "http"
		if cfg.Server.TLS.Enabled {
			scheme = "https"
		}
		rawURL = fmt.Sprintf("%s://%s/health", scheme, net.JoinHostPort(host, fmt.Sprint(cfg.Server.Port)))
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get(rawURL)
	if err != nil {
		fmt.Fprintf(stderr, "unhealthy: %v\n", err)
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "unhealthy: HTTP %d %s\n", resp.StatusCode, strings.TrimSpace(string(body)))
		return 1
	}
	fmt.Fprintf(stdout, "healthy: %s\n", strings.TrimSpace(string(body)))
	return 0
}

func cmdCapture(args []string, stdout, stderr io.Writer, pdf bool) int {
	name := "shot"
	if pdf {
		name = "pdf"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var out, device, waitUntil, format, selector string
	var fullPage bool
	var width, height int
	var quality int
	fs.StringVar(&out, "o", "", "output file (default screenshot.png / page.pdf)")
	fs.StringVar(&device, "device", "", "device preset")
	fs.StringVar(&waitUntil, "wait", "load", "wait strategy (load, domcontentloaded, networkidle)")
	fs.StringVar(&format, "format", "", "image format (png, jpeg, webp) or paper format (A4, Letter)")
	fs.StringVar(&selector, "selector", "", "capture only this element")
	fs.BoolVar(&fullPage, "full", false, "capture the full page")
	fs.IntVar(&width, "width", 0, "viewport width")
	fs.IntVar(&height, "height", 0, "viewport height")
	fs.IntVar(&quality, "quality", 0, "jpeg/webp quality")
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintf(stderr, "usage: surfmonkey %s <url> [flags]\n", name)
		return 2
	}
	target := args[0]
	cfg, _, err := loadConfig(fs, args[1:])
	if err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	cfg.Security.URLPolicy.BlockPrivateNetworks = false
	cfg.Security.URLPolicy.AllowFileURLs = true
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: log})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Browser.StartupTimeout.Std()+cfg.Server.RequestTimeout.Std())
	defer cancel()
	if err := engine.Start(ctx); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		if hint := browser.StartHint(err); hint != "" {
			fmt.Fprintf(stderr, "hint: %s\n", hint)
		}
		return 1
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = engine.Stop(stopCtx)
		stopCancel()
	}()
	sess, err := engine.Sessions.Create(ctx, browser.SessionOptions{}, true)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	emu := browser.EmulationOptions{Device: device}
	if width > 0 && height > 0 {
		emu.Viewport = &browser.Viewport{Width: width, Height: height}
	}
	pg, err := sess.NewPage(ctx, browser.PageOptions{Emulation: &emu})
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if !strings.Contains(target, "://") {
		if _, statErr := os.Stat(target); statErr == nil {
			abs, _ := filepath.Abs(target)
			target = "file://" + abs
		} else {
			target = "https://" + target
		}
	}
	nav, err := pg.Navigate(ctx, browser.NavigateOptions{URL: target, WaitUntil: waitUntil})
	if err != nil {
		fmt.Fprintf(stderr, "navigation failed: %v\n", err)
		return 1
	}
	var cap *browser.Capture
	if pdf {
		if out == "" {
			out = "page.pdf"
		}
		cap, err = pg.PDF(ctx, browser.PDFOptions{Format: format})
	} else {
		if out == "" {
			out = "screenshot.png"
		}
		if format == "" {
			switch strings.ToLower(filepath.Ext(out)) {
			case ".jpg", ".jpeg":
				format = "jpeg"
			case ".webp":
				format = "webp"
			default:
				format = "png"
			}
		}
		cap, err = pg.Screenshot(ctx, browser.ScreenshotOptions{Format: format, Quality: quality, FullPage: fullPage, Selector: selector})
	}
	if err != nil {
		fmt.Fprintf(stderr, "capture failed: %v\n", err)
		return 1
	}
	if err := os.WriteFile(out, cap.Data, 0o644); err != nil {
		fmt.Fprintf(stderr, "write failed: %v\n", err)
		return 1
	}
	if cap.Width > 0 {
		fmt.Fprintf(stdout, "%s -> %s (%dx%d, %d bytes, HTTP %d, %s)\n", nav.URL, out, cap.Width, cap.Height, cap.Size, nav.Status, nav.Title)
	} else {
		fmt.Fprintf(stdout, "%s -> %s (%d bytes, HTTP %d, %s)\n", nav.URL, out, cap.Size, nav.Status, nav.Title)
	}
	return 0
}

// reportUser warns when the server would run with more privilege than it
// needs: as root (which also costs the Chromium sandbox) on Unix, or as an
// administrator on Windows.
func reportUser(stdout io.Writer) {
	if runtime.GOOS == "windows" {
		return
	}
	if os.Geteuid() == 0 {
		fmt.Fprintln(stdout, "[WARN] user           running as root: Chromium cannot sandbox as root; run Surfmonkey as a dedicated unprivileged user (the packages and the container image do)")
		return
	}
	u := strconv.Itoa(os.Geteuid())
	if cur, err := user.Current(); err == nil && cur.Username != "" {
		u = cur.Username
	}
	fmt.Fprintf(stdout, "[ OK ] user           %s (unprivileged)\n", u)
}

// setupTracing installs the OpenTelemetry provider when telemetry.tracing is
// on; otherwise only W3C trace context propagation is installed, so trace
// ids from upstream still show up in logs and responses.
func setupTracing(ctx context.Context, cfg *config.Config, log *slog.Logger) (*telemetry.Provider, error) {
	t := cfg.Telemetry.Tracing
	opts := telemetry.Options{
		ServiceName:    t.ServiceName,
		ServiceVersion: version.Version,
		InstanceID:     cfg.Server.NodeName,
		Attributes:     t.Attributes,
	}
	if t.Enabled {
		opts.Exporter = t.Exporter
		opts.Endpoint = t.Endpoint
		opts.Insecure = t.Insecure
		opts.Headers = t.Headers
		opts.SampleRatio = t.SampleRatio
		opts.Timeout = t.Timeout.Std()
	}
	p, err := telemetry.Setup(ctx, opts, log)
	if err != nil {
		return nil, err
	}
	if p.Enabled() {
		log.Info("tracing enabled", "exporter", p.Exporter(), "endpoint", t.Endpoint, "sampleRatio", t.SampleRatio)
	}
	return p, nil
}

// reloadAndLog reloads the configuration for a signal and logs the outcome;
// a configuration that does not load or validate changes nothing.
func reloadAndLog(srv *api.Server, log *slog.Logger, source string) {
	resp, err := srv.Reload()
	if err != nil {
		log.Error("reload refused", "source", source, "error", err)
		return
	}
	log.Info("reload finished", "source", source, "applied", len(resp.Applied), "restartRequired", len(resp.RestartRequired))
}
