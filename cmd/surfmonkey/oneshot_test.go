package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/mcp"
)

// What follows tests the commands without a browser: a stand-in takes the
// place of the private server and notes what the command asked it, and the
// tests in oneshot_browser_test.go run the real thing.

// sentRequest is what a command sent to the stand-in.
type sentRequest struct {
	calls int
	path  string
	body  []byte
}

// decode reads the body into v the way the API does, which is strictly: a
// field that the request type does not have would be refused there.
func (s *sentRequest) decode(t *testing.T, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(s.body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("the request is not one of the API: %v\n%s", err, s.body)
	}
}

// standInFunc puts fn in the place of the private server of the one-shot
// commands.
func standInFunc(t *testing.T, fn func(path string, body []byte) (*mcp.Response, error)) *sentRequest {
	t.Helper()
	sent := &sentRequest{}
	old := sendOneShot
	sendOneShot = func(_ *config.Config, _ io.Writer, path string, req any) (*mcp.Response, error) {
		body, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		sent.calls++
		sent.path, sent.body = path, body
		return fn(path, body)
	}
	t.Cleanup(func() { sendOneShot = old })
	return sent
}

// standIn answers every request with the status and the body.
func standIn(t *testing.T, status int, body string) *sentRequest {
	t.Helper()
	return standInFunc(t, func(string, []byte) (*mcp.Response, error) {
		return &mcp.Response{Status: status, Body: []byte(body)}, nil
	})
}

// runCommand runs a command with the given standard input.
func runCommand(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	old := stdinReader
	stdinReader = strings.NewReader(stdin)
	t.Cleanup(func() { stdinReader = old })
	var out, errb bytes.Buffer
	code = run(args, &out, &errb)
	return out.String(), errb.String(), code
}

const (
	extractAnswer = `{"total":2,"count":2,"items":[{"title":"A","n":"1"},{"title":"B","n":"2"}],"meta":{"navigation":{"url":"https://example.test/list","status":200},"durationMs":12}}`
	contentAnswer = `{"content":"<p>x</p>","length":8,"meta":{"navigation":{"url":"https://example.test/","status":200},"durationMs":3}}`
	harAnswer     = `{"har":{"log":{"version":"1.2","entries":[]}},"meta":{"navigation":{"url":"https://example.test/","status":200},"durationMs":3}}`
)

