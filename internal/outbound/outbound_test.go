package outbound

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// connections counts what a server sees of the connections that reach it.
type connections struct {
	opened, closed atomic.Int64
}

func (c *connections) track(_ net.Conn, state http.ConnState) {
	switch state {
	case http.StateNew:
		c.opened.Add(1)
	case http.StateClosed, http.StateHijacked:
		c.closed.Add(1)
	}
}

// server starts a server that answers every request with body and counts its connections.
func server(t *testing.T, body string) (*httptest.Server, *connections) {
	t.Helper()
	c := &connections{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, body)
	}))
	srv.Config.ConnState = c.track
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, c
}

// secure starts a TLS server that speaks HTTP/2 and returns the client configuration that trusts it.
func secure(t *testing.T, h http.Handler) (*httptest.Server, *connections, *tls.Config) {
	t.Helper()
	c := &connections{}
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.Config.ConnState = c.track
	srv.StartTLS()
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return srv, c, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
}

func send(rt http.RoundTripper, target string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(`{"a":1}`))
	if err != nil {
		return nil, err
	}
	return (&http.Client{Transport: rt, Timeout: 10 * time.Second}).Do(req)
}

func post(t *testing.T, rt http.RoundTripper, target string) *http.Response {
	t.Helper()
	resp, err := send(rt, target)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func plain(ctx context.Context, network, addr string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
}

// eventually waits for a condition that a connection takes a moment to reach.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s did not happen", what)
}

func TestRequestsOneAfterTheOtherShareAConnection(t *testing.T) {
	srv, conns := server(t, "ok")
	pool := New(Options{})

	for range 12 {
		Discard(post(t, pool.Open(), srv.URL).Body)
	}

	if got := conns.opened.Load(); got != 1 {
		t.Fatalf("12 requests opened %d connections, want 1", got)
	}
	if st := pool.Stats(); st.Requests != 12 || st.Dials != 1 {
		t.Fatalf("stats %+v, want 12 requests and 1 dial", st)
	}
}

// The reason for Discard: a response that is closed unread leaves its connection behind.
func TestAResponseThatIsNotReadCostsItsConnection(t *testing.T) {
	srv, conns := server(t, strings.Repeat("x", 200))
	pool := New(Options{})

	for range 5 {
		_ = post(t, pool.Open(), srv.URL).Body.Close()
	}
	if got := conns.opened.Load(); got < 5 {
		t.Fatalf("5 responses closed unread opened %d connections; the assumption behind Discard is gone", got)
	}

	before := conns.opened.Load()
	for range 5 {
		Discard(post(t, pool.Open(), srv.URL).Body)
	}
	if got := conns.opened.Load() - before; got > 1 {
		t.Fatalf("5 responses that were drained opened %d connections, want at most 1", got)
	}
}

func TestDiscardReadsOnlyWhatIsSmall(t *testing.T) {
	body := &counted{Reader: bytes.NewReader(make([]byte, 10*drainBytes))}
	Discard(body)
	if !body.closed {
		t.Fatal("the body was not closed")
	}
	if body.read != drainBytes {
		t.Fatalf("read %d bytes of a body of %d, want %d", body.read, 10*drainBytes, drainBytes)
	}

	short := &counted{Reader: strings.NewReader("ok")}
	Discard(short)
	if !short.closed || short.read != 2 {
		t.Fatalf("a short body: closed %v, read %d", short.closed, short.read)
	}
}

type counted struct {
	io.Reader
	read   int
	closed bool
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read += n
	return n, err
}

func (c *counted) Close() error { c.closed = true; return nil }

// Several workers deliver to one receiver at the same time. The connections they used are kept for the next burst
// up to the limit; the transport of the standard library keeps two.
func TestIdleConnectionsAreKeptUpToTheLimit(t *testing.T) {
	const burst = 8
	for _, tc := range []struct {
		name     string
		perHost  int
		reopened int64 // connections that the second burst has to open
	}{
		{"the default keeps the connections of a burst", 0, 0},
		{"a limit of two keeps two", 2, burst - 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var arrived sync.WaitGroup
			conns := &connections{}
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Every request of a burst waits for the others, so each one holds a connection of its own.
				arrived.Done()
				arrived.Wait()
				_, _ = io.WriteString(w, "ok")
			}))
			srv.Config.ConnState = conns.track
			srv.Start()
			defer srv.Close()
			pool := New(Options{Limits: Limits{MaxIdlePerHost: tc.perHost}})

			burstOf := func() int64 {
				before := conns.opened.Load()
				arrived.Add(burst)
				var wg sync.WaitGroup
				for range burst {
					wg.Add(1)
					go func() {
						defer wg.Done()
						resp, err := send(pool.Open(), srv.URL)
						if err != nil {
							t.Error(err)
							return
						}
						Discard(resp.Body)
					}()
				}
				wg.Wait()
				return conns.opened.Load() - before
			}
			if got := burstOf(); got != burst {
				t.Fatalf("the first burst opened %d connections, want %d", got, burst)
			}
			if got := burstOf(); got != tc.reopened {
				t.Fatalf("the second burst opened %d connections, want %d", got, tc.reopened)
			}
		})
	}
}

