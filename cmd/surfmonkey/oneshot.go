package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/api"
	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/mcp"
	"github.com/newfoundcodes/surfmonkey/internal/version"
)

// The one-shot commands (extract, content, har) are the one-shot operations
// of the API without a server to start. Each builds the very request type
// that its endpoint takes, from its flags or from --data, hands it to the
// handler of a private server that lives in this process, and prints what the
// handler answered. Validation, defaults, templating and the shape of the
// answer are the API's own, because it is the API's code that runs; the
// commands add flags and the printing.

// maxData bounds what --data and --html read from a file or from standard
// input.
const maxData = 64 << 20

// oneShotExit is the exit status of the one-shot commands, for their help and
// manual pages.
const oneShotExit = "0 on success, 1 when the page, the browser or the operation fails, 2 on a usage error or a request that the API refuses as invalid."

// pageTarget turns what somebody types as the page into an address: a URL
// stays as it is, the path of a file that exists becomes a file URL, and
// anything else is taken for a host name.
func pageTarget(target string) string {
	if strings.Contains(target, "://") {
		return target
	}
	if _, err := os.Stat(target); err == nil {
		abs, err := filepath.Abs(target)
		if err != nil {
			return "file://" + target
		}
		path := filepath.ToSlash(abs)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path // C:\dir\page.html is file:///C:/dir/page.html
		}
		return (&url.URL{Scheme: "file", Path: path}).String()
	}
	return "https://" + target
}

// oneShotFlags are the flags that the one-shot commands share. They fill in
// the RenderRequest that every one-shot request of the API starts with, say
// where the answer goes and whether to print the API's response whole.
type oneShotFlags struct {
	out, data, html, baseURL, wait, waitForSelector, device string
	delay, timeout                                          time.Duration
	width, height                                           int
	headers                                                 []string
	failOnHTTPError, asJSON                                 bool

	fs *flag.FlagSet
}

// oneShotFlagDefs are the declarations of the shared flags in the command
// table. what names what the command prints, for the help of -o and --json.
func oneShotFlagDefs(what string) []flagDef {
	return []flagDef{
		opt("o", "FILE", "Write "+what+" to FILE instead of standard output").file(),
		opt("data", "JSON", "The whole request as JSON, as the API takes it; @FILE reads it from a file and - from standard input; the other flags override its fields"),
		opt("html", "FILE", "Render the HTML in FILE (- for standard input) instead of opening a page").file(),
		opt("base-url", "URL", "Address that the relative links of --html resolve against"),
		opt("wait", "STRATEGY", "Wait strategy of the navigation (default load)").oneOf("load", "domcontentloaded", "networkidle", "networkalmostidle", "commit", "none"),
		opt("wait-for-selector", "SELECTOR", "Wait until this element is present"),
		opt("delay", "DURATION", "Extra delay after the page loaded, e.g. 500ms"),
		opt("timeout", "DURATION", "Navigation timeout, e.g. 20s (default server.requestTimeout)"),
		opt("device", "NAME", "Device preset (surfmonkey devices lists them)"),
		opt("width", "PIXELS", "Viewport width (with --height)"),
		opt("height", "PIXELS", "Viewport height (with --width)"),
		opt("H", "HEADER", "Header of the request for the page, \"Name: value\"; repeat for several").many(),
		sw("fail-on-http-error", "Fail when the page answers with a status of 400 or more"),
		sw("json", "Print the whole JSON response of the API instead of "+what),
	}
}

// bind registers the shared flags.
func (o *oneShotFlags) bind(b *binder) {
	o.fs = b.fs
	b.String(&o.out, "o")
	b.String(&o.data, "data")
	b.String(&o.html, "html")
	b.String(&o.baseURL, "base-url")
	b.String(&o.wait, "wait")
	b.String(&o.waitForSelector, "wait-for-selector")
	b.Duration(&o.delay, "delay")
	b.Duration(&o.timeout, "timeout")
	b.String(&o.device, "device")
	b.Int(&o.width, "width")
	b.Int(&o.height, "height")
	b.Func("H", func(v string) error {
		o.headers = append(o.headers, v)
		return nil
	})
	b.Bool(&o.failOnHTTPError, "fail-on-http-error")
	b.Bool(&o.asJSON, "json")
}

