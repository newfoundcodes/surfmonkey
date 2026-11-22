package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/keys"
)

// runMCP runs "surfmonkey mcp" with the given input on standard input.
func runMCP(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	old := stdinReader
	stdinReader = strings.NewReader(stdin)
	t.Cleanup(func() { stdinReader = old })
	var out, errb bytes.Buffer
	code = run(append([]string{"mcp"}, args...), &out, &errb)
	return out.String(), errb.String(), code
}

// protocolLines decodes standard output, which must hold one JSON-RPC
// message per line and nothing else.
func protocolLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var msgs []map[string]any
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil || m["jsonrpc"] != "2.0" {
			t.Fatalf("standard output holds something that is not a JSON-RPC message: %q (%v)", line, err)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

// modernCall is a tools/call request of the 2026-07-28 revision.
func modernCall(id int, tool string, args map[string]any) string {
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": map[string]any{
		"name": tool, "arguments": args,
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}}
	b, _ := json.Marshal(req)
	return string(b) + "\n"
}

func resultTexts(t *testing.T, msg map[string]any) []string {
	t.Helper()
	res, ok := msg["result"].(map[string]any)
	if !ok {
		t.Fatalf("not a result: %v", msg)
	}
	var texts []string
	for _, c := range res["content"].([]any) {
		if m := c.(map[string]any); m["type"] == "text" {
			texts = append(texts, m["text"].(string))
		}
	}
	return texts
}

// leftovers lists the private data directories of in-process servers.
func leftovers(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(os.TempDir(), "surfmonkey-mcp-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestMCPUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"an operand", []string{"extra"}, `unexpected argument "extra"`},
		{"no concurrency", []string{"--concurrency", "0"}, "--concurrency is at least 1"},
		{"a negative timeout", []string{"--timeout", "-1s"}, "cannot be negative"},
		{"a negative text limit", []string{"--max-text-bytes", "-5"}, "cannot be negative"},
		{"a negative image limit", []string{"--max-image-bytes", "-5"}, "cannot be negative"},
		{"an address with another scheme", []string{"--url", "ftp://render.example.com"}, "--url must be an http or https address"},
		{"an address without a host", []string{"--url", "https://"}, "--url must be an http or https address"},
		{"a word instead of an address", []string{"--url", "render"}, "--url must be an http or https address"},
		{"a flag that does not exist", []string{"--nope"}, "flag provided but not defined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, errOut, code := runMCP(t, "", tc.args...)
			if code != 2 {
				t.Errorf("exit = %d, want 2\n%s", code, errOut)
			}
			if !strings.Contains(errOut, tc.want) {
				t.Errorf("stderr = %q, want %q", errOut, tc.want)
			}
			if out != "" {
				t.Errorf("standard output = %q: it is the protocol's, a usage error goes to standard error", out)
			}
		})
	}
}

func TestMCPHelpComesFromTheTable(t *testing.T) {
	_, errOut, code := runMCP(t, "", "-h")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"Usage: surfmonkey mcp", "--url URL", "--max-image-bytes N", "--concurrency N", "--profile NAME", "Standard output carries the protocol"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("help does not say %q", want)
		}
	}
}

// remoteServer is a stand-in for a Surfmonkey server that records the
// requests it gets.
type remoteServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []*http.Request
	body []string
}

