// Package outbound holds the connections that the server opens by itself: the webhooks that report a job and the
// templates that the header and the footer of a PDF are made of. The browser opens its own, and its interception
// judges them. These never pass there, so the connection is where they are judged.
//
// Each template fetch used to build a transport of its own and close it when it was done, and the webhooks used the
// default transport with a response that nobody read, which a connection does not survive, so that every one of
// them paid for a new connection and a new handshake. A Pool is what both use now: connections that are kept for
// the next request, HTTP/2 where the other side speaks it, and limits on how many are kept and for how long.
//
// A pool has two lanes. The guarded lane opens every connection through the guard that the pool was made with (the
// URL policy), and the guard judges the address that the connection goes to, so a name that moved after its URL was
// checked is judged again, and a connection that is used a second time is one that was judged when it was opened.
// The open lane is for what the operator chose: a webhook host that jobs.allowedCallbacks lists, which may well be
// on a private network, and a request that goes through the proxy of the environment, where the proxy resolves the
// names and the guard has nothing to judge.
package outbound

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

// Dial opens a connection. The DialContext of urlpolicy.Policy has this shape.
type Dial func(ctx context.Context, network, addr string) (net.Conn, error)

// Limits bound what a pool keeps. A field that is zero takes its value from DefaultLimits.
type Limits struct {
	// MaxIdle is how many idle connections the pool keeps in all.
	MaxIdle int
	// MaxIdlePerHost is how many idle connections it keeps to one host. HTTP/1.1 carries one request at a time on a
	// connection, and the default of the standard library is two, which is less than the workers that deliver
	// webhooks to one receiver at the same time. An HTTP/2 connection carries many requests and needs one.
	MaxIdlePerHost int
	// IdleTimeout is how long a connection that nobody uses is kept. It is shorter than the 60 seconds after which
	// load balancers close theirs, so the pool is the one that closes a connection, and never finds it closed at the
	// moment that it sends on it.
	IdleTimeout time.Duration
	// DialTimeout bounds opening a connection, and TLSTimeout the handshake that follows.
	DialTimeout time.Duration
	TLSTimeout  time.Duration
	// HeaderBytes bounds the headers of a response.
	HeaderBytes int64
	// PingAfter is how long an HTTP/2 connection may be silent before the pool asks whether the other side is still
	// there, and drops the connection when it does not answer. Without it a connection that a firewall forgot holds
	// its requests until their own timeout.
	PingAfter time.Duration
}

// DefaultLimits are the limits of a pool that was given none.
func DefaultLimits() Limits {
	return Limits{
		MaxIdle:        64,
		MaxIdlePerHost: 16,
		IdleTimeout:    45 * time.Second,
		DialTimeout:    10 * time.Second,
		TLSTimeout:     10 * time.Second,
		HeaderBytes:    256 << 10,
		PingAfter:      30 * time.Second,
	}
}

func (l Limits) filled() Limits {
	d := DefaultLimits()
	if l.MaxIdle <= 0 {
		l.MaxIdle = d.MaxIdle
	}
	if l.MaxIdlePerHost <= 0 {
		l.MaxIdlePerHost = d.MaxIdlePerHost
	}
	if l.IdleTimeout <= 0 {
		l.IdleTimeout = d.IdleTimeout
	}
	if l.DialTimeout <= 0 {
		l.DialTimeout = d.DialTimeout
	}
	if l.TLSTimeout <= 0 {
		l.TLSTimeout = d.TLSTimeout
	}
	if l.HeaderBytes <= 0 {
		l.HeaderBytes = d.HeaderBytes
	}
	if l.PingAfter <= 0 {
		l.PingAfter = d.PingAfter
	}
	return l
}

// Options make a pool.
type Options struct {
	Limits Limits
	// Guard opens the connections of the guarded lane. Without one the guarded lane is the open one.
	Guard Dial
	// TLS is the client configuration of every connection. Without one the servers are checked against the
	// certificates of the system.
	TLS *tls.Config
}

// Stats count what a pool did since it was made.
type Stats struct {
	// Requests were sent, Dials connections were opened for them (a request that found a connection ready costs none),
	// and Resets is how many times the guarded lane started over.
	Requests int64
	Dials    int64
	Resets   int64
}

// Pool is the set of connections of the server.
type Pool struct {
	limits Limits
	tls    *tls.Config
	// proxy is the proxy of the environment; tests replace it.
	proxy func(*http.Request) (*url.URL, error)

	open    *lane
	guarded *lane // nil when the pool has no guard

	requests atomic.Int64
	dials    atomic.Int64
	resets   atomic.Int64
}

