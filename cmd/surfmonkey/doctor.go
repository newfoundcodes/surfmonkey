package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/hostcheck"
	"github.com/newfoundcodes/surfmonkey/internal/jobs"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
	"github.com/newfoundcodes/surfmonkey/internal/nativelog"
	"github.com/newfoundcodes/surfmonkey/internal/redisx"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// doctorHost returns the machine the host checks look at; the tests replace it.
var doctorHost = hostcheck.System

// doctorReport collects the checks and prints them as they come in, so a
// browser that takes a while to start does not hold back the rest.
type doctorReport struct {
	w      io.Writer
	asJSON bool
	checks []hostcheck.Result
}

var statusLabels = map[hostcheck.Status]string{hostcheck.OK: " OK ", hostcheck.Info: "INFO", hostcheck.Warn: "WARN", hostcheck.Fail: "FAIL"}

func (d *doctorReport) add(r hostcheck.Result) {
	d.checks = append(d.checks, r)
	if d.asJSON {
		return
	}
	fmt.Fprintf(d.w, "[%s] %-14s %s\n", statusLabels[r.Status], r.Name, r.Detail)
	for i, line := range strings.Split(r.Fix, "\n") {
		if r.Fix == "" {
			break
		}
		lead := "       fix: "
		if i > 0 {
			lead = "            "
		}
		fmt.Fprintf(d.w, "%s%s\n", lead, line)
	}
}

func (d *doctorReport) ok(name, detail string) {
	d.add(hostcheck.Result{Name: name, Status: hostcheck.OK, Detail: detail})
}

func (d *doctorReport) info(name, detail string) {
	d.add(hostcheck.Result{Name: name, Status: hostcheck.Info, Detail: detail})
}

func (d *doctorReport) warn(name, detail, fix string) {
	d.add(hostcheck.Result{Name: name, Status: hostcheck.Warn, Detail: detail, Fix: fix})
}

func (d *doctorReport) fail(name string, err error, fix string) {
	d.add(hostcheck.Result{Name: name, Status: hostcheck.Fail, Detail: err.Error(), Fix: fix})
}

func (d *doctorReport) count(s hostcheck.Status) int {
	n := 0
	for _, c := range d.checks {
		if c.Status == s {
			n++
		}
	}
	return n
}

// doctorDocument is what --json prints.
type doctorDocument struct {
	Version string             `json:"version" doc:"Surfmonkey build."`
	Status  hostcheck.Status   `json:"status" doc:"The worst status of any check: ok, warn or fail."`
	Checks  []hostcheck.Result `json:"checks" doc:"Every check, in the order they ran."`
}