func TestIdleConnectionsAreClosedAfterTheIdleTimeout(t *testing.T) {
	srv, conns := server(t, "ok")
	pool := New(Options{Limits: Limits{IdleTimeout: 60 * time.Millisecond}})

	Discard(post(t, pool.Open(), srv.URL).Body)
	eventually(t, "the idle connection closing", func() bool { return conns.closed.Load() == 1 })
	Discard(post(t, pool.Open(), srv.URL).Body)
	if got := conns.opened.Load(); got != 2 {
		t.Fatalf("%d connections opened, want a second one after the first was closed for being idle", got)
	}
}

func TestCloseIdleConnectionsClosesBothLanes(t *testing.T) {
	srv, conns := server(t, "ok")
	pool := New(Options{Guard: plain})

	Discard(post(t, pool.Open(), srv.URL).Body)
	Discard(post(t, pool.Guarded(), srv.URL).Body)
	if got := conns.opened.Load(); got != 2 {
		t.Fatalf("the two lanes opened %d connections, want 2 (a lane keeps its own)", got)
	}
	pool.CloseIdleConnections()
	eventually(t, "both connections closing", func() bool { return conns.closed.Load() == 2 })
}

func TestHTTP2IsUsedWhereTheServerSpeaksIt(t *testing.T) {
	srv, conns, cfg := secure(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, r.Proto)
	}))
	pool := New(Options{TLS: cfg, Guard: plain})

	for name, rt := range map[string]http.RoundTripper{"open": pool.Open(), "guarded": pool.Guarded()} {
		resp := post(t, rt, srv.URL)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.ProtoMajor != 2 || string(body) != "HTTP/2.0" {
			t.Fatalf("%s lane: response is %s and the server saw %q, want HTTP/2", name, resp.Proto, body)
		}
	}
	conns.opened.Store(0)

	// Many requests at once ride one connection (per lane).
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := send(pool.Open(), srv.URL)
			if err != nil {
				t.Error(err)
				return
			}
			Discard(resp.Body)
		}()
	}
	wg.Wait()
	if got := conns.opened.Load(); got != 0 {
		t.Fatalf("20 requests over HTTP/2 opened %d more connections, want none: the open lane already had one", got)
	}
	if st := pool.Stats(); st.Dials != 2 {
		t.Fatalf("%d dials for two lanes of HTTP/2, want 2", st.Dials)
	}
}

func TestHTTP1IsKeptForServersThatDoNotSpeakHTTP2(t *testing.T) {
	c := &connections{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Proto) }))
	srv.Config.ConnState = c.track
	srv.StartTLS()
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	pool := New(Options{TLS: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}})

	resp := post(t, pool.Open(), srv.URL)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.ProtoMajor != 1 || string(body) != "HTTP/1.1" {
		t.Fatalf("a server without HTTP/2 was spoken to as %s", resp.Proto)
	}
}

func TestTheGuardJudgesEveryConnectionItOpens(t *testing.T) {
	srv, conns := server(t, "ok")
	var mu sync.Mutex
	var asked []string
	refuse := errors.New("address refused")
	pool := New(Options{Guard: func(ctx context.Context, network, addr string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, addr)
		return nil, refuse
	}})

	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	_, err := (&http.Client{Transport: pool.Guarded()}).Do(req)

	if !errors.Is(err, refuse) {
		t.Fatalf("the refusal of the guard did not reach the caller: %v", err)
	}
	mu.Lock()
	got := append([]string(nil), asked...)
	mu.Unlock()
	if want := strings.TrimPrefix(srv.URL, "http://"); len(got) != 1 || got[0] != want {
		t.Fatalf("the guard was asked about %v, want %q", got, want)
	}
	if conns.opened.Load() != 0 {
		t.Fatal("a connection reached the server through a guard that refused it")
	}
	// The open lane is not behind the guard.
	Discard(post(t, pool.Open(), srv.URL).Body)
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 1 {
		t.Fatal("the open lane asked the guard")
	}
}

// A connection that the guard judged is used again, and the guard is not asked each time. When the rules change, the
// connection is not trusted any longer.
func TestResetEndsTheConnectionsThatWereJudgedByTheOldRules(t *testing.T) {
	srv, conns := server(t, "ok")
	var judged atomic.Int64
	pool := New(Options{Guard: func(ctx context.Context, network, addr string) (net.Conn, error) {
		judged.Add(1)
		return plain(ctx, network, addr)
	}})

	for range 3 {
		Discard(post(t, pool.Guarded(), srv.URL).Body)
	}
	if judged.Load() != 1 || conns.opened.Load() != 1 {
		t.Fatalf("3 requests: %d connections judged, %d opened, want 1 and 1", judged.Load(), conns.opened.Load())
	}

	pool.Reset()
	eventually(t, "the old connection closing", func() bool { return conns.closed.Load() == 1 })
	Discard(post(t, pool.Guarded(), srv.URL).Body)
	if judged.Load() != 2 || conns.opened.Load() != 2 {
		t.Fatalf("after a reset: %d connections judged, %d opened, want 2 and 2", judged.Load(), conns.opened.Load())
	}
	if st := pool.Stats(); st.Resets != 1 {
		t.Fatalf("resets %d, want 1", st.Resets)
	}
}