// given reports whether a flag was written on the command line, which is
// what lets a flag override a field of --data and a flag left out leave it.
func (o *oneShotFlags) given() map[string]bool {
	set := map[string]bool{}
	o.fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// htmlName is what the line of -o calls a page that was rendered from HTML:
// the file it was read from, standard input, or just HTML (from --data).
func (o *oneShotFlags) htmlName() string {
	switch {
	case !o.given()["html"]:
		return "HTML"
	case o.html == "-":
		return "standard input"
	}
	return o.html
}

// readSource returns the text of what a flag points at: standard input for
// "-", a file for "@path" (or for the plain path when plain is set), and
// otherwise the text itself.
func readSource(value string, plain bool, stdin io.Reader) (string, error) {
	var r io.Reader
	switch {
	case value == "-":
		r = stdin
	case strings.HasPrefix(value, "@") || plain:
		f, err := os.Open(strings.TrimPrefix(value, "@"))
		if err != nil {
			return "", err
		}
		defer func() { _ = f.Close() }()
		r = f
	default:
		return value, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, maxData+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxData {
		return "", fmt.Errorf("more than %d MiB", maxData>>20)
	}
	return string(data), nil
}

// request builds the request of a command: --data first, then the flags that
// were given, over it. req is the command's request type; render is its
// RenderRequest, which the shared flags fill in.
func (o *oneShotFlags) request(req any, render *api.RenderRequest, operands []string, stdin io.Reader) error {
	set := o.given()
	if set["data"] && set["html"] && o.data == "-" && o.html == "-" {
		return errors.New("--data and --html cannot both read standard input")
	}
	if set["data"] {
		text, err := readSource(o.data, false, stdin)
		if err != nil {
			return fmt.Errorf("--data: %w", err)
		}
		dec := json.NewDecoder(strings.NewReader(text))
		dec.DisallowUnknownFields()
		if err := dec.Decode(req); err != nil {
			return fmt.Errorf("--data is not a request of this operation: %w", err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return errors.New("--data holds more than one JSON value")
		}
	}
	if len(operands) > 1 {
		return fmt.Errorf("one page at a time, and %d were given", len(operands))
	}
	if len(operands) == 1 {
		if set["html"] {
			return errors.New("give a page or --html, not both")
		}
		render.URL, render.HTML = pageTarget(operands[0]), ""
	}
	if set["html"] {
		text, err := readSource(o.html, true, stdin)
		if err != nil {
			return fmt.Errorf("--html: %w", err)
		}
		render.HTML, render.URL = text, ""
	}
	if set["base-url"] {
		render.BaseURL = o.baseURL
	}
	if set["wait"] {
		render.WaitUntil = o.wait
	}
	if set["wait-for-selector"] {
		render.WaitForSelector = o.waitForSelector
	}
	if set["delay"] {
		render.WaitForTimeout = browser.Millis(o.delay.Milliseconds())
	}
	if set["timeout"] {
		render.Timeout = browser.Millis(o.timeout.Milliseconds())
	}
	if set["device"] {
		render.Device = o.device
	}
	if set["width"] || set["height"] {
		if o.width <= 0 || o.height <= 0 {
			return errors.New("--width and --height go together and are above zero")
		}
		render.Viewport = &browser.Viewport{Width: o.width, Height: o.height}
	}
	for _, h := range o.headers {
		name, value, ok := strings.Cut(h, ":")
		if name = strings.TrimSpace(name); !ok || name == "" {
			return fmt.Errorf("-H %q: write a header as \"Name: value\"", h)
		}
		if render.Headers == nil {
			render.Headers = map[string]string{}
		}
		render.Headers[name] = strings.TrimSpace(value)
	}
	if set["fail-on-http-error"] {
		render.FailOnHTTPError = o.failOnHTTPError
	}
	if render.URL == "" && render.HTML == "" {
		return errors.New("give the page to open, a URL or the path of a file, or --html, or a url in --data")
	}
	return nil
}

// oneShotConfig is the configuration of the private server of a one-shot
// command, and the key that its requests carry. The command is run by the
// person whose machine it is, so private networks and files may be opened, as
// with shot and pdf; the allow and deny lists of the configuration still
// apply. Whatever keys the configuration holds are set aside for one that
// belongs to this process, so that the profile of the configuration (the
// production one does not serve anonymous requests) cannot lock the command
// out of its own server.
func oneShotConfig(cfg *config.Config) (*config.Config, string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", fmt.Errorf("cannot make a key: %w", err)
	}
	key := hex.EncodeToString(raw)
	next := *cfg
	next.Security.URLPolicy.BlockPrivateNetworks = false
	next.Security.URLPolicy.AllowFileURLs = true
	next.Security.APIKeys = []string{key}
	next.Security.AdminKeys = nil
	next.Security.Tenants = nil
	next.Security.Keys = nil
	// The command reports the outcome of its one request itself, so the
	// access log of the server has nothing to add.
	next.Logging.RequestLogging = false
	return &next, key, nil
}

// serverNoise passes on what the server logs at the error level only. The
// server calls a page that fails to load a warning, and the command prints
// that failure as its error; a real fault of the server still gets through.
// Every other component (the browser, whose warning about running as root
// matters) logs as it does elsewhere.
type serverNoise struct {
	slog.Handler
	server bool
}

func (h serverNoise) Enabled(ctx context.Context, level slog.Level) bool {
	return (!h.server || level >= slog.LevelError) && h.Handler.Enabled(ctx, level)
}

func (h serverNoise) WithAttrs(attrs []slog.Attr) slog.Handler {
	server := h.server
	for _, a := range attrs {
		if a.Key == "component" && a.Value.String() == "api" {
			server = true
		}
	}
	return serverNoise{h.Handler.WithAttrs(attrs), server}
}

func (h serverNoise) WithGroup(name string) slog.Handler {
	return serverNoise{h.Handler.WithGroup(name), h.server}
}

// sendOneShot is how the one-shot commands reach the API. The tests put a
// stand-in in its place for what does not need a browser.
var sendOneShot = callOneShot

// callOneShot sends req to the endpoint at path of a private server that
// lives in this process, starts and stops the browser around it, and returns
// the answer. Ctrl-C and SIGTERM stop the request and clean up.
func callOneShot(cfg *config.Config, stderr io.Writer, path string, req any) (*mcp.Response, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	next, key, err := oneShotConfig(cfg)
	if err != nil {
		return nil, err
	}
	log := slog.New(serverNoise{Handler: slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn})})
	proc := &inProcessServer{cfg: next, log: log, name: "oneshot"}
	defer proc.close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	caller := &mcp.HandlerCaller{Handler: proc.handler, Key: key, KeyHeader: next.Security.APIKeyHeader, UserAgent: version.UserAgent()}
	resp, err := caller.Do(ctx, http.MethodPost, path, body)
	if err != nil && ctx.Err() != nil {
		return nil, errors.New("interrupted")
	}
	return resp, err
}