func cmdDoctor(args []string, stdout, stderr io.Writer) int {
	fs, bind := newFlagSet("doctor", stderr)
	var asJSON, strict, skipBrowser bool
	bind.Bool(&asJSON, "json")
	bind.Bool(&strict, "strict")
	bind.Bool(&skipBrowser, "skip-browser")
	cfg, path, err := loadConfig(fs, args)
	if err != nil {
		return configFailure(err, stderr)
	}
	d := &doctorReport{w: stdout, asJSON: asJSON}
	if !asJSON {
		fmt.Fprintln(stdout, version.String())
	}
	if path != "" {
		d.ok("config", path)
	} else {
		d.ok("config", "defaults (no file found)")
	}
	if err := cfg.Validate(); err != nil {
		d.fail("validate", err, "fix the setting named above, then check again with `surfmonkey config validate`")
	} else {
		d.ok("validate", "configuration is valid")
	}

	checkProfile(d, cfg)
	checkLogSink(d, cfg)

	// The browser is resolved before the host checks, which name its path
	// in the AppArmor profile they suggest; its own lines come later.
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	var exe, source string
	var resolveErr error
	if !skipBrowser {
		rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		exe, source, _, resolveErr = browser.ResolveExecutable(rctx, cfg.Browser, quiet)
		rcancel()
	}
	bundleDir := bundled.Dir(cfg.Browser.BundleDir)
	hostExe := exe
	if hostExe == "" {
		hostExe = cfg.Browser.Path
	}
	hctx, hcancel := context.WithTimeout(context.Background(), time.Minute)
	hostEnv := doctorHost()
	host := hostcheck.Run(hctx, hostEnv, hostcheck.Options{
		NoSandbox:       cfg.Browser.NoSandbox,
		SandboxFallback: cfg.Browser.SandboxFallback,
		BrowserArgs:     cfg.Browser.Args,
		BrowserExe:      hostExe,
		BundleDir:       bundleDir,
		MinFreeShmBytes: cfg.Limits.Guards.MinFreeShmBytes,
		MaxSessions:     cfg.Sessions.Max,
	})
	hcancel()
	// Where it runs comes first, then who runs it, then what the host offers.
	if len(host) > 0 && host[0].Name == "platform" {
		d.add(host[0])
		host = host[1:]
	}
	if r, ok := userCheck(); ok {
		d.add(r)
	}
	for _, r := range host {
		d.add(r)
	}

	checkJobStore(d, cfg)
	checkEmbedded(d, bundleDir, hostEnv.GOOS, hostEnv.GOARCH)
	switch {
	case skipBrowser:
		d.info("browser", "not started: --skip-browser limits the check to the host and the configuration")
	case resolveErr != nil:
		d.fail("browser", resolveErr, browser.StartHint(resolveErr))
	default:
		d.ok("browser", fmt.Sprintf("%s (%s)", exe, source))
		checkLaunch(d, cfg)
	}
	if cfg.Security.APIKeys == nil {
		d.warn("auth", "no API keys configured; the API is open to anyone who can reach it", "create one with `surfmonkey keys generate`, or name keys in security.keys and run `surfmonkey config show` to see what the server uses")
	}
	if cfg.Server.Host != "127.0.0.1" && cfg.Server.Host != "localhost" && !cfg.AuthRequired() {
		d.warn("exposure", "the server binds to a non-loopback address without authentication", "set server.host to 127.0.0.1 (and put a proxy in front), or configure API keys with `surfmonkey keys generate`")
	}
	return d.finish(stdout, strict)
}

// finish prints the verdict and returns the exit status.
func (d *doctorReport) finish(stdout io.Writer, strict bool) int {
	fails, warns := d.count(hostcheck.Fail), d.count(hostcheck.Warn)
	status := hostcheck.OK
	switch {
	case fails > 0:
		status = hostcheck.Fail
	case warns > 0:
		status = hostcheck.Warn
	}
	code := 0
	if fails > 0 || (strict && warns > 0) {
		code = 1
	}
	if d.asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(doctorDocument{Version: version.String(), Status: status, Checks: d.checks})
		return code
	}
	switch {
	case fails > 0:
		fmt.Fprintf(stdout, "%d check(s) failed", fails)
		if warns > 0 {
			fmt.Fprintf(stdout, ", %d warning(s)", warns)
		}
		fmt.Fprintln(stdout)
	case warns > 0 && strict:
		fmt.Fprintf(stdout, "%d warning(s); failing because of --strict\n", warns)
	case warns > 0:
		fmt.Fprintf(stdout, "all checks passed, %d warning(s) worth a look\n", warns)
	default:
		fmt.Fprintln(stdout, "all checks passed")
	}
	return code
}

// userCheck warns when the server would run with more privilege than it
// needs: as root, which also costs the Chromium sandbox.
func userCheck() (hostcheck.Result, bool) {
	if runtime.GOOS == "windows" {
		return hostcheck.Result{}, false
	}
	if os.Geteuid() == 0 {
		return hostcheck.Result{Name: "user", Status: hostcheck.Warn,
			Detail: "running as root: Chromium cannot sandbox as root",
			Fix:    "run Surfmonkey as an unprivileged user: the packages and the container image already do; for a bare binary `sudo useradd --system --create-home surfmonkey` and start it with `sudo -u surfmonkey surfmonkey serve`"}, true
	}
	name := strconv.Itoa(os.Geteuid())
	if cur, err := user.Current(); err == nil && cur.Username != "" {
		name = cur.Username
	}
	return hostcheck.Result{Name: "user", Status: hostcheck.OK, Detail: name + " (unprivileged)"}, true
}