func newRemoteServer(t *testing.T) *remoteServer {
	t.Helper()
	rs := &remoteServer{}
	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		rs.mu.Lock()
		rs.seen = append(rs.seen, r)
		rs.body = append(rs.body, buf.String())
		rs.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"content":"remote hello","length":12,"meta":{"navigation":{"url":"https://example.test/","title":"Remote","status":200,"durationMs":1},"durationMs":1}}`)
	}))
	t.Cleanup(rs.Close)
	return rs
}

func (rs *remoteServer) last(t *testing.T) (*http.Request, string) {
	t.Helper()
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if len(rs.seen) == 0 {
		t.Fatal("the server got no request")
	}
	return rs.seen[len(rs.seen)-1], rs.body[len(rs.body)-1]
}

func TestMCPRemoteBridge(t *testing.T) {
	rs := newRemoteServer(t)
	before := leftovers(t)
	out, errOut, code := runMCP(t, modernCall(1, "page_text", map[string]any{"url": "https://example.test/"}), "--url", rs.URL, "--key", "sm_test")
	if code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	msgs := protocolLines(t, out)
	if len(msgs) != 1 || msgs[0]["id"] != float64(1) {
		t.Fatalf("output = %q", out)
	}
	texts := resultTexts(t, msgs[0])
	if len(texts) != 2 || texts[1] != "remote hello" || !strings.Contains(texts[0], `title "Remote"`) {
		t.Errorf("texts = %q", texts)
	}
	req, body := rs.last(t)
	if req.Method != "POST" || req.URL.Path != "/api/v1/text" {
		t.Errorf("request = %s %s", req.Method, req.URL.Path)
	}
	if req.Header.Get("X-API-Key") != "sm_test" || !strings.HasPrefix(req.Header.Get("User-Agent"), "Surfmonkey/") || req.Header.Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", req.Header)
	}
	if !strings.Contains(body, `"url":"https://example.test/"`) {
		t.Errorf("body = %s", body)
	}
	if after := leftovers(t); len(after) != len(before) {
		t.Errorf("a remote bridge made a data directory: %v", after)
	}
	if !strings.Contains(errOut, "mode=remote") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestMCPKeyAndAddressResolution(t *testing.T) {
	cases := []struct {
		name    string
		flagKey string
		envKey  string
		cfgKey  string
		header  string
		want    string
	}{
		{"flag over everything", "from-flag", "from-env", "from-config", "", "from-flag"},
		{"environment over the configuration", "", "from-env", "from-config", "", "from-env"},
		{"the configuration", "", "", "from-config", "", "from-config"},
		{"no key at all", "", "", "", "", ""},
		{"another header", "k", "", "", "X-Surf-Key", "k"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs := newRemoteServer(t)
			// The address comes from the environment here.
			t.Setenv("SURFMONKEY_URL", rs.URL)
			t.Setenv("SURFMONKEY_API_KEY", tc.envKey)
			// A key meant for the administration is not one for the tools.
			t.Setenv("SURFMONKEY_ADMIN_KEY", "admin-key-that-must-not-be-used")
			args := []string{}
			if tc.flagKey != "" {
				args = append(args, "--key", tc.flagKey)
			}
			if tc.cfgKey != "" {
				args = append(args, "--security.api-keys", tc.cfgKey)
			}
			if tc.header != "" {
				args = append(args, "--security.api-key-header", tc.header)
			}
			_, errOut, code := runMCP(t, modernCall(1, "page_text", map[string]any{"url": "https://example.test/"}), args...)
			if code != 0 {
				t.Fatalf("exit = %d\n%s", code, errOut)
			}
			req, _ := rs.last(t)
			header := tc.header
			if header == "" {
				header = "X-API-Key"
			}
			if got := req.Header.Get(header); got != tc.want {
				t.Errorf("%s = %q, want %q", header, got, tc.want)
			}
			if req.Header.Get("X-API-Key") != "" && header != "X-API-Key" {
				t.Errorf("the key was also sent as X-API-Key")
			}
			if strings.Contains(fmt.Sprint(req.Header), "admin-key-that-must-not-be-used") {
				t.Error("the admin key was sent")
			}
		})
	}
}

func TestMCPRemoteDoesNotFollowRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the redirect was followed, with the key %q", r.Header.Get("X-API-Key"))
	}))
	defer target.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()
	out, _, code := runMCP(t, modernCall(1, "page_text", map[string]any{"url": "https://example.test/"}), "--url", redirecting.URL, "--key", "sm_secret")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	msgs := protocolLines(t, out)
	res := msgs[0]["result"].(map[string]any)
	if res["isError"] != true {
		t.Errorf("result = %v: a redirect is not an answer", res)
	}
	// The agent is told where the server points, and what to do about it.
	said := fmt.Sprint(res["content"])
	for _, want := range []string{"redirect (HTTP 307 to " + target.URL + "/steal)", "--url"} {
		if !strings.Contains(said, want) {
			t.Errorf("the result %q does not say %q", said, want)
		}
	}
}

func TestMCPInProcessBrowserThatDoesNotStart(t *testing.T) {
	before := leftovers(t)
	in := modernCall(1, "page_text", map[string]any{"url": "https://example.test/"}) +
		modernCall(2, "screenshot", map[string]any{"url": "https://example.test/"})
	out, errOut, code := runMCP(t, in, "--browser.source", "system", "--browser.path", "/nonexistent/chrome", "--logging.level", "warn")
	if code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	msgs := protocolLines(t, out)
	if len(msgs) != 2 {
		t.Fatalf("output = %q", out)
	}
	for _, m := range msgs {
		res := m["result"].(map[string]any)
		texts := resultTexts(t, m)
		if res["isError"] != true || len(texts) != 1 || !strings.Contains(texts[0], "browser") || !strings.Contains(texts[0], "could not be reached") {
			t.Errorf("result = %v", res)
		}
	}
	if after := leftovers(t); len(after) != len(before) {
		t.Errorf("data directories left behind: %v", after)
	}
}

func TestMCPInProcessInvalidConfiguration(t *testing.T) {
	out, errOut, code := runMCP(t, "", "--server.port", "70000")
	if code != 2 || !strings.Contains(errOut, "invalid configuration") || !strings.Contains(errOut, "server.port") {
		t.Errorf("exit = %d\n%s", code, errOut)
	}
	if out != "" {
		t.Errorf("standard output = %q", out)
	}
	// A bridge does not run a server, so what only a server needs is not
	// checked: the same flags with --url start.
	rs := newRemoteServer(t)
	if _, errOut, code := runMCP(t, "", "--server.port", "70000", "--url", rs.URL); code != 0 {
		t.Errorf("a bridge refused a setting that only a server needs: exit = %d\n%s", code, errOut)
	}
}

func TestMCPInProcessPageText(t *testing.T) {
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if _, err := browser.FindExecutable(""); err != nil && !bundled.Available() {
		t.Skipf("no browser: %v", err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>In process</title></head><body><h1>Seen from the agent</h1></body></html>`)
	}))
	defer site.Close()
	before := leftovers(t)
	init := `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":"call","method":"tools/call","params":{"name":"page_text","arguments":{"url":"` + site.URL + `"}}}` + "\n"
	out, errOut, code := runMCP(t, init, "--browser.no-sandbox=true", "--security.url-policy.allow-localhost=true", "--logging.level", "warn")
	if code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	msgs := protocolLines(t, out)
	if len(msgs) != 2 {
		t.Fatalf("output = %q", out)
	}
	texts := resultTexts(t, msgs[1])
	if len(texts) != 2 || !strings.Contains(texts[1], "Seen from the agent") || !strings.Contains(texts[0], `title "In process"`) {
		t.Errorf("texts = %q", texts)
	}
	if after := leftovers(t); len(after) != len(before) {
		t.Errorf("data directories left behind: %v", after)
	}
}