// oneShotSpec is what differs between the one-shot commands.
type oneShotSpec struct {
	name  string
	flags *oneShotFlags
	// path is the endpoint, asked for after the flags were read (content
	// switches to /api/v1/text with --text).
	path func() string
	// bind registers the flags of the command itself and returns the step
	// that applies them to the request once the command line was read.
	bind func(b *binder) func() error
	// request returns the request that the command builds and its
	// RenderRequest, which the shared flags fill in.
	request func() (any, *api.RenderRequest)
	// print turns the API's answer into what the command prints.
	print func(answer []byte, o *oneShotFlags) (outcome, error)
}

// outcome is what a one-shot command has to say: the data, which page it
// came from, the status of that page and what else the line that -o prints
// should mention (12 records).
type outcome struct {
	data   []byte
	page   string
	status int
	detail string
}

// runOneShot runs a one-shot command: it reads the flags, builds the request
// from them and from --data, sends it to the endpoint and prints the answer.
func runOneShot(spec oneShotSpec, args []string, stdout, stderr io.Writer) int {
	name := spec.name
	fs, bind := newFlagSet(name, stderr)
	spec.flags.bind(bind)
	apply := spec.bind(bind)
	cfg, operands, err := loadConfigInterspersed(fs, args)
	if err != nil {
		return configFailure(err, stderr)
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err)
		return 2
	}
	req, render := spec.request()
	if err := spec.flags.request(req, render, operands, stdinReader); err != nil {
		return usageError(name, stderr, "%v", err)
	}
	if err := apply(); err != nil {
		return usageError(name, stderr, "%v", err)
	}

	// Standard output carries the answer. Whatever else in this process
	// prints to it (an audit log that writes to standard output) goes to
	// standard error instead.
	out := stdout
	if f, ok := stdout.(*os.File); ok && f == os.Stdout {
		os.Stdout = os.Stderr
		defer func() { os.Stdout = f }()
	}

	resp, err := sendOneShot(cfg, stderr, spec.path(), req)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	if resp.Status < 200 || resp.Status > 299 {
		return answerFailure(name, resp, stderr)
	}
	res, err := spec.print(resp.Body, spec.flags)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	if render.HTML != "" {
		// The address that the API gives HTML to render is made up, and so is
		// its status: say where the HTML came from instead.
		res.page, res.status = spec.flags.htmlName(), 0
	}
	return spec.flags.emit(out, stderr, res)
}

