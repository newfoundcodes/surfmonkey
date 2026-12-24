package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
)

const (
	opsAdminKey = "admin-0123456789abcdef"
	opsUserKey  = "user-0123456789abcdef0"
)

// opsNow is the clock of the table output tests.
var opsNow = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

func fixClock(t *testing.T) {
	t.Helper()
	old := clock
	clock = func() time.Time { return opsNow }
	t.Cleanup(func() { clock = old })
}

// opsFixture is a server in this process that the operator commands talk to.
// Its configuration comes from a loader the test can change, the way the
// serve command rebuilds it for a reload.
type opsFixture struct {
	t      *testing.T
	ts     *httptest.Server
	srv    *api.Server
	dir    string
	base   func(*config.Config)
	mu     sync.Mutex
	change func(*config.Config)
	err    error
}

func opsBase(dir string) *config.Config {
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Security.APIKeys = []string{opsUserKey}
	cfg.Security.AdminKeys = []string{opsAdminKey}
	cfg.Security.URLPolicy.BlockPrivateNetworks = false
	cfg.Security.Scripts.Dir = filepath.Join(dir, "scripts")
	cfg.Logging.Level = "info"
	cfg.Limits.Guards.MinFreeShmBytes = 0
	cfg.Limits.Guards.MinFreeDiskBytes = 1
	cfg.Metrics.Enabled = false
	return cfg
}