// A private server whose configuration asks for keys (the production profile
// does) answers the tools when it has one: the first of apiKeys is used as it
// is, and a named key is given with --key or SURFMONKEY_API_KEY. Without a
// key the agent is told which to set.
func TestMCPInProcessWithKeys(t *testing.T) {
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if _, err := browser.FindExecutable(""); err != nil && !bundled.Available() {
		t.Skipf("no browser: %v", err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><head><title>Keyed</title></head><body><p>Behind a key</p></body></html>`)
	}))
	defer site.Close()
	base := []string{"--browser.no-sandbox=true", "--security.url-policy.allow-localhost=true", "--logging.level", "error"}
	call := modernCall(1, "page_text", map[string]any{"url": site.URL})
	resultOf := func(t *testing.T, args ...string) (bool, []string) {
		t.Helper()
		out, errOut, code := runMCP(t, call, append(append([]string{}, base...), args...)...)
		if code != 0 {
			t.Fatalf("exit = %d\n%s", code, errOut)
		}
		msgs := protocolLines(t, out)
		if len(msgs) != 1 {
			t.Fatalf("output = %q", out)
		}
		return msgs[0]["result"].(map[string]any)["isError"] == true, resultTexts(t, msgs[0])
	}

	// A flat key in the configuration is the one the tools send.
	if failed, texts := resultOf(t, "--security.api-keys", "sm_flat_key_for_the_test"); failed || len(texts) != 2 || !strings.Contains(texts[1], "Behind a key") {
		t.Errorf("flat key: failed = %v, texts = %q", failed, texts)
	}

	// Named keys are hashed in the configuration, so the secret has to come
	// from the person that runs the command.
	secret, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "surfmonkey.yaml")
	named := "security:\n  keys:\n    - name: agent\n      hash: " + keys.Hash(secret) + "\n      scopes: [capture]\n"
	if err := os.WriteFile(file, []byte(named), 0o600); err != nil {
		t.Fatal(err)
	}
	failed, texts := resultOf(t, "--config", file)
	if !failed || len(texts) != 1 || !strings.Contains(texts[0], "SURFMONKEY_API_KEY") || !strings.Contains(texts[0], "--key") {
		t.Errorf("no key: failed = %v, texts = %q", failed, texts)
	}
	if failed, texts := resultOf(t, "--config", file, "--key", "sm_not_the_key"); !failed || !strings.Contains(strings.Join(texts, " "), "API key") {
		t.Errorf("wrong key: failed = %v, texts = %q", failed, texts)
	}
	if failed, texts := resultOf(t, "--config", file, "--key", secret); failed || len(texts) != 2 || !strings.Contains(texts[1], "Behind a key") {
		t.Errorf("--key: failed = %v, texts = %q", failed, texts)
	}
	t.Setenv("SURFMONKEY_API_KEY", secret)
	if failed, texts := resultOf(t, "--config", file); failed || len(texts) != 2 || !strings.Contains(texts[1], "Behind a key") {
		t.Errorf("environment: failed = %v, texts = %q", failed, texts)
	}
}

func TestMCPInProcessKeepsLocalhostClosedByDefault(t *testing.T) {
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if _, err := browser.FindExecutable(""); err != nil && !bundled.Available() {
		t.Skipf("no browser: %v", err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the page on localhost was fetched although the URL policy refuses it")
	}))
	defer site.Close()
	out, errOut, code := runMCP(t, modernCall(1, "page_text", map[string]any{"url": site.URL}), "--browser.no-sandbox=true", "--logging.level", "error")
	if code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	msgs := protocolLines(t, out)
	texts := resultTexts(t, msgs[0])
	if msgs[0]["result"].(map[string]any)["isError"] != true || len(texts) != 1 || !strings.Contains(texts[0], "url_denied") || !strings.Contains(texts[0], "--profile development") {
		t.Errorf("texts = %q", texts)
	}
}

func TestIsolated(t *testing.T) {
	keys := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(keys, []byte(`{"keys":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = "/var/lib/surfmonkey"
	cfg.Jobs.Enabled = true
	cfg.Jobs.Queue.Backend = "redis"
	cfg.Jobs.Queue.Redis.Address = "redis://shared:6379/0"
	cfg.Sessions.Persistence.Enabled = true
	cfg.Browser.UserDataDir = "/home/me/.config/chrome-profile"
	cfg.Security.KeysFile = keys
	cfg.Security.URLPolicy.BlockPrivateNetworks = true
	cfg.Limits.MaxRedirects = 7

	got := isolated(cfg, "/tmp/private", true)
	if got.DataDir != "/tmp/private" || got.Browser.UserDataDir != "" {
		t.Errorf("data dir %q, profile dir %q", got.DataDir, got.Browser.UserDataDir)
	}
	if got.Jobs.Enabled || got.Sessions.Persistence.Enabled {
		t.Errorf("jobs (%v) or session snapshots (%v) are still on: they would tie the process to others", got.Jobs.Enabled, got.Sessions.Persistence.Enabled)
	}
	if got.Security.Tokens.Enabled {
		t.Error("short-lived tokens are still on: nothing outside the process can use them, and the server would warn about their secret")
	}
	if got.Security.KeysFile != keys {
		t.Errorf("KeysFile = %q, a key made for a server must keep working", got.Security.KeysFile)
	}
	if !got.Security.URLPolicy.BlockPrivateNetworks || got.Limits.MaxRedirects != 7 {
		t.Error("the policy and the limits of the configuration were not kept")
	}
	// The configuration the operator loaded is not touched.
	if cfg.DataDir != "/var/lib/surfmonkey" || !cfg.Jobs.Enabled || !cfg.Sessions.Persistence.Enabled || cfg.Browser.UserDataDir == "" {
		t.Errorf("the original configuration was changed: %+v", cfg.Jobs)
	}

	// A keys file that does not exist is not pointed at, so that no file is
	// created in the data directory of a server that is not there.
	cfg.Security.KeysFile = filepath.Join(t.TempDir(), "absent.json")
	if got := isolated(cfg, "/tmp/private", true); got.Security.KeysFile != "" {
		t.Errorf("KeysFile = %q", got.Security.KeysFile)
	}

	// A command that brings its own key does not read the file at all.
	cfg.Security.KeysFile = keys
	if got := isolated(cfg, "/tmp/private", false); got.Security.KeysFile != "" {
		t.Errorf("KeysFile = %q, but the server was not asked to keep the keys of the file", got.Security.KeysFile)
	}
}