// usageError reports a mistake in the command line and returns the exit
// status for it.
func usageError(name string, stderr io.Writer, format string, a ...any) int {
	fmt.Fprintf(stderr, "%s: %s\nsurfmonkey %s -h lists the flags.\n", name, fmt.Sprintf(format, a...), name)
	return 2
}

// answerFailure reports what the API answered when it did not succeed and
// returns the exit status: 2 for a request that the API refuses as invalid,
// 1 for everything else.
func answerFailure(name string, resp *mcp.Response, stderr io.Writer) int {
	var p api.Problem
	if json.Unmarshal(resp.Body, &p) == nil && (p.Detail != "" || p.Title != "") {
		msg := p.Detail
		if msg == "" {
			msg = p.Title
		}
		if p.Code != "" {
			msg += " (" + p.Code + ")"
		}
		fmt.Fprintf(stderr, "%s: %s\n", name, msg)
		if p.Runbook != "" {
			fmt.Fprintf(stderr, "see %s\n", p.Runbook)
		}
	} else {
		text := strings.TrimSpace(string(resp.Body))
		if len(text) > 300 {
			text = text[:300] + "…"
		}
		fmt.Fprintf(stderr, "%s: the server answered HTTP %d %s\n", name, resp.Status, text)
	}
	if resp.Status == http.StatusBadRequest || resp.Status == http.StatusUnprocessableEntity {
		return 2
	}
	return 1
}

