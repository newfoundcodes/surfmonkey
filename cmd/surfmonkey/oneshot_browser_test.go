package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/bundled"
)

// requireBrowser skips the test when no browser can be started here.
func requireBrowser(t *testing.T) {
	t.Helper()
	if os.Getenv("SURFMONKEY_SKIP_BROWSER_TESTS") != "" {
		t.Skip("browser tests disabled")
	}
	if _, err := browser.FindExecutable(""); err != nil && !bundled.Available() {
		t.Skipf("no browser: %v", err)
	}
}

// withoutBrowserNotices drops the lines that the browser logs about itself (a
// build without an embedded browser says that it uses the system one), which
// are not what these tests look at.
func withoutBrowserNotices(stderr string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if !strings.Contains(line, "component=browser") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// runWithBrowser runs a command that starts a browser, for a process that may
// be root, as it is in a container.
func runWithBrowser(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	out, errOut, code := runCommand(t, stdin, append(append([]string{}, args...), "--browser.no-sandbox=true")...)
	return out, withoutBrowserNotices(errOut), code
}

// oneShotLeftovers lists the private data directories of the one-shot
// commands that were not removed.
func oneShotLeftovers(t *testing.T) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(os.TempDir(), "surfmonkey-oneshot-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

const productPage = `<!doctype html>
<html><head><title>Products</title></head><body>
<h1>Product list</h1>
<ul id="list">
  <li class="item"><h3>Anvil</h3><a href="/p/anvil">more</a> <span class="tag">heavy</span> <span class="tag">iron</span> <i class="seen">%[1]s</i></li>
  <li class="item"><h3>Rope</h3><a href="/p/rope">more</a> <span class="tag">long</span> <i class="seen">%[1]s</i></li>
</ul>
<script>
  // What only a browser sees: an item that a script adds a moment after the load.
  setTimeout(function () {
    document.getElementById('list').insertAdjacentHTML('beforeend',
      '<li class="item late"><h3>Bucket</h3><a href="/p/bucket">more</a> <i class="seen">%[1]s</i></li>');
  }, 150);
</script>
</body></html>`

// These run the commands as somebody would, with a browser, against a site on
// this machine: no stand-in, the private server of the command included.
func TestOneShotCommandsWithABrowser(t *testing.T) {
	requireBrowser(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, productPage, r.Header.Get("X-Try"))
		}
	}))
	defer site.Close()
	before := oneShotLeftovers(t)

	t.Run("extract reads what a script made", func(t *testing.T) {
		out, errOut, code := runWithBrowser(t, "", "extract", site.URL+"/list",
			"--root", ".item", "--field", "name=h3", "--field", "href=a@href", "--field", "tags[]=.tag",
			"--field", "seen=i.seen", "--wait-for-selector", ".late", "-H", "X-Try: sent by the flag")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d\n%s", code, errOut)
		}
		var items []struct {
			Name string   `json:"name"`
			Href string   `json:"href"`
			Tags []string `json:"tags"`
			Seen string   `json:"seen"`
		}
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if len(items) != 3 || items[0].Name != "Anvil" || items[2].Name != "Bucket" {
			t.Fatalf("items = %+v", items)
		}
		if items[0].Href != site.URL+"/p/anvil" || strings.Join(items[0].Tags, ",") != "heavy,iron" || len(items[2].Tags) != 0 {
			t.Errorf("items[0] = %+v, items[2] = %+v", items[0], items[2])
		}
		if items[1].Seen != "sent by the flag" {
			t.Errorf("the header of -H did not reach the page: %q", items[1].Seen)
		}
	})

	t.Run("extract as CSV, from a file, with a limit", func(t *testing.T) {
		page := filepath.Join(t.TempDir(), "rows.html")
		if err := os.WriteFile(page, []byte(`<table><tr><td>a</td><td>1</td></tr><tr><td>b, c</td><td>2</td></tr><tr><td>d</td><td>3</td></tr></table>`), 0o600); err != nil {
			t.Fatal(err)
		}
		out, errOut, code := runWithBrowser(t, "", "extract", page, "--root", "tr", "--field", "name=td:first-child", "--field", "n=td:last-child", "--limit", "2", "--format", "csv")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d\n%s", code, errOut)
		}
		rows, err := csv.NewReader(strings.NewReader(out)).ReadAll()
		if err != nil || len(rows) != 3 || rows[0][0] != "name" || rows[2][0] != "b, c" || rows[2][1] != "2" {
			t.Errorf("rows = %q (%v)\n%s", rows, err, out)
		}
	})

	t.Run("content and text", func(t *testing.T) {
		out, errOut, code := runWithBrowser(t, "", "content", site.URL+"/list", "--delay", "400ms")
		if code != 0 || errOut != "" || !strings.Contains(out, "<title>Products</title>") || !strings.Contains(out, "Bucket") {
			t.Errorf("exit = %d\n%s\n%s", code, out, errOut)
		}
		out, errOut, code = runWithBrowser(t, "", "content", site.URL+"/list", "--text", "--selector", "li.item >> nth=1", "--delay", "400ms")
		if code != 0 || errOut != "" || !strings.Contains(out, "Rope") || strings.Contains(out, "Anvil") || strings.Contains(out, "<") {
			t.Errorf("exit = %d\n%q\n%s", code, out, errOut)
		}
	})

	t.Run("HTML from standard input, written to a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "out.txt")
		out, errOut, code := runWithBrowser(t, `<main><p>piped <b>in</b></p><script>document.querySelector('p').append(' and scripted')</script></main>`,
			"content", "--html", "-", "--text", "-o", file)
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d\n%s", code, errOut)
		}
		data, err := os.ReadFile(file)
		if err != nil || strings.TrimSpace(string(data)) != "piped in and scripted" {
			t.Errorf("file = %q (%v)", data, err)
		}
		if !strings.HasPrefix(out, "standard input -> "+file+" (") || strings.Contains(out, "HTTP") || strings.Contains(out, "surfmonkey.local") {
			t.Errorf("out = %q", out)
		}
	})

	t.Run("har of the load", func(t *testing.T) {
		out, errOut, code := runWithBrowser(t, "", "har", site.URL+"/list", "--include-bodies", "-H", "X-Try: har")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d\n%s", code, errOut)
		}
		var doc struct {
			Log struct {
				Version string `json:"version"`
				Entries []struct {
					Request struct {
						URL     string `json:"url"`
						Headers []struct{ Name, Value string }
					}
					Response struct {
						Status  int
						Content struct{ Text string }
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Log.Version != "1.2" {
			t.Fatalf("%v\n%.300s", err, out)
		}
		found := false
		for _, e := range doc.Log.Entries {
			if e.Request.URL != site.URL+"/list" {
				continue
			}
			found = true
			sent := false
			for _, h := range e.Request.Headers {
				if strings.EqualFold(h.Name, "X-Try") && h.Value == "har" {
					sent = true
				}
			}
			if e.Response.Status != 200 || !sent || !strings.Contains(e.Response.Content.Text, "Anvil") {
				t.Errorf("entry = %+v (header sent: %v)", e.Response, sent)
			}
		}
		if !found {
			t.Errorf("no entry for the page among %d", len(doc.Log.Entries))
		}
	})

	t.Run("the production profile", func(t *testing.T) {
		// A configuration that does not serve anonymous requests does not lock
		// the command out of its own server.
		out, errOut, code := runWithBrowser(t, "", "extract", site.URL+"/list", "--field", "h=h1", "--profile", "production")
		if code != 0 || !strings.Contains(out, "Product list") {
			t.Errorf("exit = %d\n%s\n%s", code, out, errOut)
		}
	})

	t.Run("an HTTP error is the page's, unless it is asked to fail", func(t *testing.T) {
		out, errOut, code := runWithBrowser(t, "", "content", site.URL+"/missing")
		if code != 0 || !strings.Contains(out, "404") {
			t.Errorf("exit = %d\n%s\n%s", code, out, errOut)
		}
		out, errOut, code = runWithBrowser(t, "", "content", site.URL+"/missing", "--fail-on-http-error")
		if code != 1 || out != "" || !strings.Contains(errOut, "404") {
			t.Errorf("exit = %d, out = %q\n%s", code, out, errOut)
		}
	})

	t.Run("a page that cannot be reached", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close() // nothing listens there now
		out, errOut, code := runWithBrowser(t, "", "extract", "http://"+addr+"/", "--field", "h=h1")
		if code != 1 || out != "" {
			t.Fatalf("exit = %d, out = %q\n%s", code, out, errOut)
		}
		// The error, which says what and where to read on, and none of the
		// log lines that a server writes about a request.
		if !strings.Contains(errOut, "extract: navigation to http://"+addr+"/ failed") || !strings.Contains(errOut, "navigation_failed") {
			t.Errorf("stderr = %s", errOut)
		}
		if strings.Contains(errOut, "level=") || strings.Count(errOut, "\n") > 3 {
			t.Errorf("stderr is more than the error:\n%s", errOut)
		}
	})

	t.Run("nothing is left behind", func(t *testing.T) {
		if after := oneShotLeftovers(t); len(after) != len(before) {
			t.Errorf("data directories left behind: %v (before: %v)", after, before)
		}
	})
}