// newOpsFixture starts a server; base adjusts the configuration it starts
// with and every configuration a reload reads.
func newOpsFixture(t *testing.T, base ...func(*config.Config)) *opsFixture {
	t.Helper()
	f := &opsFixture{t: t, dir: t.TempDir()}
	if len(base) > 0 {
		f.base = base[0]
	}
	cfg := f.baseConfig()
	if err := os.MkdirAll(cfg.Security.Scripts.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	eng, err := browser.New(browser.Options{Browser: cfg.Browser, Limits: cfg.Limits, Sessions: cfg.Sessions, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	level := new(slog.LevelVar)
	level.Set(cfg.Logging.SlogLevel())
	srv, err := api.New(api.Options{Config: cfg, Engine: eng, Logger: quiet, LogLevel: level, ReloadConfig: f.load})
	if err != nil {
		t.Fatal(err)
	}
	f.srv = srv
	// Before the directory is removed: Windows does not remove the job database
	// while the server holds it open.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	f.ts = httptest.NewServer(srv.Handler())
	t.Cleanup(f.ts.Close)
	return f
}

// load is the ReloadConfig of the server: the base configuration with the
// pending change, or the pending error.
func (f *opsFixture) load() (*config.Config, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	cfg := f.baseConfig()
	if f.change != nil {
		f.change(cfg)
	}
	return cfg, nil
}

func (f *opsFixture) baseConfig() *config.Config {
	cfg := opsBase(f.dir)
	if f.base != nil {
		f.base(cfg)
	}
	return cfg
}

// level reads logging.level from the effective configuration.
func (f *opsFixture) level() string {
	f.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, f.ts.URL+"/api/v1/admin/config", nil)
	req.Header.Set("X-API-Key", opsAdminKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc struct {
		Config struct {
			Logging struct {
				Level string `json:"level"`
			} `json:"logging"`
		} `json:"config"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		f.t.Fatal(err)
	}
	return doc.Config.Logging.Level
}

func (f *opsFixture) set(change func(*config.Config), err error) {
	f.mu.Lock()
	f.change, f.err = change, err
	f.mu.Unlock()
}

// run executes a command line with the admin key and returns the exit code
// and the two streams.
func (f *opsFixture) run(args ...string) (int, string, string) {
	f.t.Helper()
	return f.runAs(opsAdminKey, args...)
}

func (f *opsFixture) runAs(key string, args ...string) (int, string, string) {
	f.t.Helper()
	full := append(append([]string{}, args...), "--url", f.ts.URL)
	if key != "" {
		full = append(full, "--key", key)
	}
	var stdout, stderr bytes.Buffer
	code := run(full, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// submit queues a job that stays queued, because it does not start for an hour.
func (f *opsFixture) submit(kind string, meta map[string]string) string {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"type": kind, "request": map[string]any{"url": "https://example.com/"}, "delayMs": 3600000, "metadata": meta})
	req, _ := http.NewRequest(http.MethodPost, f.ts.URL+"/api/v1/jobs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", opsAdminKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusCreated {
		f.t.Fatalf("submit %s: %d %s", kind, resp.StatusCode, data)
	}
	var j struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &j); err != nil || j.ID == "" {
		f.t.Fatalf("submit %s: %v %s", kind, err, data)
	}
	return j.ID
}

func mustContain(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("%s lacks %q:\n%s", what, w, got)
		}
	}
}

func mustNotContain(t *testing.T, what, got string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(got, b) {
			t.Fatalf("%s contains %q:\n%s", what, b, got)
		}
	}
}

func TestParseInterspersed(t *testing.T) {
	parse := func(args ...string) (flagA bool, flagB string, operands []string, err error) {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.BoolVar(&flagA, "a", false, "")
		fs.StringVar(&flagB, "b", "", "")
		operands, err = parseInterspersed(fs, args)
		return
	}
	a, b, ops, err := parse("one", "-a", "two", "-b", "x", "three")
	if err != nil || !a || b != "x" || strings.Join(ops, ",") != "one,two,three" {
		t.Fatalf("interspersed: a=%v b=%q ops=%v err=%v", a, b, ops, err)
	}
	// Flags after the operands and an operand that looks like a flag after --.
	a, _, ops, err = parse("one", "--", "-a", "two")
	if err != nil || a || strings.Join(ops, ",") != "one,-a,two" {
		t.Fatalf("terminator: a=%v ops=%v err=%v", a, ops, err)
	}
	if _, _, ops, err = parse(); err != nil || len(ops) != 0 {
		t.Fatalf("empty: %v %v", ops, err)
	}
	if _, _, _, err = parse("one", "-nope"); err == nil {
		t.Fatal("unknown flag accepted")
	}
	if _, _, _, err = parse("-h"); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
}

func TestDurationHelpers(t *testing.T) {
	fixClock(t)
	for d, want := range map[time.Duration]string{
		0:                                  "0s",
		45 * time.Second:                   "45s",
		90 * time.Second:                   "1m",
		12 * time.Minute:                   "12m",
		3 * time.Hour:                      "3h",
		3*time.Hour + 12*time.Minute:       "3h12m",
		47 * time.Hour:                     "47h",
		48 * time.Hour:                     "2d",
		52*time.Hour + 20*time.Minute:      "2d4h",
		-5 * time.Minute:                   "5m",
		30*24*time.Hour + 5*time.Hour:      "30d5h",
		time.Minute - 400*time.Millisecond: "1m",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v) = %q, want %q", d, got, want)
		}
	}
	future, past := opsNow.Add(2*time.Hour), opsNow.Add(-3*time.Minute)
	if got := until(&future); got != "in 2h" {
		t.Errorf("until future: %q", got)
	}
	if got := until(&past); got != "expired 3m ago" {
		t.Errorf("until past: %q", got)
	}
	if until(nil) != "-" || until(&time.Time{}) != "-" || ago(time.Time{}) != "-" || agoPtr(nil) != "-" {
		t.Error("unset times render as -")
	}
	if got := ago(opsNow.Add(-26 * time.Hour)); got != "26h" {
		t.Errorf("ago: %q", got)
	}
}

func TestFormatSetting(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{"info", "info"},
		{"", `""`},
		{float64(0.25), "0.25"},
		{float64(30), "30"},
		{true, "true"},
		{[]any{"a", "b"}, `["a","b"]`},
		{nil, "(none)"},
	} {
		if got := formatSetting(c.v); got != c.want {
			t.Errorf("formatSetting(%v) = %q, want %q", c.v, got, c.want)
		}
	}
	var out bytes.Buffer
	printChanges(&out, "applied", []config.Change{
		{Path: "logging.level", Old: "info", New: "debug"},
		{Path: "security.keys"},
		{Path: "security.apiKeys", Secret: true},
		{Path: "security.urlPolicy.deniedHosts", New: []any{"x.example"}},
	})
	mustContain(t, "changes", out.String(), "applied:", "logging.level", "info", "->", "debug", "security.keys", "changed\n", "changed (value hidden)", "(none)", `["x.example"]`)
	mustNotContain(t, "changes", out.String(), "(secret)", "(changed)")
}

// stubServer answers the admin API from canned documents and records what
// it was asked.
type stubServer struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string
}

func newStub(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) *stubServer {
	t.Helper()
	s := &stubServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.calls = append(s.calls, r.Method+" "+r.URL.RequestURI())
		s.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *stubServer) called() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *stubServer) exec(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(append(append([]string{}, args...), "--url", s.URL, "--key", "k"), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestSessionsList(t *testing.T) {
	fixClock(t)
	sessions := []map[string]any{
		{"id": "ses_aaa", "name": "checkout", "owner": "acme", "node": "n1", "createdAt": opsNow.Add(-3 * time.Hour), "lastActivity": opsNow.Add(-90 * time.Second), "expiresAt": opsNow.Add(10 * time.Minute), "pageCount": 2, "instance": 1},
		{"id": "ses_bbb", "createdAt": opsNow.Add(-5 * time.Second), "lastActivity": opsNow.Add(-5 * time.Second), "expiresAt": opsNow.Add(-time.Minute), "pageCount": 0, "instance": 0, "ephemeral": true},
	}
	stub := newStub(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"sessions": sessions, "count": len(sessions)})
	})
	code, out, errOut := stub.exec("sessions", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	mustContain(t, "list", out, "ID", "ses_aaa", "checkout", "acme", "3h", "1m", "in 10m", "n1", "1 short-lived session(s)")
	mustNotContain(t, "list hides one-shot sessions", out, "ses_bbb")

	_, out, _ = stub.exec("sessions", "ls", "--all")
	mustContain(t, "list --all", out, "ses_bbb", "(one-shot)", "expired 1m ago")
	mustNotContain(t, "list --all", out, "not shown")

	_, out, _ = stub.exec("sessions", "list", "--json")
	var doc struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Count != 2 {
		t.Fatalf("--json: %v %s", err, out)
	}

	empty := newStub(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"sessions": []any{}, "count": 0})
	})
	if _, out, _ = empty.exec("sessions", "list"); !strings.Contains(out, "no open sessions") {
		t.Fatalf("empty: %s", out)
	}
}

func TestSessionsKill(t *testing.T) {
	stub := newStub(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/admin/sessions":
			writeJSON(w, 200, map[string]any{"count": 4})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/sessions/ses_gone":
			writeJSON(w, 404, map[string]any{"code": "not_found", "detail": "no such session"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/sessions/"):
			writeJSON(w, 200, map[string]any{"deleted": true, "kind": "session", "id": strings.TrimPrefix(r.URL.Path, "/api/v1/sessions/")})
		default:
			w.WriteHeader(500)
		}
	})
	code, out, errOut := stub.exec("sessions", "kill", "ses_one", "ses_two")
	if code != 0 || !strings.Contains(out, "closed ses_one") || !strings.Contains(out, "closed ses_two") {
		t.Fatalf("kill: exit %d\n%s\n%s", code, out, errOut)
	}
	// Operands and flags in any order; a missing session fails the command
	// but the others are still closed.
	code, out, errOut = stub.exec("sessions", "kill", "ses_gone", "--json", "ses_three")
	if code != 1 || !strings.Contains(errOut, "ses_gone: no such session") || !strings.Contains(out, "ses_three") {
		t.Fatalf("partial kill: exit %d\n%s\n%s", code, out, errOut)
	}
	before := len(stub.called())
	if code, _, errOut = stub.exec("sessions", "kill", "--all"); code != 2 || !strings.Contains(errOut, "--yes") {
		t.Fatalf("--all without --yes: exit %d %s", code, errOut)
	}
	if code, _, _ = stub.exec("sessions", "kill"); code != 2 {
		t.Fatalf("no operand: exit %d", code)
	}
	if len(stub.called()) != before {
		t.Fatalf("a refused command reached the server: %v", stub.called()[before:])
	}
	if code, out, _ = stub.exec("sessions", "kill", "--all", "--yes"); code != 0 || !strings.Contains(out, "closed 4 session(s)") {
		t.Fatalf("--all --yes: exit %d %s", code, out)
	}
	if code, _, errOut = stub.exec("sessions", "bogus"); code != 2 || !strings.Contains(errOut, "unknown command") {
		t.Fatalf("unknown verb: exit %d %s", code, errOut)
	}
}

func TestOperatorCommandsExplainRefusals(t *testing.T) {
	f := newOpsFixture(t)
	// Without a key, and with a key that lacks the admin scope.
	code, _, errOut := f.runAs("", "sessions", "list")
	if code != 1 || !strings.Contains(errOut, "SURFMONKEY_ADMIN_KEY") {
		t.Fatalf("no key: exit %d %s", code, errOut)
	}
	code, _, errOut = f.runAs(opsUserKey, "sessions", "list")
	if code != 1 || !strings.Contains(errOut, "admin scope") {
		t.Fatalf("user key: exit %d %s", code, errOut)
	}
	// A server that is not there.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"jobs", "stats", "--url", "http://127.0.0.1:1", "--timeout", "2s"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "127.0.0.1:1") {
		t.Fatalf("unreachable: exit %d %s", code, stderr.String())
	}
	// Real sessions come from the engine; with none open the list is empty
	// and closing an unknown id is reported.
	if code, out, errOut := f.run("sessions", "list"); code != 0 || !strings.Contains(out, "no open sessions") {
		t.Fatalf("empty list: exit %d %s %s", code, out, errOut)
	}
	if code, _, errOut := f.run("sessions", "kill", "ses_nothere"); code != 1 || !strings.Contains(errOut, "no such session") {
		t.Fatalf("unknown session: exit %d %s", code, errOut)
	}
	if code, out, _ := f.run("sessions", "kill", "--all", "--yes"); code != 0 || !strings.Contains(out, "closed 0 session(s)") {
		t.Fatalf("kill all: exit %d %s", code, out)
	}
}

func TestJobsCommands(t *testing.T) {
	f := newOpsFixture(t)
	shot := f.submit("screenshot", map[string]string{"team": "growth"})
	pdf := f.submit("pdf", nil)
	other := f.submit("screenshot", nil)

	code, out, errOut := f.run("jobs", "list")
	if code != 0 {
		t.Fatalf("list: exit %d %s", code, errOut)
	}
	mustContain(t, "list", out, "ID", "STATUS", shot, pdf, other, "queued", "3 shown of 3 matching")
	// Newest first.
	if strings.Index(out, other) > strings.Index(out, shot) {
		t.Fatalf("not newest first:\n%s", out)
	}

	_, out, _ = f.run("jobs", "list", "--type", "pdf")
	mustContain(t, "type filter", out, pdf, "1 shown of 1 matching")
	mustNotContain(t, "type filter", out, shot, other)
	_, out, _ = f.run("jobs", "list", "--status", "running")
	mustContain(t, "status filter", out, "no jobs match")
	_, out, _ = f.run("jobs", "list", "-q", "growth")
	mustContain(t, "text filter", out, shot)
	mustNotContain(t, "text filter", out, pdf)
	_, out, _ = f.run("jobs", "list", "--limit", "2")
	mustContain(t, "limit", out, "2 shown of 3 matching")
	if code, _, errOut = f.run("jobs", "list", "--limit", "-1"); code != 2 {
		t.Fatalf("negative limit: exit %d %s", code, errOut)
	}
	_, out, _ = f.run("jobs", "list", "--json", "--type", "pdf")
	var doc api.JobListResponse
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Jobs) != 1 || doc.Jobs[0].ID != pdf {
		t.Fatalf("--json: %v %s", err, out)
	}

	// get
	code, out, errOut = f.run("jobs", "get", shot)
	if code != 0 {
		t.Fatalf("get: exit %d %s", code, errOut)
	}
	mustContain(t, "get", out, "ID:", shot, "Type:", "screenshot", "Status:", "queued", "Not before:", "in ", "Metadata team:", "growth")
	if code, _, errOut = f.run("jobs", "get", "job_missing"); code != 1 || !strings.Contains(errOut, "job_missing") {
		t.Fatalf("get missing: exit %d %s", code, errOut)
	}

	// stats
	if code, out, _ = f.run("jobs", "stats"); code != 0 {
		t.Fatalf("stats: exit %d", code)
	}
	mustContain(t, "stats", out, "Queued:", "Workers:", "Submitted:")

	// cancel: queued jobs are canceled; a finished job is not deleted by cancel.
	code, out, errOut = f.run("jobs", "cancel", shot, pdf)
	if code != 0 || !strings.Contains(out, shot+": canceled") || !strings.Contains(out, pdf+": canceled") {
		t.Fatalf("cancel: exit %d\n%s\n%s", code, out, errOut)
	}
	code, _, errOut = f.run("jobs", "cancel", shot)
	if code != 1 || !strings.Contains(errOut, "already canceled") || !strings.Contains(errOut, "jobs delete "+shot) {
		t.Fatalf("cancel finished: exit %d %s", code, errOut)
	}
	if code, _, _ = f.run("jobs", "get", shot); code != 0 {
		t.Fatal("cancel removed a finished job")
	}
	if code, _, errOut = f.run("jobs", "cancel", "job_missing"); code != 1 {
		t.Fatalf("cancel missing: exit %d %s", code, errOut)
	}
	if code, _, _ = f.run("jobs", "cancel"); code != 2 {
		t.Fatalf("cancel without id: exit %d", code)
	}
	_, out, _ = f.run("jobs", "list", "--status", "canceled")
	mustContain(t, "canceled list", out, shot, pdf, "2 shown of 2 matching")

	// delete removes finished jobs; queued ones are canceled first by the server.
	if code, out, errOut = f.run("jobs", "delete", shot); code != 0 || !strings.Contains(out, "deleted "+shot) {
		t.Fatalf("delete: exit %d %s %s", code, out, errOut)
	}
	if code, _, _ = f.run("jobs", "get", shot); code != 1 {
		t.Fatal("deleted job still there")
	}
	if code, out, _ = f.run("jobs", "bogus"); code != 2 {
		t.Fatalf("unknown verb: exit %d %s", code, out)
	}
}

// TestJobsListPaginates follows the cursor until the limit is reached or the
// pages run out, and merges the pages for --json.
func TestJobsListPaginates(t *testing.T) {
	fixClock(t)
	job := func(id string) map[string]any {
		return map[string]any{"id": id, "type": "screenshot", "status": "succeeded", "createdAt": opsNow.Add(-time.Hour), "durationMs": 1500, "owner": "acme"}
	}
	stub := newStub(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		stats := map[string]any{"queued": 0, "running": 0, "workers": 4}
		switch q.Get("cursor") {
		case "":
			writeJSON(w, 200, map[string]any{"jobs": []any{job("job_1"), job("job_2")}, "count": 2, "total": 5, "stats": stats, "hasMore": true, "nextCursor": "c1"})
		case "c1":
			writeJSON(w, 200, map[string]any{"jobs": []any{job("job_3"), job("job_4")}, "count": 2, "total": 5, "stats": stats, "hasMore": true, "nextCursor": "c2"})
		default:
			writeJSON(w, 200, map[string]any{"jobs": []any{job("job_5")}, "count": 1, "total": 5, "stats": stats, "hasMore": false})
		}
	})
	code, out, errOut := stub.exec("jobs", "list", "--limit", "0")
	if code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	mustContain(t, "all pages", out, "job_1", "job_5", "5 shown of 5 matching", "1.5s", "acme")

	// A limit stops the walk and asks the server for no more than it needs.
	stub.mu.Lock()
	stub.calls = nil
	stub.mu.Unlock()
	if _, out, _ = stub.exec("jobs", "list", "--limit", "3"); !strings.Contains(out, "3 shown of 5 matching") || strings.Contains(out, "job_4") {
		t.Fatalf("limited: %s", out)
	}
	calls := stub.called()
	if len(calls) != 2 || !strings.Contains(calls[0], "limit=3") || !strings.Contains(calls[1], "limit=1") || !strings.Contains(calls[1], "cursor=c1") {
		t.Fatalf("calls: %v", calls)
	}

	_, out, _ = stub.exec("jobs", "list", "--limit", "0", "--json")
	var merged api.JobListResponse
	if err := json.Unmarshal([]byte(out), &merged); err != nil || len(merged.Jobs) != 5 || merged.Count != 5 || merged.HasMore || merged.Total != 5 {
		t.Fatalf("merged json: %v\n%s", err, out)
	}
}

// secretFrom finds the indented line that carries a freshly issued secret.
func secretFrom(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  ") && !strings.Contains(strings.TrimSpace(line), " ") {
			return strings.TrimSpace(line)
		}
	}
	t.Fatalf("no secret in:\n%s", out)
	return ""
}

func TestKeysRemoteCommands(t *testing.T) {
	f := newOpsFixture(t, func(c *config.Config) {
		c.Security.Tenants = []config.TenantConfig{{Name: "acme", Keys: []string{"acme-key-0123456789abcdef"}}}
	})

	// create prints the secret once; --quiet prints nothing else.
	code, out, errOut := f.run("keys", "create", "ci-renderer", "--scopes", "capture", "--expires-in", "720h", "--hosts", "*.example.com,example.org", "--meta", "team=growth", "--meta", "env=prod")
	if code != 0 {
		t.Fatalf("create: exit %d\n%s\n%s", code, out, errOut)
	}
	mustContain(t, "create", out, "Created key ci-renderer", "scopes capture", "only time the secret is shown")
	if !regexp.MustCompile(`expires in (30d|29d23h)\)`).MatchString(out) {
		t.Fatalf("create does not show the expiry:\n%s", out)
	}
	secret := secretFrom(t, out)
	// The new key works against the API.
	if code, _, errOut = f.runAs(secret, "jobs", "stats"); code != 0 {
		t.Fatalf("new key rejected: exit %d %s", code, errOut)
	}
	if code, _, errOut = f.run("keys", "create", "ci-renderer"); code != 1 || !strings.Contains(errOut, "exists") {
		t.Fatalf("duplicate: exit %d %s", code, errOut)
	}
	if code, _, errOut = f.run("keys", "create", "bad name"); code != 2 {
		t.Fatalf("invalid name: exit %d %s", code, errOut)
	}
	if code, _, errOut = f.run("keys", "create", "x", "--scopes", "nope"); code != 2 {
		t.Fatalf("invalid scope: exit %d %s", code, errOut)
	}
	if code, _, errOut = f.run("keys", "create", "x", "--expires-in", "soon"); code != 2 {
		t.Fatalf("invalid expiry: exit %d %s", code, errOut)
	}
	if code, _, errOut = f.run("keys", "create", "x", "--expires-in", "1h", "--expires-at", "2027-01-01T00:00:00Z"); code != 2 || !strings.Contains(errOut, "either") {
		t.Fatalf("both expiries: exit %d %s", code, errOut)
	}
	if code, _, errOut = f.run("keys", "create", "x", "--tenant", "ghost"); code != 1 || !strings.Contains(errOut, "tenant") {
		t.Fatalf("unknown tenant: exit %d %s", code, errOut)
	}
	if code, _, _ = f.run("keys", "create"); code != 2 {
		t.Fatalf("no name: exit %d", code)
	}
	if code, out, errOut = f.run("keys", "create", "tenant-key", "--tenant", "acme", "--quiet"); code != 0 || strings.Count(strings.TrimSpace(out), "\n") != 0 || strings.Contains(out, "Created") {
		t.Fatalf("quiet create: exit %d %q %s", code, out, errOut)
	}

	// list and get
	code, out, errOut = f.run("keys", "list")
	if code != 0 {
		t.Fatalf("list: exit %d %s", code, errOut)
	}
	mustContain(t, "list", out, "NAME", "ci-renderer", "tenant-key", "file", "capture", "never", "acme", "active", "stored in")
	mustNotContain(t, "list never shows secrets", out, secret)
	code, out, errOut = f.run("keys", "get", "ci-renderer")
	if code != 0 {
		t.Fatalf("get: exit %d %s", code, errOut)
	}
	mustContain(t, "get", out, "Name:", "ci-renderer", "State:", "active", "Allowed hosts:", "*.example.com, example.org", "Metadata team:", "growth", "Last used:")
	mustNotContain(t, "get never shows secrets", out, secret)
	if code, _, errOut = f.run("keys", "get", "ghost"); code != 1 || !strings.Contains(errOut, "ghost") {
		t.Fatalf("get missing: exit %d %s", code, errOut)
	}
	_, out, _ = f.run("keys", "list", "--json")
	var listed api.KeyListResponse
	if err := json.Unmarshal([]byte(out), &listed); err != nil || listed.Count != 2 {
		t.Fatalf("list --json: %v %s", err, out)
	}

	// update
	if code, _, errOut = f.run("keys", "update", "ci-renderer"); code != 2 || !strings.Contains(errOut, "nothing to change") {
		t.Fatalf("empty update: exit %d %s", code, errOut)
	}
	code, out, errOut = f.run("keys", "update", "ci-renderer", "--scopes", "capture,sessions", "--no-expiry", "--hosts", "")
	if code != 0 {
		t.Fatalf("update: exit %d %s", code, errOut)
	}
	mustContain(t, "update", out, "ci-renderer updated", "capture,sessions", "expires -")
	_, out, _ = f.run("keys", "get", "ci-renderer")
	mustNotContain(t, "update cleared the hosts", out, "Allowed hosts:")
	if code, _, errOut = f.run("keys", "update", "ci-renderer", "--no-expiry", "--expires-in", "1h"); code != 2 {
		t.Fatalf("conflicting expiry flags: exit %d %s", code, errOut)
	}

	// disable and enable
	if code, out, errOut = f.run("keys", "disable", "ci-renderer"); code != 0 || !strings.Contains(out, "disabled") {
		t.Fatalf("disable: exit %d %s %s", code, out, errOut)
	}
	if code, _, _ = f.runAs(secret, "jobs", "stats"); code != 1 {
		t.Fatal("a disabled key is still accepted")
	}
	if _, out, _ = f.run("keys", "list"); !strings.Contains(out, "disabled") {
		t.Fatalf("list shows the state: %s", out)
	}
	if code, out, errOut = f.run("keys", "enable", "ci-renderer"); code != 0 || !strings.Contains(out, "enabled") {
		t.Fatalf("enable: exit %d %s %s", code, out, errOut)
	}
	if code, _, errOut = f.runAs(secret, "jobs", "stats"); code != 0 {
		t.Fatalf("an enabled key is refused: %s", errOut)
	}

	// rotate: a new secret, the old one stays valid for the grace period.
	code, out, errOut = f.run("keys", "rotate", "ci-renderer", "--grace", "30m")
	if code != 0 {
		t.Fatalf("rotate: exit %d %s", code, errOut)
	}
	mustContain(t, "rotate", out, "old secret of ci-renderer is accepted in 30m", "Rotated key ci-renderer", "only time the secret is shown")
	rotated := secretFrom(t, out)
	if rotated == secret {
		t.Fatal("rotate returned the old secret")
	}
	if code, _, errOut = f.runAs(rotated, "jobs", "stats"); code != 0 {
		t.Fatalf("new secret refused: %s", errOut)
	}
	if code, _, errOut = f.runAs(secret, "jobs", "stats"); code != 0 {
		t.Fatalf("old secret refused during the grace period: %s", errOut)
	}
	if _, out, _ = f.run("keys", "get", "ci-renderer"); !strings.Contains(out, "Old secret:") {
		t.Fatalf("get lacks the rotation: %s", out)
	}
	if code, _, errOut = f.run("keys", "rotate", "ci-renderer", "--grace", "later"); code != 2 {
		t.Fatalf("invalid grace: exit %d %s", code, errOut)
	}

	// revoke
	if code, out, errOut = f.run("keys", "revoke", "ci-renderer", "tenant-key"); code != 0 || !strings.Contains(out, "revoked ci-renderer") || !strings.Contains(out, "revoked tenant-key") {
		t.Fatalf("revoke: exit %d %s %s", code, out, errOut)
	}
	if code, _, _ = f.runAs(rotated, "jobs", "stats"); code != 1 {
		t.Fatal("a revoked key is still accepted")
	}
	if code, _, errOut = f.run("keys", "revoke", "ci-renderer"); code != 1 || !strings.Contains(errOut, "ci-renderer") {
		t.Fatalf("revoke twice: exit %d %s", code, errOut)
	}
}

// TestKeysRemoteLeavesConfiguredKeysAlone shows the advice for a key that
// the configuration file defines.
func TestKeysRemoteLeavesConfiguredKeysAlone(t *testing.T) {
	f := newOpsFixture(t)
	f.set(func(c *config.Config) {
		c.Security.Keys = []config.KeyConfig{{Name: "from-config", Key: "config-key-0123456789abcdef", Scopes: []string{"capture"}}}
	}, nil)
	if code, out, errOut := f.run("reload"); code != 0 {
		t.Fatalf("reload: exit %d %s %s", code, out, errOut)
	}
	if _, out, _ := f.run("keys", "list"); !strings.Contains(out, "from-config") || !strings.Contains(out, "config") {
		t.Fatalf("list: %s", out)
	}
	code, _, errOut := f.run("keys", "revoke", "from-config")
	if code != 1 || !strings.Contains(errOut, "security.keys") {
		t.Fatalf("revoke configured key: exit %d %s", code, errOut)
	}
}

func TestReloadCommand(t *testing.T) {
	f := newOpsFixture(t)
	f.set(func(c *config.Config) {
		c.Logging.Level = "debug"
		c.Limits.MaxBatchSize = 10
		c.Security.URLPolicy.DeniedHosts = []string{"blocked.example"}
		c.Server.Port = 9999
	}, nil)

	// A dry run reports and changes nothing.
	code, out, errOut := f.run("reload", "--dry-run")
	if code != 0 {
		t.Fatalf("dry run: exit %d %s", code, errOut)
	}
	mustContain(t, "dry run", out, "dry run (nothing applied)", "applied:", "logging.level", "info", "->", "debug", "limits.maxBatchSize", "25", "10", "security.urlPolicy.deniedHosts", `[]`, `["blocked.example"]`, "needs a restart:", "server.port", "9999")
	if got := f.level(); got != "info" {
		t.Fatalf("a dry run changed the configuration: %s", got)
	}

	code, out, errOut = f.run("reload")
	if code != 0 {
		t.Fatalf("reload: exit %d %s", code, errOut)
	}
	mustContain(t, "reload", out, "reloaded", "applied:", "logging.level", "needs a restart:", "server.port")
	mustNotContain(t, "reload", out, "dry run")
	if got := f.level(); got != "debug" {
		t.Fatalf("the reload did not apply the log level: %s", got)
	}

	// Nothing differs the second time.
	f.set(func(c *config.Config) {
		c.Logging.Level = "debug"
		c.Limits.MaxBatchSize = 10
		c.Security.URLPolicy.DeniedHosts = []string{"blocked.example"}
	}, nil)
	if _, out, _ = f.run("reload"); !strings.Contains(out, "no setting changed") {
		t.Fatalf("second reload: %s", out)
	}

	// --json is the server's document.
	f.set(func(c *config.Config) { c.Logging.Level = "warn" }, nil)
	_, out, _ = f.run("reload", "--json", "--dry-run")
	var doc api.ReloadResponse
	if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.DryRun || len(doc.Applied) == 0 {
		t.Fatalf("--json: %v\n%s", err, out)
	}

	// A configuration that does not load changes nothing and fails the command.
	f.set(nil, errors.New("config.yaml: line 3: boom"))
	code, _, errOut = f.run("reload")
	if code != 1 || !strings.Contains(errOut, "boom") {
		t.Fatalf("invalid configuration: exit %d %s", code, errOut)
	}
	if got := f.level(); got != "debug" {
		t.Fatalf("a failed reload changed the log level to %s", got)
	}
	if code, _, errOut = f.runAs(opsUserKey, "reload"); code != 1 || !strings.Contains(errOut, "admin scope") {
		t.Fatalf("reload without admin: exit %d %s", code, errOut)
	}
}

func TestOperatorCommandsHelp(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"sessions", "help"}, "surfmonkey sessions"},
		{[]string{"jobs", "--help"}, "surfmonkey jobs"},
		{[]string{"keys", "help"}, "surfmonkey keys"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(c.args, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), c.want) || !strings.Contains(stdout.String(), "--insecure") {
			t.Errorf("%v: exit %d\n%s%s", c.args, code, stdout.String(), stderr.String())
		}
	}
	// -h on a subcommand prints the usage and succeeds; no verb is a usage error.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"jobs", "list", "-h"}, &stdout, &stderr); code != 0 || !strings.Contains(stderr.String(), "surfmonkey jobs") {
		t.Errorf("jobs list -h: exit %d %s", code, stderr.String())
	}
	stderr.Reset()
	if code := run([]string{"sessions"}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "Usage: surfmonkey sessions") {
		t.Errorf("sessions without verb: exit %d %s", code, stderr.String())
	}
}