// emit writes what a command produced: to the file of -o, with a line that
// says so on standard output as shot and pdf do, or to standard output, which
// gets a final newline when it is a terminal and the data has none.
func (o *oneShotFlags) emit(stdout, stderr io.Writer, res outcome) int {
	data := res.data
	if o.out != "" && o.out != "-" {
		if err := os.WriteFile(o.out, data, 0o644); err != nil {
			fmt.Fprintf(stderr, "write failed: %v\n", err)
			return 1
		}
		var parts []string
		if res.detail != "" {
			parts = append(parts, res.detail)
		}
		parts = append(parts, fmt.Sprintf("%d bytes", len(data)))
		if res.status > 0 {
			parts = append(parts, fmt.Sprintf("HTTP %d", res.status))
		}
		fmt.Fprintf(stdout, "%s -> %s (%s)\n", res.page, o.out, strings.Join(parts, ", "))
		return 0
	}
	if _, err := stdout.Write(data); err != nil {
		fmt.Fprintf(stderr, "write failed: %v\n", err)
		return 1
	}
	if len(data) > 0 && data[len(data)-1] != '\n' && isTerminal(stdout) {
		_, _ = stdout.Write([]byte("\n"))
	}
	return 0
}

// isTerminal reports whether w is a terminal.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// pageOf is where the page of an answer ended up and the status it answered
// with; a page that was rendered from HTML has neither.
func pageOf(m api.OneShotMeta) (page string, status int) {
	if m.Navigation == nil || m.Navigation.URL == "" {
		return "page", 0
	}
	return m.Navigation.URL, m.Navigation.Status
}

