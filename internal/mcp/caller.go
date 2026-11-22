package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Response is what the Surfmonkey API answered.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Caller sends a request to the Surfmonkey API. An error is a failure to get
// an answer (the server is not there, the browser did not start); an answer
// with a 4xx or 5xx status is a Response like any other, and the tools turn
// it into a message the agent can act on.
type Caller interface {
	Do(ctx context.Context, method, path string, body []byte) (*Response, error)
}

// maxResponseBytes bounds what one API answer may weigh. A full page capture
// of a long page in JSON is well below it. It is a variable for the tests.
var maxResponseBytes = 64 << 20

// HTTPCaller sends the requests to a Surfmonkey server over HTTP.
type HTTPCaller struct {
	// BaseURL is the address of the server, without a trailing slash.
	BaseURL string
	// Key is the API key sent with every request, when the server wants one.
	Key string
	// KeyHeader is the header that carries it (default X-API-Key).
	KeyHeader string
	// Client sends the requests (default http.DefaultClient).
	Client *http.Client
	// UserAgent identifies the caller to the server.
	UserAgent string
}

// Do sends the request and reads the whole answer.
func (c *HTTPCaller) Do(ctx context.Context, method, path string, body []byte) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	prepare(req, body, c.Key, c.KeyHeader, c.UserAgent)
	client := http.DefaultClient
	if c.Client != nil {
		client = c.Client
	}
	// The API does not redirect, and a redirect would carry the key to
	// whatever address it names: the answer is the redirect itself.
	noRedirects := *client
	noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noRedirects.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxResponseBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("the answer is larger than %d MiB", maxResponseBytes>>20)
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

// prepare sets the headers every request to the API carries.
func prepare(req *http.Request, body []byte, key, keyHeader, userAgent string) {
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if key != "" {
		if keyHeader == "" {
			keyHeader = "X-API-Key"
		}
		req.Header.Set(keyHeader, key)
	}
}

// HandlerCaller sends the requests straight to the HTTP handler of a server
// that runs inside this process, without a socket. The handler is only asked
// for when the first request arrives, which is how the browser stays
// unstarted until a tool is used.
type HandlerCaller struct {
	// Handler returns the handler of the server, starting it when needed. An
	// error is returned to every caller until it succeeds.
	Handler func(ctx context.Context) (http.Handler, error)
	// Key and KeyHeader are the credentials, as for HTTPCaller.
	Key       string
	KeyHeader string
	UserAgent string
}

// Do runs the request through the handler and returns what it wrote.
func (c *HandlerCaller) Do(ctx context.Context, method, path string, body []byte) (*Response, error) {
	handler, err := c.Handler(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// The process that started this one is the operator, as on the loopback
	// interface of a server without keys.
	req.RemoteAddr = "127.0.0.1:0"
	req.RequestURI = path
	prepare(req, body, c.Key, c.KeyHeader, c.UserAgent)
	w := &memoryWriter{header: http.Header{}}
	handler.ServeHTTP(w, req)
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.tooBig {
		return nil, fmt.Errorf("the answer is larger than %d MiB", maxResponseBytes>>20)
	}
	return &Response{Status: w.status, Header: w.header, Body: w.body.Bytes()}, nil
}

// memoryWriter is an http.ResponseWriter that keeps the answer in memory.
type memoryWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
	tooBig bool
}

func (m *memoryWriter) Header() http.Header { return m.header }

func (m *memoryWriter) WriteHeader(code int) {
	if m.status == 0 {
		m.status = code
	}
}

func (m *memoryWriter) Write(p []byte) (int, error) {
	if m.status == 0 {
		m.status = http.StatusOK
	}
	if m.body.Len()+len(p) > maxResponseBytes {
		m.tooBig = true
		return 0, errors.New("response too large")
	}
	return m.body.Write(p)
}

// Flush lets handlers that flush (the streaming ones, which the tools never
// call) run.
func (m *memoryWriter) Flush() {}