// New makes a pool.
func New(opts Options) *Pool {
	p := &Pool{limits: opts.Limits.filled(), tls: opts.TLS, proxy: http.ProxyFromEnvironment}
	p.open = &lane{pool: p, proxied: true}
	p.open.cur.Store(p.open.fresh())
	if opts.Guard != nil {
		p.guarded = &lane{pool: p, dial: opts.Guard}
		p.guarded.cur.Store(p.guarded.fresh())
	}
	return p
}

// Open is for the hosts that the operator chose and for nothing that a caller names: the connection goes where the
// name leads, and the proxy of the environment is used when there is one.
func (p *Pool) Open() http.RoundTripper { return p.open }

// Guarded is for what a caller names. Every connection is opened through the guard, which judges its address,
// except where the proxy of the environment applies to the request: the proxy resolves the names, a connection to
// it says nothing about the address of the host, and the request is sent over the open lane.
func (p *Pool) Guarded() http.RoundTripper { return route{p} }

// Reset ends the use of every connection that the guard opened: the next request opens its own, and the ones that
// exist finish what they are doing and close when they have been idle for the idle timeout. It is for the moment
// that the rules of the guard change, so that a connection that was judged under the old rules is not trusted under
// the new ones.
func (p *Pool) Reset() {
	if p.guarded == nil {
		return
	}
	p.guarded.cur.Swap(p.guarded.fresh()).CloseIdleConnections()
	p.resets.Add(1)
}

// CloseIdleConnections closes the connections that nobody is using, in both lanes.
func (p *Pool) CloseIdleConnections() {
	p.open.CloseIdleConnections()
	if p.guarded != nil {
		p.guarded.CloseIdleConnections()
	}
}

// Stats returns the counters of the pool.
func (p *Pool) Stats() Stats {
	return Stats{Requests: p.requests.Load(), Dials: p.dials.Load(), Resets: p.resets.Load()}
}

// viaProxy reports whether the proxy of the environment applies to a request. A proxy that cannot be worked out is
// taken as one: the transport reports the error when it tries to use it.
func (p *Pool) viaProxy(req *http.Request) bool {
	u, err := p.proxy(req)
	return err != nil || u != nil
}

// route is the round tripper of the guarded lane.
type route struct{ p *Pool }

func (r route) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.p.guarded != nil && !r.p.viaProxy(req) {
		return r.p.guarded.RoundTrip(req)
	}
	return r.p.open.RoundTrip(req)
}

func (r route) CloseIdleConnections() { r.p.CloseIdleConnections() }

// lane is a transport that the pool replaces when it starts over.
type lane struct {
	pool    *Pool
	dial    Dial // nil: the standard one
	proxied bool // the proxy of the environment applies
	cur     atomic.Pointer[http.Transport]
}

func (l *lane) fresh() *http.Transport {
	p := l.pool
	std := &net.Dialer{Timeout: p.limits.DialTimeout, KeepAlive: 30 * time.Second}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	t := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			p.dials.Add(1)
			if l.dial != nil {
				return l.dial(ctx, network, addr)
			}
			return std.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout:    p.limits.TLSTimeout,
		MaxIdleConns:           p.limits.MaxIdle,
		MaxIdleConnsPerHost:    p.limits.MaxIdlePerHost,
		IdleConnTimeout:        p.limits.IdleTimeout,
		MaxResponseHeaderBytes: p.limits.HeaderBytes,
		ExpectContinueTimeout:  time.Second,
		Protocols:              protocols,
		HTTP2:                  &http.HTTP2Config{SendPingTimeout: p.limits.PingAfter, PingTimeout: 15 * time.Second},
	}
	if p.tls != nil {
		t.TLSClientConfig = p.tls.Clone()
	}
	if l.proxied {
		// Read at the moment of the request, so that a test can replace it.
		t.Proxy = func(req *http.Request) (*url.URL, error) { return p.proxy(req) }
	}
	return t
}

// RoundTrip sends a request over the connections of the lane.
func (l *lane) RoundTrip(req *http.Request) (*http.Response, error) {
	l.pool.requests.Add(1)
	return l.cur.Load().RoundTrip(req)
}

// CloseIdleConnections closes the connections that nobody is using.
func (l *lane) CloseIdleConnections() { l.cur.Load().CloseIdleConnections() }

// drainBytes is how much of a response that nobody reads is read, so that the connection can serve another request.
const drainBytes = 64 << 10

// Discard reads what is left of a response body, up to 64 KiB, and closes it. A connection goes back to the pool
// only when its response was read to the end: a body that is closed unread takes the connection with it, and the
// answer of a webhook receiver is a few bytes or none. A body that is longer than that is not worth the wait.
func Discard(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, drainBytes))
	_ = body.Close()
}
