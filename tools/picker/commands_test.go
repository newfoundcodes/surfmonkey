package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

// The curl command is run by a shell, against a server that keeps what it is
// sent: quoting that would be wrong shows as a different request, or as a
// command that ran something that it should not.
func TestTheCurlCommandSendsTheRequest(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("no curl")
	}
	h := browserHarness(t)
	page := h.page("shop", shopPage)

	var mu sync.Mutex
	var got []struct {
		Header http.Header
		Body   []byte
		Path   string
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, struct {
			Header http.Header
			Body   []byte
			Path   string
		}{r.Header.Clone(), body, r.URL.Path})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":0,"count":0,"items":[]}`))
	}))
	defer server.Close()

	requests := []map[string]any{
		{
			"url": "http://example.test/list?page=2&sort=asc", "root": "ul.products > li.product",
			"fields": []any{map[string]any{"name": "title", "selector": "h3.title"}}, "waitForSelector": "ul.products > li.product", "limit": 5,
		},
		// Everything that a shell would read as something other than text.
		{
			"url":  "http://example.test/it's a \"page\" $(touch pwned) `touch pwned` ; touch pwned #\\ é %s *?",
			"root": `li[data-x='it\'s'], li[title="a b"]`,
			"fields": []any{
				map[string]any{"name": "a", "selector": `a[href^="/p/"]`, "attribute": "href"},
				map[string]any{"name": "b", "selector": "a[title='$(touch pwned)']"},
				map[string]any{"name": "c", "selector": "li:not(.a):nth-child(2) > b"},
			},
		},
	}
	for _, key := range []bool{false, true} {
		for _, req := range requests {
			js, _ := json.Marshal(req)
			var command string
			h.script(t, page, `return core.toCurl(`+string(js)+`, { server: `+jsString(server.URL+"/")+`, key: `+boolJS(key)+` });`, &command)

			dir := t.TempDir()
			mu.Lock()
			got = got[:0]
			mu.Unlock()
			cmd := exec.Command(sh, "-c", command)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "SURFMONKEY_API_KEY=the-secret-key", "PATH="+filepath.Dir(curl)+string(os.PathListSeparator)+os.Getenv("PATH"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("the command failed: %v\n%s\n%s", err, command, out)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("the command made files in its directory: %v\n%s", entries, command)
			}
			mu.Lock()
			calls := append([]struct {
				Header http.Header
				Body   []byte
				Path   string
			}(nil), got...)
			mu.Unlock()
			if len(calls) != 1 || calls[0].Path != "/api/v1/extract" {
				t.Fatalf("calls = %v\n%s", calls, command)
			}
			var sent, want map[string]any
			if err := json.Unmarshal(calls[0].Body, &sent); err != nil {
				t.Fatalf("the server was sent %q: %v", calls[0].Body, err)
			}
			_ = json.Unmarshal(js, &want)
			if !reflect.DeepEqual(sent, want) {
				t.Errorf("the server was sent\n%s\nwant\n%s", describe(sent), describe(want))
			}
			if ct := calls[0].Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			// The key is read from the environment of the shell, and is not in
			// the text of the command, where it would stay in a history.
			wantKey := ""
			if key {
				wantKey = "the-secret-key"
			}
			if got := calls[0].Header.Get("X-API-Key"); got != wantKey {
				t.Errorf("X-API-Key = %q, want %q (key %v)", got, wantKey, key)
			}
		}
	}
}

func boolJS(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// commandCase is a request and the surfmonkey command that sends the same one.
// The picker writes the command, and the command line of Surfmonkey, which has
// a test of its own on the same file, has to read it back into the request.
type commandCase struct {
	Name    string          `json:"name"`
	Request json.RawMessage `json:"request"`
	CLI     string          `json:"cli"`
}

func TestTheCommandIsTheOneThatTheCommandLineReads(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []commandCase
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) < 5 {
		t.Fatalf("%d cases: %v", len(cases), err)
	}
	h := browserHarness(t)
	page := h.page("shop", shopPage)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var got string
			h.script(t, page, `return core.toCLI(`+string(c.Request)+`);`, &got)
			if got != c.CLI {
				t.Errorf("the picker writes\n%s\nthe file has\n%s", got, c.CLI)
			}
		})
	}
}
