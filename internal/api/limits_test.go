package api

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// TestRequestLimits covers the request-shape limits: header bytes (Go's
// server), header count (the middleware) and the body size, each refused
// before a handler runs.
func TestRequestLimits(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) {
		c.Server.MaxHeaderBytes = 4096
		c.Server.MaxHeaderCount = 12
	})
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.Config.MaxHeaderBytes = srv.cfg.Server.MaxHeaderBytes
	ts.Start()
	defer ts.Close()

	// Too many header fields: 431 from the middleware with a problem body.
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/capabilities", nil)
	for i := 0; i < 20; i++ {
		req.Header.Add("X-Many", fmt.Sprint(i))
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 431 || !strings.Contains(string(body), `"code":"headers_too_large"`) {
		t.Fatalf("header count: %d %s", resp.StatusCode, body)
	}
	// Headers over the byte limit: Go's server answers 431 by itself.
	req, _ = http.NewRequest("GET", ts.URL+"/api/v1/capabilities", nil)
	req.Header.Set("X-Big", strings.Repeat("a", 16384))
	resp, err = ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 431 {
		t.Fatalf("header bytes: %d", resp.StatusCode)
	}
	// A request within both limits works.
	req, _ = http.NewRequest("GET", ts.URL+"/api/v1/capabilities", nil)
	for i := 0; i < 5; i++ {
		req.Header.Add("X-Few", fmt.Sprint(i))
	}
	resp, err = ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("normal request: %d", resp.StatusCode)
	}
	lim := do(t, srv.Handler(), "GET", "/api/v1/limits", "", nil)
	if !strings.Contains(lim.Body.String(), `"maxHeaderBytes":4096`) || !strings.Contains(lim.Body.String(), `"maxHeaderCount":12`) || !strings.Contains(lim.Body.String(), `"maxUploadFiles":50`) {
		t.Fatalf("limits response: %s", lim.Body.String())
	}
}

// TestStreamWriteDeadline connects to the events stream and stops reading:
// the server must give up on the stalled client within the stream write
// timeout instead of keeping the connection open indefinitely.
func TestStreamWriteDeadline(t *testing.T) {
	h := startAPIWith(t, func(c *config.Config) {
		c.Server.StreamWriteTimeout = config.Duration(2 * time.Second)
	})
	out := h.json("POST", "/api/v1/sessions", map[string]any{"url": h.site}, 201)
	sid := out["session"].(map[string]any)["id"].(string)
	pid := out["page"].(map[string]any)["id"].(string)

	// A raw connection that never reads after the request is sent.
	addr := strings.TrimPrefix(h.base, "http://")
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /api/v1/sessions/%s/pages/%s/events HTTP/1.1\r\nHost: %s\r\nAccept: text/event-stream\r\n\r\n", sid, pid, addr)
	// Read the status line to be sure the stream started, then stall.
	br := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	line, err := br.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "HTTP/1.1 200") {
		t.Fatalf("stream did not start: %q %v", line, err)
	}
	// Generate traffic the server must write while nothing is read: console
	// messages fill the kernel buffers quickly with large payloads.
	deadline := time.Now().Add(40 * time.Second)
	closed := false
	for time.Now().Before(deadline) {
		h.json("POST", "/api/v1/sessions/"+sid+"/pages/"+pid+"/evaluate", map[string]any{"expression": "for (let i = 0; i < 200; i++) console.log('x'.repeat(4096)); 1"}, 200)
		// Once the server dropped the stalled client, its half of the
		// connection is closed and a write from our side fails.
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		if _, err := conn.Write([]byte("\r\n")); err != nil {
			closed = true
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !closed {
		t.Fatal("the stalled events client was not disconnected")
	}
}

// A script that has more steps than the limit is refused before it runs. The body of the refusal is the result of a
// script, as the document says of a script that fails, and its list of step results is empty and not null.
func TestAPIAScriptOverTheStepLimitAnswersWithAnEmptyListOfResults(t *testing.T) {
	h := startAPI(t)
	created := h.json("POST", "/api/v1/sessions", map[string]any{}, 201)
	sid := created["session"].(map[string]any)["id"].(string)
	pid := h.json("POST", "/api/v1/sessions/"+sid+"/pages", map[string]any{}, 201)["page"].(map[string]any)["id"].(string)
	steps := make([]map[string]any, h.srv.limits().MaxActionsPerRequest+1)
	for i := range steps {
		steps[i] = map[string]any{"type": "wait", "ms": 1}
	}
	got := h.json("POST", "/api/v1/sessions/"+sid+"/pages/"+pid+"/actions", map[string]any{"steps": steps}, 400)
	list, ok := got["steps"].([]any)
	if !ok || len(list) != 0 || got["ok"] != false {
		t.Fatalf("the body of the refusal: %v", got)
	}
}