// checkJobStore opens the queue or the job database the configuration names.
// checkProfile reports the profile in use and, for production, whether the
// server would start: it refuses to without a key or required client
// certificates.
func checkProfile(d *doctorReport, cfg *config.Config) {
	p, ok := config.LookupProfile(cfg.Profile)
	if !ok {
		return // none, or one validate has already named as unknown
	}
	store, err := keys.New(cfg.KeysFilePath(), nil)
	if err != nil {
		d.fail("profile", fmt.Errorf("%s: cannot read the keys file %s: %w", p.Name, cfg.KeysFilePath(), err), "repair or remove the file, or point security.keysFile at another one")
		return
	}
	if err := api.CheckProfile(cfg, store); err != nil {
		d.fail("profile", fmt.Errorf("%s: no API key and no required client certificate, so serve would refuse to start", p.Name), "create a key with `surfmonkey keys create NAME` (it is stored in "+cfg.KeysFilePath()+"), name keys in security.keys, or run with another profile")
		return
	}
	d.ok("profile", p.Name+": "+p.Summary)
}

// checkLogSink reports where logging.format native sends the records and
// warns when that facility cannot be reached, since the server then logs
// text to standard error instead.
func checkLogSink(d *doctorReport, cfg *config.Config) {
	if !strings.EqualFold(cfg.Logging.Format, "native") {
		return
	}
	sink, err := openNativeLog(nativelog.Options{Identifier: "surfmonkey-doctor"})
	if err != nil {
		fix := "set logging.format to text or json where this facility is missing (a container usually has no journald)"
		if t := nativelog.Target(); t != "" {
			fix = "run Surfmonkey where the " + t + " is available, or set logging.format to text or json (a container usually has no journald)"
		}
		d.warn("logging", "logging.format is native but "+err.Error()+"; the server logs text to standard error instead", fix)
		return
	}
	_ = sink.Close()
	d.ok("logging", "native: "+sink.Name())
}

func checkJobStore(d *doctorReport, cfg *config.Config) {
	switch {
	case cfg.Jobs.Enabled && strings.EqualFold(cfg.Jobs.Queue.Backend, "redis"):
		conn := cfg.JobQueueRedis()
		rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer rcancel()
		client, err := redisx.Connect(rctx, redisx.Options{Address: conn.Address, Username: conn.Username, Password: conn.Password, DB: conn.DB, TLS: conn.TLS, Timeout: conn.Timeout.Std()})
		if err != nil {
			d.fail("job queue", err, "check jobs.queue.redis (address, password, TLS) and that "+redisx.Redact(conn.Address)+" is reachable from this host")
			return
		}
		n, _ := jobs.NewRedisStore(client, cfg.Jobs.Queue.KeyPrefix, cfg.Jobs.Retention.Std()).Count(rctx)
		_ = client.Close()
		d.ok("job queue", fmt.Sprintf("redis %s, group %s (%d stored jobs)", redisx.Redact(conn.Address), cfg.Jobs.Queue.Group, n))
	case cfg.Jobs.Enabled && strings.EqualFold(cfg.Jobs.Persistence.Backend, "sqlite"):
		dbPath := cfg.JobDatabasePath()
		st, err := jobs.NewSQLiteStore(dbPath)
		if err != nil {
			d.fail("job store", err, "make "+dbPath+" and its directory writable by the user that runs Surfmonkey, or move it with jobs.persistence.path / dataDir")
			return
		}
		n, _ := st.Count(context.Background())
		_ = st.Close()
		d.ok("job store", fmt.Sprintf("sqlite %s (%d stored jobs)", dbPath, n))
	}
}