func TestPageTarget(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "page.html")
	odd := filepath.Join(dir, "a b#c%d.html")
	for _, f := range []string{plain, odd} {
		if err := os.WriteFile(f, []byte("<p>x</p>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for in, want := range map[string]string{
		"https://example.com/a?b=1": "https://example.com/a?b=1",
		"http://localhost:3000":     "http://localhost:3000",
		"file:///tmp/x.html":        "file:///tmp/x.html",
		"example.com":               "https://example.com",
		"example.com/docs":          "https://example.com/docs",
		"localhost:3000":            "https://localhost:3000",
	} {
		if got := pageTarget(in); got != want {
			t.Errorf("pageTarget(%q) = %q, want %q", in, got, want)
		}
	}

	// A file that exists is opened as a file, however it is written, and
	// what is odd in its name is escaped. The path of a file URL starts with a
	// slash, which a Windows path, with its drive letter first, does not.
	urlPath := func(f string) string { return "/" + strings.TrimPrefix(filepath.ToSlash(f), "/") }
	for _, f := range []string{plain, odd} {
		got := pageTarget(f)
		u, err := url.Parse(got)
		if err != nil || u.Scheme != "file" || u.Path != urlPath(f) {
			t.Errorf("pageTarget(%q) = %q (%v)", f, got, err)
		}
	}
	t.Chdir(dir)
	if got := pageTarget("page.html"); got != "file://"+urlPath(plain) {
		t.Errorf("a relative path became %q", got)
	}
	// A host name that is also the name of a directory that does not exist is
	// still a host.
	if got := pageTarget("nothing-here.example"); got != "https://nothing-here.example" {
		t.Errorf("pageTarget = %q", got)
	}
}

func TestParseField(t *testing.T) {
	no := false
	for _, tc := range []struct {
		spec string
		want browser.ExtractField
	}{
		{"title=h1", browser.ExtractField{Name: "title", Selector: "h1"}},
		{"link=a@href", browser.ExtractField{Name: "link", Selector: "a", Attribute: "href"}},
		{"links[]=a@href", browser.ExtractField{Name: "links", Selector: "a", Attribute: "href", Multiple: true}},
		{"tags[]=.tag", browser.ExtractField{Name: "tags", Selector: ".tag", Multiple: true}},
		{"body=main@html", browser.ExtractField{Name: "body", Selector: "main", Attribute: "html"}},
		{"markup=main@outerHTML", browser.ExtractField{Name: "markup", Selector: "main", Attribute: "outerHTML"}},
		{"data=li@data-id", browser.ExtractField{Name: "data", Selector: "li", Attribute: "data-id"}},
		{"price=xpath://span[@class='p']", browser.ExtractField{Name: "price", XPath: "//span[@class='p']"}},
		{"Product Name=h1", browser.ExtractField{Name: "Product Name", Selector: "h1"}},
		// The first = ends the name, so a selector may hold more of them.
		{"who=text=Ann", browser.ExtractField{Name: "who", Selector: "text=Ann"}},
		{`link=a[href="x"]@href`, browser.ExtractField{Name: "link", Selector: `a[href="x"]`, Attribute: "href"}},
		// An @ inside a quoted value is no separator, and one that is not
		// followed by a name is none either.
		{`mail=a[href$="@example.com"]`, browser.ExtractField{Name: "mail", Selector: `a[href$="@example.com"]`}},
		{`mail=a[href$="@example.com"]@href`, browser.ExtractField{Name: "mail", Selector: `a[href$="@example.com"]`, Attribute: "href"}},
		{"odd=a@", browser.ExtractField{Name: "odd", Selector: "a@"}},
		{`{"name":"n","selector":"b","regex":"(\\d+)","default":"0","trim":false}`,
			browser.ExtractField{Name: "n", Selector: "b", Regex: `(\d+)`, Default: "0", Trim: &no}},
	} {
		got, err := parseField(tc.spec)
		if err != nil {
			t.Errorf("parseField(%q): %v", tc.spec, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseField(%q) = %+v, want %+v", tc.spec, got, tc.want)
		}
	}

	for spec, want := range map[string]string{
		"nothing":                   "NAME=SELECTOR",
		"=h1":                       "not a name",
		"[]=h1":                     "not a name",
		`a[href="x"]`:               "NAME=SELECTOR",
		`a[href="x"]=@href`:         "not a name",
		"div > a=h1":                "not a name",
		`{"selector":"x"}`:          "needs a name",
		`{"name":"a","bogus":1}`:    "unknown field",
		`{"name":"a"} {"name":"b"}`: "one JSON object",
		`{"name":`:                  "--field",
	} {
		_, err := parseField(spec)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parseField(%q) = %v, want an error with %q", spec, err, want)
		}
	}
}

func TestFormatRecords(t *testing.T) {
	items := []json.RawMessage{
		json.RawMessage(`{"title":"A, B","n":1,"tags":["x","y"],"gone":null,"ok":true,"q":"say \"hi\"\nnewline","big":12345678901234567890}`),
		// The API may write its items with whitespace in them.
		json.RawMessage("{ \"title\": \"C\",\n  \"extra\": \"e\", \"n\": 2.50 }"),
	}
	fields := []browser.ExtractField{{Name: "title"}, {Name: "n"}, {Name: "tags"}, {Name: "gone"}, {Name: "ok"}, {Name: "q"}}

	t.Run("csv", func(t *testing.T) {
		out, err := formatRecords(items, fields, "csv")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(bytes.NewReader(out)).ReadAll()
		if err != nil {
			t.Fatalf("not a CSV: %v\n%s", err, out)
		}
		want := [][]string{
			// The fields in order, then what else a record has, sorted.
			{"title", "n", "tags", "gone", "ok", "q", "big", "extra"},
			{"A, B", "1", `["x","y"]`, "", "true", "say \"hi\"\nnewline", "12345678901234567890", ""},
			{"C", "2.50", "", "", "", "", "", "e"},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %q\nwant   %q", rows, want)
		}
	})

	t.Run("json", func(t *testing.T) {
		out, err := formatRecords(items, fields, "json")
		if err != nil {
			t.Fatal(err)
		}
		var back []map[string]any
		if err := json.Unmarshal(out, &back); err != nil || len(back) != 2 || back[0]["title"] != "A, B" {
			t.Errorf("%v\n%s", err, out)
		}
		if !strings.HasPrefix(string(out), "[\n  {\n    \"title\"") || !strings.HasSuffix(string(out), "]\n") {
			t.Errorf("not indented, or no final newline: %q", out)
		}
		if out2, _ := formatRecords(items, fields, ""); string(out2) != string(out) {
			t.Error("the default format is not json")
		}
	})

	t.Run("jsonl", func(t *testing.T) {
		out, err := formatRecords(items, fields, "jsonl")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) != 2 {
			t.Fatalf("lines = %q", lines)
		}
		for _, l := range lines {
			if !json.Valid([]byte(l)) {
				t.Errorf("not JSON: %q", l)
			}
		}
		// One line per record, however the API wrote it.
		if lines[1] != `{"title":"C","extra":"e","n":2.50}` {
			t.Errorf("line 2 = %q", lines[1])
		}
	})

	t.Run("nothing found", func(t *testing.T) {
		if out, _ := formatRecords(nil, fields, "json"); string(out) != "[]\n" {
			t.Errorf("json = %q", out)
		}
		if out, _ := formatRecords(nil, fields, "jsonl"); len(out) != 0 {
			t.Errorf("jsonl = %q", out)
		}
		out, err := formatRecords(nil, fields, "csv")
		if err != nil || string(out) != "title,n,tags,gone,ok,q\n" {
			t.Errorf("csv = %q (%v): a header must still say what was asked for", out, err)
		}
	})

	t.Run("errors", func(t *testing.T) {
		if _, err := formatRecords(items, fields, "xml"); err == nil || !strings.Contains(err.Error(), "json, jsonl or csv") {
			t.Errorf("err = %v", err)
		}
		_, err := formatRecords([]json.RawMessage{json.RawMessage(`"just text"`)}, fields, "csv")
		if err == nil || !strings.Contains(err.Error(), "not an object") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestReadSource(t *testing.T) {
	file := filepath.Join(t.TempDir(), "in.txt")
	if err := os.WriteFile(file, []byte("from a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		plain bool
		want  string
	}{
		{"literal", false, "literal"},
		{"-", false, "from stdin"},
		{"-", true, "from stdin"},
		{"@" + file, false, "from a file"},
		{"@" + file, true, "from a file"},
		{file, true, "from a file"},
		// Without plain a path is not a file: it is the text.
		{file, false, file},
	} {
		got, err := readSource(tc.value, tc.plain, strings.NewReader("from stdin"))
		if err != nil || got != tc.want {
			t.Errorf("readSource(%q, %v) = %q, %v; want %q", tc.value, tc.plain, got, err, tc.want)
		}
	}
	if _, err := readSource("@"+file+".missing", false, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v", err)
	}
	if _, err := readSource("-", false, io.LimitReader(zeros{}, maxData+10)); err == nil || !strings.Contains(err.Error(), "MiB") {
		t.Errorf("a source above the limit was read: %v", err)
	}
}

// zeros is an endless reader of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestExtractBuildsTheRequestOfTheAPI(t *testing.T) {
	sent := standIn(t, 200, extractAnswer)
	out, errOut, code := runCommand(t, "", "extract", "https://example.test/list",
		"--root", ".row", "--field", "title=h2", "--field", "links[]=a@href", "--limit", "5",
		"--frame-selector", "iframe#f", "--wait", "networkidle", "--wait-for-selector", "#ready",
		"--delay", "750ms", "--timeout", "20s", "--device", "iPhone 15",
		"-H", "X-One: 1", "-H", "Accept-Language:de", "--fail-on-http-error", "--base-url", "https://base.test/")
	if code != 0 || errOut != "" {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	if sent.calls != 1 || sent.path != "/api/v1/extract" {
		t.Fatalf("sent %d to %q", sent.calls, sent.path)
	}
	var got api.ExtractRequest
	sent.decode(t, &got)
	if got.URL != "https://example.test/list" || got.HTML != "" || got.BaseURL != "https://base.test/" ||
		got.WaitUntil != "networkidle" || got.WaitForSelector != "#ready" || got.WaitForTimeout != 750 || got.Timeout != 20000 ||
		got.Device != "iPhone 15" || !got.FailOnHTTPError {
		t.Errorf("render request = %+v", got.RenderRequest)
	}
	if !reflect.DeepEqual(got.Headers, map[string]string{"X-One": "1", "Accept-Language": "de"}) {
		t.Errorf("headers = %v", got.Headers)
	}
	if got.Root != ".row" || got.Limit != 5 || got.FrameSelector != "iframe#f" {
		t.Errorf("extract spec = %+v", got.ExtractSpec)
	}
	wantFields := []browser.ExtractField{
		{Name: "title", Selector: "h2"},
		{Name: "links", Selector: "a", Attribute: "href", Multiple: true},
	}
	if !reflect.DeepEqual(got.Fields, wantFields) {
		t.Errorf("fields = %+v", got.Fields)
	}
	// The records, as the API found them.
	var records []map[string]string
	if err := json.Unmarshal([]byte(out), &records); err != nil || len(records) != 2 || records[1]["title"] != "B" {
		t.Errorf("out = %q (%v)", out, err)
	}

	// The page may come after the flags or before them.
	sent = standIn(t, 200, extractAnswer)
	if _, errOut, code := runCommand(t, "", "extract", "--field", "t=h1", "example.test"); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	sent.decode(t, &got)
	if got.URL != "https://example.test" {
		t.Errorf("URL = %q", got.URL)
	}
}

func TestOneShotFlagsOverrideData(t *testing.T) {
	data := `{"url":"https://a.test/","root":"li","fields":[{"name":"t","selector":"span"}],"limit":3,
		"waitUntil":"networkidle","headers":{"A":"1"},"proxy":"http://proxy.test:3128","timeout":9000}`
	sent := standIn(t, 200, extractAnswer)

	// Nothing but --data: its request is the one that is sent.
	if _, errOut, code := runCommand(t, "", "extract", "--data", data); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	var got api.ExtractRequest
	sent.decode(t, &got)
	if got.URL != "https://a.test/" || got.Limit != 3 || got.WaitUntil != "networkidle" || got.Proxy != "http://proxy.test:3128" || len(got.Fields) != 1 {
		t.Errorf("request = %+v", got)
	}

	// A flag that was written replaces its field and leaves the others; a
	// flag left out does not reset anything to its default.
	if _, errOut, code := runCommand(t, "", "extract", "https://b.test/", "--data", data, "--limit", "1", "-H", "B: 2", "--field", "x=y"); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	got = api.ExtractRequest{}
	sent.decode(t, &got)
	if got.URL != "https://b.test/" || got.Limit != 1 || got.WaitUntil != "networkidle" || got.Timeout != 9000 || got.Proxy == "" {
		t.Errorf("request = %+v", got)
	}
	if !reflect.DeepEqual(got.Headers, map[string]string{"A": "1", "B": "2"}) {
		t.Errorf("headers = %v", got.Headers)
	}
	if !reflect.DeepEqual(got.Fields, []browser.ExtractField{{Name: "x", Selector: "y"}}) {
		t.Errorf("--field did not replace the fields of --data: %+v", got.Fields)
	}

	// A page on the command line takes the place of the html of --data, as
	// --html takes the place of its url: a request has one or the other.
	if _, errOut, code := runCommand(t, "", "extract", "https://c.test/", "--data", `{"html":"<p>x</p>","fields":[{"name":"p","selector":"p"}]}`); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	got = api.ExtractRequest{}
	sent.decode(t, &got)
	if got.URL != "https://c.test/" || got.HTML != "" {
		t.Errorf("url = %q, html = %q", got.URL, got.HTML)
	}

	// --html takes the place of the url of --data.
	htmlFile := filepath.Join(t.TempDir(), "p.html")
	if err := os.WriteFile(htmlFile, []byte("<p>hello</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := runCommand(t, "", "extract", "--data", data, "--html", htmlFile); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	got = api.ExtractRequest{}
	sent.decode(t, &got)
	if got.URL != "" || got.HTML != "<p>hello</p>" {
		t.Errorf("url = %q, html = %q", got.URL, got.HTML)
	}
}

func TestOneShotReadsStandardInput(t *testing.T) {
	sent := standIn(t, 200, extractAnswer)
	var got api.ExtractRequest

	if _, errOut, code := runCommand(t, "<h1>piped</h1>", "extract", "--html", "-", "--field", "h=h1"); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	sent.decode(t, &got)
	if got.HTML != "<h1>piped</h1>" || got.URL != "" {
		t.Errorf("request = %+v", got.RenderRequest)
	}

	if _, errOut, code := runCommand(t, `{"html":"<p>x</p>","fields":[{"name":"p","selector":"p"}]}`, "extract", "--data", "-"); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	got = api.ExtractRequest{}
	sent.decode(t, &got)
	if got.HTML != "<p>x</p>" || len(got.Fields) != 1 {
		t.Errorf("request = %+v", got)
	}

	// The same input cannot be both.
	before := sent.calls
	_, errOut, code := runCommand(t, "{}", "extract", "--data", "-", "--html", "-", "--field", "a=p")
	if code != 2 || !strings.Contains(errOut, "cannot both read standard input") || sent.calls != before {
		t.Errorf("exit = %d, sent %d more\n%s", code, sent.calls-before, errOut)
	}
}

func TestOneShotViewport(t *testing.T) {
	sent := standIn(t, 200, extractAnswer)
	if _, errOut, code := runCommand(t, "", "extract", "https://example.test", "--field", "a=p", "--width", "800", "--height", "600"); code != 0 {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	var got api.ExtractRequest
	sent.decode(t, &got)
	if got.Viewport == nil || got.Viewport.Width != 800 || got.Viewport.Height != 600 {
		t.Errorf("viewport = %+v", got.Viewport)
	}
	for _, args := range [][]string{{"--width", "800"}, {"--height", "600"}, {"--width", "800", "--height", "0"}, {"--width", "-1", "--height", "5"}} {
		before := sent.calls
		_, errOut, code := runCommand(t, "", append([]string{"extract", "https://example.test", "--field", "a=p"}, args...)...)
		if code != 2 || !strings.Contains(errOut, "--width and --height go together") || sent.calls != before {
			t.Errorf("%v: exit = %d\n%s", args, code, errOut)
		}
	}
}

func TestContentCommand(t *testing.T) {
	sent := standIn(t, 200, contentAnswer)

	// The content, exactly: a program that reads it does not want a newline
	// that the page did not have.
	out, errOut, code := runCommand(t, "", "content", "https://example.test/")
	if code != 0 || errOut != "" || out != "<p>x</p>" {
		t.Fatalf("exit = %d, out = %q\n%s", code, out, errOut)
	}
	if sent.path != "/api/v1/content" {
		t.Errorf("path = %q", sent.path)
	}

	out, _, code = runCommand(t, "", "content", "https://example.test/", "--text", "--selector", "article", "--text-content", "--frame-selector", "iframe")
	if code != 0 || out != "<p>x</p>" {
		t.Fatalf("exit = %d, out = %q", code, out)
	}
	var got api.ContentRequest
	sent.decode(t, &got)
	if sent.path != "/api/v1/text" || got.Selector != "article" || !got.TextContent || got.FrameSelector != "iframe" || got.URL != "https://example.test/" {
		t.Errorf("path = %q, request = %+v", sent.path, got)
	}

	// --json is the response of the API, with the metadata of the load.
	out, _, code = runCommand(t, "", "content", "https://example.test/", "--json")
	if code != 0 || !strings.HasSuffix(out, "}\n") || !strings.Contains(out, "\n  \"content\": \"<p>x</p>\"") || !strings.Contains(out, `"status": 200`) {
		t.Errorf("exit = %d, out = %q", code, out)
	}

	before := sent.calls
	_, errOut, code = runCommand(t, "", "content", "https://example.test/", "--text-content")
	if code != 2 || !strings.Contains(errOut, "--text-content is for --text") || sent.calls != before {
		t.Errorf("exit = %d\n%s", code, errOut)
	}
}

func TestHARCommand(t *testing.T) {
	sent := standIn(t, 200, harAnswer)
	out, errOut, code := runCommand(t, "", "har", "https://example.test/")
	if code != 0 || errOut != "" {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	// The HAR itself, which is what a tool that opens one expects, and not
	// the response of the API around it.
	if out != "{\n  \"log\": {\n    \"version\": \"1.2\",\n    \"entries\": []\n  }\n}\n" {
		t.Errorf("out = %q", out)
	}
	if sent.path != "/api/v1/har" {
		t.Errorf("path = %q", sent.path)
	}
	var got api.HARRequest
	sent.decode(t, &got)
	if got.IncludeBodies {
		t.Error("response bodies were asked for")
	}

	if _, _, code := runCommand(t, "", "har", "https://example.test/", "--include-bodies"); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	sent.decode(t, &got)
	if !got.IncludeBodies {
		t.Error("--include-bodies was not sent")
	}

	out, _, code = runCommand(t, "", "har", "https://example.test/", "--json")
	if code != 0 || !strings.Contains(out, `"har": {`) || !strings.Contains(out, `"meta": {`) {
		t.Errorf("exit = %d, out = %q", code, out)
	}
}

func TestOneShotOutputFile(t *testing.T) {
	dir := t.TempDir()
	standIn(t, 200, extractAnswer)

	file := filepath.Join(dir, "rows.csv")
	out, errOut, code := runCommand(t, "", "extract", "https://example.test/list", "--field", "title=h2", "--field", "n=b", "--format", "csv", "-o", file)
	if code != 0 || errOut != "" {
		t.Fatalf("exit = %d\n%s", code, errOut)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "title,n\nA,1\nB,2\n" {
		t.Errorf("file = %q (%v)", data, err)
	}
	want := "https://example.test/list -> " + file + " (2 records, 16 bytes, HTTP 200)\n"
	if out != want {
		t.Errorf("out = %q\nwant  %q", out, want)
	}

	// "-" is standard output, as everywhere else.
	out, _, code = runCommand(t, "", "extract", "https://example.test/list", "--field", "title=h2", "--format", "jsonl", "-o", "-")
	if code != 0 || !strings.HasPrefix(out, `{"title":"A"`) {
		t.Errorf("exit = %d, out = %q", code, out)
	}

	// A file that cannot be written is a failure, not a quiet success.
	out, errOut, code = runCommand(t, "", "extract", "https://example.test/list", "--field", "title=h2", "-o", dir)
	if code != 1 || !strings.Contains(errOut, "write failed") || out != "" {
		t.Errorf("exit = %d, out = %q\n%s", code, out, errOut)
	}

	// A page that was rendered from HTML has no address to name, and the one
	// that the API makes up for it is not named either.
	standIn(t, 200, `{"content":"hi","length":2,"meta":{"navigation":{"url":"http://surfmonkey.local/","status":200}}}`)
	txt := filepath.Join(dir, "out.txt")
	out, _, code = runCommand(t, "<p>hi</p>", "content", "--html", "-", "-o", txt)
	if code != 0 || out != "standard input -> "+txt+" (2 bytes)\n" {
		t.Errorf("exit = %d, out = %q", code, out)
	}
	htmlFile := filepath.Join(dir, "p.html")
	if err := os.WriteFile(htmlFile, []byte("<p>hi</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, code = runCommand(t, "", "content", "--html", htmlFile, "-o", txt)
	if code != 0 || out != htmlFile+" -> "+txt+" (2 bytes)\n" {
		t.Errorf("exit = %d, out = %q", code, out)
	}
	out, _, code = runCommand(t, "", "content", "--data", `{"html":"<p>hi</p>"}`, "-o", txt)
	if code != 0 || out != "HTML -> "+txt+" (2 bytes)\n" {
		t.Errorf("exit = %d, out = %q", code, out)
	}
}

func TestOneShotFailures(t *testing.T) {
	problem := func(status int, code, detail string) string {
		b, _ := json.Marshal(api.Problem{Type: "https://surfmonkey.test/errors/" + code, Title: "x", Status: status, Detail: detail, Code: code, Runbook: "https://surfmonkey.test/runbook#" + code})
		return string(b)
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		code   int
		want   []string
	}{
		{"the API refuses the request", 400, problem(400, "invalid_argument", "fields[0].name is required"), 2,
			[]string{"extract: fields[0].name is required (invalid_argument)", "see https://surfmonkey.test/runbook#invalid_argument"}},
		{"the request does not validate", 422, problem(422, "invalid_selector", "the selector is not valid"), 2,
			[]string{"the selector is not valid (invalid_selector)"}},
		{"the page does not load", 502, problem(502, "navigation_failed", "navigation to https://example.test/ failed: net::ERR_NAME_NOT_RESOLVED"), 1,
			[]string{"net::ERR_NAME_NOT_RESOLVED (navigation_failed)"}},
		{"the page takes too long", 504, problem(504, "timeout", "the navigation timed out"), 1, []string{"timed out (timeout)"}},
		{"a fault of the server", 500, problem(500, "internal", "internal error"), 1, []string{"internal error (internal)"}},
		{"not a problem document", 500, "boom", 1, []string{"the server answered HTTP 500 boom"}},
		{"a problem without a detail", 404, `{"title":"Not Found","status":404,"code":"not_found"}`, 1, []string{"extract: Not Found (not_found)"}},
		{"a long answer that is not JSON", 503, strings.Repeat("x", 1000), 1, []string{"HTTP 503", "…"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			standIn(t, tc.status, tc.body)
			out, errOut, code := runCommand(t, "", "extract", "https://example.test/", "--field", "a=p")
			if code != tc.code || out != "" {
				t.Errorf("exit = %d, out = %q\n%s", code, out, errOut)
			}
			for _, w := range tc.want {
				if !strings.Contains(errOut, w) {
					t.Errorf("stderr lacks %q:\n%s", w, errOut)
				}
			}
			if len(errOut) > 1200 {
				t.Errorf("stderr is %d bytes: an answer that is not a problem document is cut short", len(errOut))
			}
		})
	}

	t.Run("the server cannot be reached", func(t *testing.T) {
		standInFunc(t, func(string, []byte) (*mcp.Response, error) {
			return nil, errors.New("the browser did not start: no Chrome found")
		})
		out, errOut, code := runCommand(t, "", "content", "https://example.test/")
		if code != 1 || out != "" || !strings.Contains(errOut, "content: the browser did not start: no Chrome found") {
			t.Errorf("exit = %d, out = %q\n%s", code, out, errOut)
		}
	})

	t.Run("an answer that is not what the command takes", func(t *testing.T) {
		standIn(t, 200, "<html>not json</html>")
		for _, args := range [][]string{
			{"extract", "https://example.test/", "--field", "a=p"},
			{"content", "https://example.test/"},
			{"har", "https://example.test/"},
		} {
			out, errOut, code := runCommand(t, "", args...)
			if code != 1 || out != "" || !strings.Contains(errOut, "the answer is not") {
				t.Errorf("%v: exit = %d, out = %q\n%s", args, code, out, errOut)
			}
		}
		// --json passes on what it was given as long as it is JSON, and says
		// so when it is not.
		out, errOut, code := runCommand(t, "", "content", "https://example.test/", "--json")
		if code != 1 || out != "" || !strings.Contains(errOut, "the answer is not") {
			t.Errorf("exit = %d, out = %q\n%s", code, out, errOut)
		}
	})
}

func TestOneShotUsageErrors(t *testing.T) {
	sent := standIn(t, 200, extractAnswer)
	htmlFile := filepath.Join(t.TempDir(), "p.html")
	if err := os.WriteFile(htmlFile, []byte("<p>x</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		stdin string
		args  []string
		want  string
	}{
		{"no page", "", []string{"extract", "--field", "a=p"}, "give the page to open"},
		{"no page for content", "", []string{"content"}, "give the page to open"},
		{"no page for har", "", []string{"har"}, "give the page to open"},
		{"nothing to read", "", []string{"extract", "https://x.test"}, "name what to read"},
		{"a field without a selector", "", []string{"extract", "https://x.test", "--field", "a"}, "NAME=SELECTOR"},
		{"a selector for a name", "", []string{"extract", "https://x.test", "--field", `a[href="x"]`}, "NAME=SELECTOR"},
		{"an unknown format", "", []string{"extract", "https://x.test", "--field", "a=p", "--format", "xml"}, "--format is json, jsonl or csv"},
		{"two pages", "", []string{"extract", "https://x.test", "https://y.test", "--field", "a=p"}, "one page at a time"},
		{"a page and --html", "", []string{"extract", "https://x.test", "--html", htmlFile, "--field", "a=p"}, "give a page or --html, not both"},
		{"--html that is not there", "", []string{"content", "--html", htmlFile + ".missing"}, "--html:"},
		{"--data that is not there", "", []string{"content", "--data", "@" + htmlFile + ".missing"}, "--data:"},
		{"--data that is not JSON", "", []string{"content", "--data", "not json"}, "--data is not a request"},
		{"--data with a field that does not exist", "", []string{"content", "--data", `{"url":"https://x.test","bogus":1}`}, `unknown field "bogus"`},
		{"--data of another operation", "", []string{"content", "--data", `{"url":"https://x.test","fields":[]}`}, `unknown field "fields"`},
		{"--data with two values", "", []string{"content", "--data", `{"url":"https://x.test"} {}`}, "more than one JSON value"},
		{"a header without a name", "", []string{"content", "https://x.test", "-H", "nocolon"}, `write a header as "Name: value"`},
		{"a header with an empty name", "", []string{"content", "https://x.test", "-H", ": value"}, `write a header as "Name: value"`},
		{"an invalid configuration", "", []string{"content", "https://x.test", "--server.port", "70000"}, "invalid configuration"},
		{"a flag that does not exist", "", []string{"content", "https://x.test", "--nope"}, "flag provided but not defined"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := sent.calls
			out, errOut, code := runCommand(t, tc.stdin, tc.args...)
			if code != 2 || out != "" || !strings.Contains(errOut, tc.want) {
				t.Errorf("exit = %d, out = %q\n%s", code, out, errOut)
			}
			if sent.calls != before {
				t.Error("a request was sent: a mistake in the command line must be found before the browser starts")
			}
		})
	}
}

func TestOneShotHelpComesFromTheTable(t *testing.T) {
	for _, name := range []string{"extract", "content", "har"} {
		out, errOut, code := runCommand(t, "", name, "-h")
		if code != 0 && code != 2 {
			t.Errorf("%s -h: exit = %d", name, code)
		}
		text := out + errOut
		for _, want := range []string{"Usage: surfmonkey " + name + " [url] [flags]", "--data JSON", "--html FILE", "-H HEADER", "Configuration flags:", "--fail-on-http-error"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s -h lacks %q", name, want)
			}
		}
	}
	// What only one of them has.
	if out, errOut, _ := runCommand(t, "", "extract", "-h"); !strings.Contains(out+errOut, "--field FIELD") || !strings.Contains(out+errOut, "--format FORMAT") {
		t.Error("extract -h lacks --field or --format")
	}
	if out, errOut, _ := runCommand(t, "", "content", "-h"); !strings.Contains(out+errOut, "--selector SELECTOR") || strings.Contains(out+errOut, "--field FIELD") {
		t.Error("content -h lists the wrong flags")
	}
	if out, errOut, _ := runCommand(t, "", "har", "-h"); !strings.Contains(out+errOut, "--include-bodies") {
		t.Error("har -h lacks --include-bodies")
	}
}

// What the command prints is the only thing on standard output: whatever else
// the process writes to it (the audit log, when it is set to standard output)
// is moved to standard error for the length of the command, and put back.
func TestOneShotKeepsStandardOutputForTheAnswer(t *testing.T) {
	dir := t.TempDir()
	outFile, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	errFile, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	t.Cleanup(func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		// Windows does not remove the directory of a file that is open.
		_, _ = outFile.Close(), errFile.Close()
	})
	os.Stdout, os.Stderr = outFile, errFile

	standInFunc(t, func(string, []byte) (*mcp.Response, error) {
		// What a library that prints to standard output does.
		_, _ = os.Stdout.WriteString("noise from the audit log\n")
		return &mcp.Response{Status: 200, Body: []byte(contentAnswer)}, nil
	})
	if code := run([]string{"content", "https://example.test/"}, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if os.Stdout != outFile {
		t.Error("standard output was not put back")
	}
	gotOut, _ := os.ReadFile(outFile.Name())
	gotErr, _ := os.ReadFile(errFile.Name())
	if string(gotOut) != "<p>x</p>" {
		t.Errorf("standard output = %q", gotOut)
	}
	if !strings.Contains(string(gotErr), "noise from the audit log") {
		t.Errorf("standard error = %q", gotErr)
	}
}

func TestOneShotConfig(t *testing.T) {
	cfg := config.Default()
	cfg.Security.APIKeys = []string{"file:/secrets/key", "exec:/bin/false"}
	cfg.Security.AdminKeys = []string{"admin"}
	cfg.Security.Tenants = []config.TenantConfig{{Name: "t"}}
	cfg.Security.Keys = []config.KeyConfig{{Name: "k"}}
	cfg.Security.KeysFile = "/var/lib/surfmonkey/keys.json"
	cfg.Security.URLPolicy.BlockPrivateNetworks = true
	cfg.Security.URLPolicy.AllowFileURLs = false
	cfg.Security.URLPolicy.AllowedHosts = []string{"*.example.test"}
	cfg.Security.URLPolicy.DeniedHosts = []string{"bad.example.test"}
	cfg.Logging.RequestLogging = true
	cfg.Limits.MaxRedirects = 7

	got, key, err := oneShotConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 48 || strings.Trim(key, "0123456789abcdef") != "" {
		t.Errorf("key = %q: a key is 24 random bytes in hex", key)
	}
	if !reflect.DeepEqual(got.Security.APIKeys, []string{key}) || got.Security.AdminKeys != nil || got.Security.Tenants != nil || got.Security.Keys != nil {
		t.Errorf("the command's key is not the only one: %+v", got.Security)
	}
	if got.Security.URLPolicy.BlockPrivateNetworks || !got.Security.URLPolicy.AllowFileURLs {
		t.Error("a command on the machine of the person must reach its private network and its files")
	}
	if !reflect.DeepEqual(got.Security.URLPolicy.AllowedHosts, []string{"*.example.test"}) || !reflect.DeepEqual(got.Security.URLPolicy.DeniedHosts, []string{"bad.example.test"}) {
		t.Error("the allow and deny lists of the configuration were not kept")
	}
	if got.Limits.MaxRedirects != 7 {
		t.Error("the limits of the configuration were not kept")
	}
	if got.Logging.RequestLogging {
		t.Error("the server logs its request: the command reports the outcome itself")
	}

	// What the operator loaded is not touched, and every command has a key of
	// its own.
	if len(cfg.Security.APIKeys) != 2 || cfg.Security.Tenants == nil || !cfg.Security.URLPolicy.BlockPrivateNetworks || !cfg.Logging.RequestLogging {
		t.Errorf("the original configuration was changed: %+v", cfg.Security)
	}
	if _, other, _ := oneShotConfig(cfg); other == key {
		t.Error("two commands got the same key")
	}
}

// The server logs a page that does not load as a warning, which is the
// command's error to print; everything else is logged as it is elsewhere.
func TestServerNoise(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(serverNoise{Handler: slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})})

	server := log.With("component", "api")
	server.Warn("upstream failure")
	server.Info("request")
	server.With("more", 1).WithGroup("g").Warn("still the server")
	if buf.Len() != 0 {
		t.Fatalf("the server's warnings got through: %q", buf.String())
	}
	server.Error("request failed")
	log.With("component", "browser").Warn("running as root")
	log.Warn("no component at all")

	out := buf.String()
	for _, want := range []string{"request failed", "running as root", "no component at all"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q was dropped:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"upstream failure", "still the server", "msg=request "} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q got through:\n%s", unwanted, out)
		}
	}
	if (serverNoise{Handler: slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError})}).Enabled(context.Background(), slog.LevelWarn) {
		t.Error("the level of the wrapped handler is not respected")
	}
}