// indentJSON re-indents the JSON that the API wrote.
func indentJSON(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err != nil {
		return nil, fmt.Errorf("the answer is not JSON: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// ---------------------------------------------------------------------------
// extract

// attributeNamePattern is what the attribute of NAME=SELECTOR@ATTRIBUTE looks
// like, which is how it is told from an @ inside a selector.
var attributeNamePattern = regexp.MustCompile(`^[A-Za-z_:][A-Za-z0-9_:.-]*$`)

// selectorSyntax are characters that a name has no use for and that a
// selector has: a name that holds one is a selector that was written without
// its NAME=, and the first = inside it was taken for the separator.
const selectorSyntax = `[]()<>"'#\`

// parseField reads one --field: a JSON object, which is the API's field in
// full, or NAME=SELECTOR with an attribute after an @ (NAME=SELECTOR@ATTRIBUTE;
// html and outerHTML are the markup), NAME[] for every match as a list, and
// NAME=xpath:EXPRESSION for an XPath, whose attributes are written in the
// expression.
func parseField(spec string) (browser.ExtractField, error) {
	spec = strings.TrimSpace(spec)
	var f browser.ExtractField
	if strings.HasPrefix(spec, "{") {
		dec := json.NewDecoder(strings.NewReader(spec))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return f, fmt.Errorf("--field %s: %w", spec, err)
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return f, fmt.Errorf("--field %s: a field is one JSON object", spec)
		}
		if f.Name == "" {
			return f, fmt.Errorf("--field %s: a field needs a name", spec)
		}
		return f, nil
	}
	name, rest, ok := strings.Cut(spec, "=")
	if !ok {
		return f, fmt.Errorf("--field %q: write NAME=SELECTOR, or a JSON object", spec)
	}
	if strings.HasSuffix(name, "[]") {
		f.Multiple = true
		name = strings.TrimSuffix(name, "[]")
	}
	if strings.TrimSpace(name) == "" || strings.ContainsAny(name, selectorSyntax) {
		return f, fmt.Errorf("--field %q: write NAME=SELECTOR, and %q is not a name", spec, name)
	}
	f.Name = strings.TrimSpace(name)
	if expr, ok := strings.CutPrefix(rest, "xpath:"); ok {
		f.XPath = expr
		return f, nil
	}
	f.Selector, f.Attribute = splitAttribute(rest)
	return f, nil
}

// splitAttribute splits SELECTOR@ATTRIBUTE at the last @, when what follows
// it is nothing but an attribute name. An @ inside the quoted value of an
// attribute selector (a[href$="@example.com"]) is therefore no separator.
func splitAttribute(s string) (selector, attribute string) {
	i := strings.LastIndex(s, "@")
	if i < 0 || !attributeNamePattern.MatchString(s[i+1:]) {
		return s, ""
	}
	return s[:i], s[i+1:]
}

// extractColumns are the columns of the CSV of records: the fields in order,
// then any other key that a record has, sorted.
func extractColumns(fields []browser.ExtractField, records []map[string]any) []string {
	var columns []string
	seen := map[string]bool{}
	for _, f := range fields {
		if !seen[f.Name] {
			seen[f.Name] = true
			columns = append(columns, f.Name)
		}
	}
	var extra []string
	for _, r := range records {
		for k := range r {
			if !seen[k] {
				seen[k] = true
				extra = append(extra, k)
			}
		}
	}
	sort.Strings(extra)
	return append(columns, extra...)
}

// cell is how a value of a record is written in a CSV: text as it is, numbers
// and booleans in their JSON form, nothing for null, and a list or an object
// as JSON.
func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	out, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(out)
}

// formatRecords prints the records of an extraction as JSON (one indented
// array), JSON Lines (one compact record per line) or CSV (a header row of the
// fields, then a row per record).
func formatRecords(items []json.RawMessage, fields []browser.ExtractField, format string) ([]byte, error) {
	switch format {
	case "", "json":
		if items == nil {
			items = []json.RawMessage{}
		}
		out, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(out, '\n'), nil
	case "jsonl":
		var out bytes.Buffer
		for _, item := range items {
			if err := json.Compact(&out, item); err != nil {
				return nil, err
			}
			out.WriteByte('\n')
		}
		return out.Bytes(), nil
	case "csv":
		records := make([]map[string]any, len(items))
		for i, item := range items {
			dec := json.NewDecoder(bytes.NewReader(item))
			dec.UseNumber()
			if err := dec.Decode(&records[i]); err != nil {
				return nil, fmt.Errorf("record %d is not an object, which a CSV needs: %w", i+1, err)
			}
		}
		columns := extractColumns(fields, records)
		var out bytes.Buffer
		w := csv.NewWriter(&out)
		if err := w.Write(columns); err != nil {
			return nil, err
		}
		row := make([]string, len(columns))
		for _, r := range records {
			for i, c := range columns {
				row[i] = cell(r[c])
			}
			if err := w.Write(row); err != nil {
				return nil, err
			}
		}
		w.Flush()
		return out.Bytes(), w.Error()
	}
	return nil, fmt.Errorf("--format is json, jsonl or csv, not %q", format)
}

// cmdExtract is "surfmonkey extract": POST /api/v1/extract without a server.
func cmdExtract(args []string, stdout, stderr io.Writer) int {
	var flags oneShotFlags
	var req api.ExtractRequest
	var root, frameSelector, format string
	var limit int
	var fieldSpecs []string
	return runOneShot(oneShotSpec{
		name:  "extract",
		flags: &flags,
		path:  func() string { return "/api/v1/extract" },
		bind: func(b *binder) func() error {
			b.String(&root, "root")
			b.Func("field", func(v string) error {
				fieldSpecs = append(fieldSpecs, v)
				return nil
			})
			b.Int(&limit, "limit")
			b.String(&frameSelector, "frame-selector")
			b.String(&format, "format")
			return func() error {
				set := flags.given()
				if set["root"] {
					req.Root = root
				}
				if set["limit"] {
					req.Limit = limit
				}
				if set["frame-selector"] {
					req.FrameSelector = frameSelector
				}
				if len(fieldSpecs) > 0 {
					req.Fields = nil
					for _, spec := range fieldSpecs {
						f, err := parseField(spec)
						if err != nil {
							return err
						}
						req.Fields = append(req.Fields, f)
					}
				}
				if len(req.Fields) == 0 {
					return errors.New("name what to read: --field NAME=SELECTOR, or fields in --data")
				}
				switch format {
				case "", "json", "jsonl", "csv":
					return nil
				}
				return fmt.Errorf("--format is json, jsonl or csv, not %q", format)
			}
		},
		request: func() (any, *api.RenderRequest) { return &req, &req.RenderRequest },
		print: func(answer []byte, o *oneShotFlags) (outcome, error) {
			var resp api.ExtractResponse
			if err := json.Unmarshal(answer, &resp); err != nil {
				return outcome{}, fmt.Errorf("the answer is not an extraction: %w", err)
			}
			res := outcome{detail: fmt.Sprintf("%d records", resp.Count)}
			res.page, res.status = pageOf(resp.Meta)
			var err error
			if o.asJSON {
				res.data, err = indentJSON(answer)
			} else {
				res.data, err = formatRecords(resp.Items, req.Fields, format)
			}
			return res, err
		},
	}, args, stdout, stderr)
}

// ---------------------------------------------------------------------------
// content

// cmdContent is "surfmonkey content": POST /api/v1/content, or /api/v1/text
// with --text, without a server.
func cmdContent(args []string, stdout, stderr io.Writer) int {
	var flags oneShotFlags
	var req api.ContentRequest
	var selector, frameSelector string
	var text, textContent bool
	return runOneShot(oneShotSpec{
		name:  "content",
		flags: &flags,
		path: func() string {
			if text {
				return "/api/v1/text"
			}
			return "/api/v1/content"
		},
		bind: func(b *binder) func() error {
			b.String(&selector, "selector")
			b.Bool(&text, "text")
			b.Bool(&textContent, "text-content")
			b.String(&frameSelector, "frame-selector")
			return func() error {
				set := flags.given()
				if set["selector"] {
					req.Selector = selector
				}
				if set["text-content"] {
					req.TextContent = textContent
				}
				if set["frame-selector"] {
					req.FrameSelector = frameSelector
				}
				if req.TextContent && !text {
					return errors.New("--text-content is for --text, which prints the visible text of the page")
				}
				return nil
			}
		},
		request: func() (any, *api.RenderRequest) { return &req, &req.RenderRequest },
		print: func(answer []byte, o *oneShotFlags) (outcome, error) {
			var resp api.ContentResponse
			if err := json.Unmarshal(answer, &resp); err != nil {
				return outcome{}, fmt.Errorf("the answer is not content: %w", err)
			}
			res := outcome{data: []byte(resp.Content)}
			res.page, res.status = pageOf(resp.Meta)
			var err error
			if o.asJSON {
				res.data, err = indentJSON(answer)
			}
			return res, err
		},
	}, args, stdout, stderr)
}

// ---------------------------------------------------------------------------
// har

// cmdHAR is "surfmonkey har": POST /api/v1/har without a server.
func cmdHAR(args []string, stdout, stderr io.Writer) int {
	var flags oneShotFlags
	var req api.HARRequest
	var includeBodies bool
	return runOneShot(oneShotSpec{
		name:  "har",
		flags: &flags,
		path:  func() string { return "/api/v1/har" },
		bind: func(b *binder) func() error {
			b.Bool(&includeBodies, "include-bodies")
			return func() error {
				if flags.given()["include-bodies"] {
					req.IncludeBodies = includeBodies
				}
				return nil
			}
		},
		request: func() (any, *api.RenderRequest) { return &req, &req.RenderRequest },
		print: func(answer []byte, o *oneShotFlags) (outcome, error) {
			var resp struct {
				HAR  json.RawMessage `json:"har"`
				Meta api.OneShotMeta `json:"meta"`
			}
			if err := json.Unmarshal(answer, &resp); err != nil {
				return outcome{}, fmt.Errorf("the answer is not a HAR: %w", err)
			}
			res := outcome{}
			res.page, res.status = pageOf(resp.Meta)
			var err error
			if o.asJSON {
				res.data, err = indentJSON(answer)
			} else {
				res.data, err = indentJSON(resp.HAR)
			}
			return res, err
		},
	}, args, stdout, stderr)
}