// checkEmbedded verifies the browser that is built into this binary. goos and
// goarch name the platform the binary runs on.
func checkEmbedded(d *doctorReport, bundleDir, goos, goarch string) {
	m, err := bundled.Verify()
	switch {
	case err == nil:
		d.ok("embedded", fmt.Sprintf("%s %s (%s), unpacks into %s", m.Name, m.Version, m.Platform, bundleDir))
	case errors.Is(err, bundled.ErrNotBundled) && !bundled.Supported(goos, goarch):
		// Nothing to fix: no release build can embed a browser here.
		d.info("embedded", fmt.Sprintf("Chrome for Testing has no build for %s/%s; this platform uses the browser the system provides", goos, goarch))
	case errors.Is(err, bundled.ErrNotBundled):
		d.warn("embedded", "this build has no embedded browser; a system installation is required", "use a release build, which carries the browser, or install Chromium or Google Chrome and set browser.path (or SURFMONKEY_BROWSER_PATH)")
	default:
		d.fail("embedded", err, "download the release again: the embedded browser does not match its checksum (`surfmonkey browser verify` shows which part)")
	}
}

// checkLaunch starts the browser and renders a test page.
func checkLaunch(d *doctorReport, cfg *config.Config) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: quiet})
	if err != nil {
		d.fail("launch", err, "")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Browser.StartupTimeout.Std())
	err = engine.Start(ctx)
	cancel()
	if err != nil {
		d.fail("launch", err, browser.StartHint(err))
		return
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = engine.Stop(stopCtx)
		stopCancel()
	}()
	v := engine.Version()
	d.ok("launch", fmt.Sprintf("%s (protocol %s, V8 %s)", v.Product, v.ProtocolVersion, v.JsVersion))
	switch rt := engine.Runtime(); {
	case rt.SandboxFallback:
		d.warn("sandbox", "the Chromium sandbox is unavailable here; the browser runs without it (browser.sandboxFallback)", "the user, userns and apparmor lines above name the likely cause; once it is fixed set browser.sandboxFallback: false, so that a regression fails loudly instead of rendering without isolation")
	case !rt.Sandbox:
		d.warn("sandbox", "browser.noSandbox is enabled", "set browser.noSandbox: false when the host allows user namespaces (see the userns line above), so that pages you do not control cannot reach the host")
	case cfg.Browser.SandboxFallback && runtime.GOOS == "linux":
		d.ok("sandbox", "on (browser.sandboxFallback is true: a host that cannot sandbox would run without it; the packages set it to false)")
	default:
		d.ok("sandbox", "on")
	}
	if cfg.Browser.Hardened {
		d.ok("hardened", "browser.hardened is on: no self-initiated network traffic, no local integrations, no prompts")
	} else {
		d.info("hardened", "browser.hardened is off; turn it on when rendering pages you do not control (surfmonkey browser flags lists the switches)")
	}
	sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer scancel()
	sess, err := engine.Sessions.Create(sctx, browser.SessionOptions{}, true)
	if err != nil {
		d.fail("render", err, "")
		return
	}
	defer func() { _ = engine.Sessions.Close(sess.ID, "doctor") }()
	pg, err := sess.NewPage(sctx, browser.PageOptions{})
	if err != nil {
		d.fail("render", err, "")
		return
	}
	if _, err := pg.Navigate(sctx, browser.NavigateOptions{HTML: "<html><body><h1>Surfmonkey</h1></body></html>"}); err != nil {
		d.fail("render", err, "")
		return
	}
	d.ok("render", "rendered a test document")
	shot, err := pg.Screenshot(sctx, browser.ScreenshotOptions{})
	if err != nil {
		d.fail("screenshot", err, "")
		return
	}
	d.ok("screenshot", fmt.Sprintf("%dx%d png, %d bytes", shot.Width, shot.Height, shot.Size))
}
