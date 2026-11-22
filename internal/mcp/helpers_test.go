package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCaller answers the requests of the tools without a server.
type fakeCaller struct {
	mu     sync.Mutex
	calls  []fakeCall
	answer func(ctx context.Context, path string, body map[string]any) (*Response, error)
}

type fakeCall struct {
	Method string
	Path   string
	Body   map[string]any
}

func (f *fakeCaller) Do(ctx context.Context, method, path string, body []byte) (*Response, error) {
	var parsed map[string]any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("the tool sent a body that is not JSON: %w", err)
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, fakeCall{method, path, parsed})
	f.mu.Unlock()
	return f.answer(ctx, path, parsed)
}

func (f *fakeCaller) last(t *testing.T) fakeCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("the tool made no request")
	}
	return f.calls[len(f.calls)-1]
}

// json200 answers with a JSON document, written the way the API writes it:
// without escaping the characters of markup.
func json200(v any) (*Response, error) {
	b, err := marshal(v)
	if err != nil {
		return nil, err
	}
	return &Response{Status: 200, Header: http.Header{}, Body: b}, nil
}

// problemResponse answers like the API does for an error.
func problemResponse(status int, code, detail string) (*Response, error) {
	b, _ := json.Marshal(map[string]any{"type": "https://example.test/errors/" + code, "title": http.StatusText(status), "status": status, "detail": detail, "code": code, "runbook": "https://example.test/runbook#" + code})
	return &Response{Status: status, Header: http.Header{}, Body: b}, nil
}

// client is the other end of a server under test.
type client struct {
	t      *testing.T
	in     *io.PipeWriter
	out    *bufio.Reader
	done   chan struct{}
	lines  chan string
	closed bool
}

// start runs a server on pipes and returns its client. The server is stopped
// when the test ends.
func start(t *testing.T, s *Server) *client {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	c := &client{t: t, in: inW, out: bufio.NewReader(outR), done: make(chan struct{}), lines: make(chan string, 64)}
	go func() {
		defer close(c.done)
		_ = s.Serve(ctx, inR, outW)
		_ = outW.Close()
	}()
	go func() {
		defer close(c.lines)
		for {
			line, err := c.out.ReadString('\n')
			if line != "" {
				c.lines <- strings.TrimRight(line, "\n")
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		select {
		case <-c.done:
		case <-time.After(5 * time.Second):
			t.Error("the server did not stop")
		}
	})
	return c
}

// send writes one message (or batch) as a line.
func (c *client) send(v any) {
	c.t.Helper()
	var line []byte
	switch x := v.(type) {
	case string:
		line = []byte(x)
	case []byte:
		line = x
	default:
		b, err := json.Marshal(v)
		if err != nil {
			c.t.Fatal(err)
		}
		line = b
	}
	if _, err := c.in.Write(append(line, '\n')); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

// close ends the input, as a client does when it is done.
func (c *client) close() {
	if !c.closed {
		c.closed = true
		_ = c.in.Close()
	}
}

// read waits for the next line of output.
func (c *client) read() string {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.t.Fatal("the server closed its output")
		}
		return line
	case <-time.After(10 * time.Second):
		c.t.Fatal("no answer from the server")
	}
	return ""
}

// readMap waits for the next message and decodes it, checking that it is a
// JSON-RPC 2.0 message.
func (c *client) readMap() map[string]any {
	c.t.Helper()
	line := c.read()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		c.t.Fatalf("the output is not a JSON message: %v\n%s", err, line)
	}
	if m["jsonrpc"] != "2.0" {
		c.t.Fatalf(`the output is not a JSON-RPC 2.0 message: %s`, line)
	}
	return m
}

// silent asserts that nothing arrives for a short while.
func (c *client) silent(d time.Duration) {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if ok {
			c.t.Fatalf("unexpected output: %s", line)
		}
	case <-time.After(d):
	}
}

// request sends a request and returns its answer.
func (c *client) request(id any, method string, params any) map[string]any {
	c.t.Helper()
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	c.send(msg)
	m := c.readMap()
	got, _ := json.Marshal(m["id"])
	want, _ := json.Marshal(id)
	if string(got) != string(want) {
		c.t.Fatalf("the answer is for id %s, not %s (error: %v)", got, want, m["error"])
	}
	return m
}

// modernMeta is the _meta of a request of revision 2026-07-28.
func modernMeta() map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/protocolVersion":    ProtocolStateless,
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "1"},
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
}

// modern is params with the per-request metadata added.
func modern(params map[string]any) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	params["_meta"] = modernMeta()
	return params
}

func resultOf(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	r, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("not a result: %v", m)
	}
	return r
}

func errorOf(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	e, ok := m["error"].(map[string]any)
	if !ok {
		t.Fatalf("not an error: %v", m)
	}
	return e
}

// newServer is a server over a fake caller that answers every call with ok.
func newServer(f *fakeCaller) *Server {
	return &Server{Name: "surfmonkey", Title: "Surfmonkey", Version: "1.2.3", Caller: f}
}

// toolResult calls a tool through the server and returns its result.
func toolResult(t *testing.T, c *client, id any, name string, args map[string]any) map[string]any {
	t.Helper()
	return resultOf(t, c.request(id, "tools/call", modern(map[string]any{"name": name, "arguments": args})))
}

// texts returns the text items of a result, and the number of images.
func texts(t *testing.T, res map[string]any) (all []string, images int) {
	t.Helper()
	items, _ := res["content"].([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		switch m["type"] {
		case "text":
			s, ok := m["text"].(string)
			if !ok {
				t.Fatalf("a text item without text: %v", m)
			}
			all = append(all, s)
		case "image":
			images++
			if d, _ := m["data"].(string); d == "" {
				t.Fatalf("an image item without data: %v", m)
			}
			if mt, _ := m["mimeType"].(string); !strings.HasPrefix(mt, "image/") {
				t.Fatalf("an image item without a mime type: %v", m)
			}
		default:
			t.Fatalf("unexpected content item: %v", m)
		}
	}
	return all, images
}