// A request that was on its way when the pool started over finishes, and its connection is not used by the next one.
func TestAResetDoesNotCutARequestThatIsInFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	c := &connections{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(started)
			<-release
		}
		_, _ = io.WriteString(w, "ok")
	}))
	srv.Config.ConnState = c.track
	srv.Start()
	defer srv.Close()
	pool := New(Options{Guard: plain})

	done := make(chan error, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/slow", nil)
		resp, err := (&http.Client{Transport: pool.Guarded()}).Do(req)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		done <- err
	}()
	<-started
	pool.Reset()
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("the request in flight failed: %v", err)
	}
	Discard(post(t, pool.Guarded(), srv.URL+"/fast").Body)
	if got := c.opened.Load(); got != 2 {
		t.Fatalf("%d connections, want 2: the request after the reset must not use the one from before it", got)
	}
}

func TestTheProxyOfTheEnvironmentTakesARequestOutOfTheGuard(t *testing.T) {
	var viaProxy atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		viaProxy.Add(1)
		_, _ = io.WriteString(w, "from the proxy: "+r.URL.String())
	}))
	defer proxy.Close()
	proxyURL, _ := url.Parse(proxy.URL)
	var judged atomic.Int64
	pool := New(Options{Guard: func(ctx context.Context, network, addr string) (net.Conn, error) {
		judged.Add(1)
		return plain(ctx, network, addr)
	}})
	pool.proxy = func(req *http.Request) (*url.URL, error) {
		if req.URL.Host == "far.example" {
			return proxyURL, nil
		}
		return nil, nil
	}

	resp := post(t, pool.Guarded(), "http://far.example/hook")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if viaProxy.Load() != 1 || !strings.Contains(string(body), "far.example/hook") {
		t.Fatalf("the request did not go through the proxy: %d, %q", viaProxy.Load(), body)
	}
	if judged.Load() != 0 {
		t.Fatal("the guard judged the connection to the proxy: it says nothing about the host that the request is for")
	}

	// A host that the proxy does not apply to stays behind the guard.
	srv, _ := server(t, "ok")
	Discard(post(t, pool.Guarded(), srv.URL).Body)
	if judged.Load() != 1 {
		t.Fatalf("the guard judged %d connections for a host without a proxy, want 1", judged.Load())
	}
}

func TestAPoolWithoutAGuardSendsEverythingOverTheOpenLane(t *testing.T) {
	srv, conns := server(t, "ok")
	pool := New(Options{})

	Discard(post(t, pool.Guarded(), srv.URL).Body)
	Discard(post(t, pool.Open(), srv.URL).Body)

	if conns.opened.Load() != 1 {
		t.Fatalf("%d connections, want the two lanes to be one", conns.opened.Load())
	}
	pool.Reset() // nothing to start over, and no panic
	if st := pool.Stats(); st.Resets != 0 {
		t.Fatalf("resets %d for a pool without a guard", st.Resets)
	}
}

func TestLimitsTakeTheirDefaultsAndKeepTheirOwnValues(t *testing.T) {
	pool := New(Options{Limits: Limits{MaxIdlePerHost: 3}})
	tr := pool.open.cur.Load()
	d := DefaultLimits()
	if tr.MaxIdleConnsPerHost != 3 {
		t.Fatalf("MaxIdleConnsPerHost %d, want the value given", tr.MaxIdleConnsPerHost)
	}
	if tr.MaxIdleConns != d.MaxIdle || tr.IdleConnTimeout != d.IdleTimeout || tr.TLSHandshakeTimeout != d.TLSTimeout || tr.MaxResponseHeaderBytes != d.HeaderBytes {
		t.Fatalf("defaults not applied: %+v", tr)
	}
	if tr.HTTP2 == nil || tr.HTTP2.SendPingTimeout != d.PingAfter {
		t.Fatalf("HTTP/2 health check not set: %+v", tr.HTTP2)
	}
	if tr.Protocols == nil || !tr.Protocols.HTTP2() || !tr.Protocols.HTTP1() {
		t.Fatalf("protocols %v, want HTTP/1.1 and HTTP/2", tr.Protocols)
	}
	if tr.Proxy == nil {
		t.Fatal("the open lane ignores the proxy of the environment")
	}
	if pool2 := New(Options{Guard: plain}); pool2.guarded.cur.Load().Proxy != nil {
		t.Fatal("the guarded lane has a proxy: the guard would judge the connection to it and not to the host")
	}
	if d.IdleTimeout >= 60*time.Second {
		t.Fatal("the idle timeout is not below the 60 seconds of the load balancers")
	}
}

func TestAHeaderLargerThanTheLimitIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Big", strings.Repeat("a", 8<<10))
	}))
	defer srv.Close()
	pool := New(Options{Limits: Limits{HeaderBytes: 2 << 10}})

	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	if resp, err := (&http.Client{Transport: pool.Open()}).Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("a response with headers beyond the limit was accepted")
	}
}
