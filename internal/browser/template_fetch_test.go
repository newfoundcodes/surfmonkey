package browser

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// The header and footer templates of a PDF are fetched by the server, not by the page, so the interception of the
// browser never sees the request. What the policy decides about the URL of the template has to hold for every
// hop that the fetch follows, and for the address that it connects to.

// The policy of a server is the one of urlpolicy, and it is what opens the connection of a template: a policy that
// stops offering it would leave the fetch with the connection of the default transport and no test would say so.
var _ interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
} = (*urlpolicy.Policy)(nil)

// listedPolicy refuses the hosts it lists (host and port) and remembers every URL it was asked about.
type listedPolicy struct {
	mu      sync.Mutex
	refused map[string]bool
	asked   []string
}

func (l *listedPolicy) Check(_ context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, raw)
	if l.refused[u.Host] {
		return &urlpolicy.DeniedError{URL: raw, Reason: "host resolves to private address 10.0.0.1", Kind: "private_network"}
	}
	return nil
}

func hostOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}

// A server that counts what it was asked for and answers with a template.
func counting(body string) (*httptest.Server, *atomic.Int64) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	return srv, &hits
}

func redirectingTo(target string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	}))
}

func templatePage(policy URLPolicy, session *Session) *Page {
	return &Page{engine: &Engine{policy: policy}, session: session}
}

func TestATemplateThatRedirectsToARefusedHostIsNotFetched(t *testing.T) {
	secret, secretHits := counting("<b>the metadata of the cloud</b>")
	defer secret.Close()
	front := redirectingTo(secret.URL + "/latest/meta-data/")
	defer front.Close()
	policy := &listedPolicy{refused: map[string]bool{hostOf(t, secret): true}}

	body, err := templatePage(policy, nil).fetchTemplate(context.Background(), front.URL+"/header.html")

	var denied *urlpolicy.DeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("the redirect to a refused host was not refused: body %q, error %v", body, err)
	}
	if secretHits.Load() != 0 {
		t.Fatalf("the refused host was asked %d times", secretHits.Load())
	}
	if body != "" {
		t.Fatalf("the template carries %q", body)
	}
}

func TestATemplateThatRedirectsToAnAllowedHostIsFetchedAfterTheCheckOfEveryHop(t *testing.T) {
	cdn, cdnHits := counting("<span>from the cdn</span>")
	defer cdn.Close()
	front := redirectingTo(cdn.URL + "/header.html")
	defer front.Close()
	policy := &listedPolicy{}

	body, err := templatePage(policy, nil).fetchTemplate(context.Background(), front.URL+"/header.html")
	if err != nil {
		t.Fatal(err)
	}
	if body != "<span>from the cdn</span>" || cdnHits.Load() != 1 {
		t.Fatalf("body %q after %d requests", body, cdnHits.Load())
	}
	if len(policy.asked) != 2 || !strings.HasPrefix(policy.asked[1], cdn.URL) {
		t.Fatalf("the policy was asked about %v, want the first URL and the one it redirects to", policy.asked)
	}
}

func TestATemplateThatRedirectsInACircleStops(t *testing.T) {
	var hits atomic.Int64
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()

	_, err := templatePage(&listedPolicy{}, nil).fetchTemplate(context.Background(), srv.URL+"/header.html")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeNavigationFailed {
		t.Fatalf("a circle of redirects ended in %v", err)
	}
	if hits.Load() > 6 {
		t.Fatalf("followed %d redirects", hits.Load())
	}
}

func TestATemplateFollowsTheHostListOfTheSession(t *testing.T) {
	tpl, hits := counting("<b>x</b>")
	defer tpl.Close()
	session := &Session{Options: SessionOptions{AllowedHosts: [][]string{{"assets.example.com"}}}}
	page := templatePage(&listedPolicy{}, session)
	session.engine = page.engine

	_, err := page.fetchTemplate(context.Background(), tpl.URL+"/header.html")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeURLDenied {
		t.Fatalf("a host outside the list of the session was fetched: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("it was asked %d times", hits.Load())
	}
}

func TestAHostOfTheListOfTheSessionThatRedirectsOutsideItIsNotFollowed(t *testing.T) {
	outside, hits := counting("<b>x</b>")
	defer outside.Close()
	// The list names 127.0.0.1, and the redirect goes to the same server under another name.
	front := redirectingTo(strings.Replace(outside.URL, "127.0.0.1", "localhost", 1) + "/header.html")
	defer front.Close()
	session := &Session{Options: SessionOptions{AllowedHosts: [][]string{{"127.0.0.1"}}}}
	page := templatePage(&listedPolicy{}, session)
	session.engine = page.engine

	_, err := page.fetchTemplate(context.Background(), front.URL+"/header.html")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeURLDenied {
		t.Fatalf("the redirect left the list of the session and was followed: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("the host outside the list was asked %d times", hits.Load())
	}
}

// The connection of a template that is fetched is made by the policy when it offers to, so that a name that moved
// between the check and the connection is judged again.
type dialingPolicy struct {
	listedPolicy
	dialled []string
}

func (d *dialingPolicy) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.dialled = append(d.dialled, addr)
	d.mu.Unlock()
	return nil, &urlpolicy.DeniedError{URL: addr, Reason: "host resolves to link-local address 169.254.169.254", Kind: "private_network"}
}

func TestATemplateConnectsThroughThePolicyWhenItOffersToDial(t *testing.T) {
	tpl, hits := counting("<b>x</b>")
	defer tpl.Close()
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("NO_PROXY", "")
	policy := &dialingPolicy{}

	_, err := templatePage(policy, nil).fetchTemplate(context.Background(), tpl.URL+"/header.html")

	var denied *urlpolicy.DeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("a connection that the policy refused ended in %v", err)
	}
	if len(policy.dialled) != 1 || policy.dialled[0] != hostOf(t, tpl) {
		t.Fatalf("connected through %v, want %s", policy.dialled, hostOf(t, tpl))
	}
	if hits.Load() != 0 {
		t.Fatalf("the server was asked %d times", hits.Load())
	}
}

func TestATemplateThatTakesTooLongIsAnUpstreamFailure(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_, err := templatePage(&listedPolicy{}, nil).fetchTemplate(ctx, slow.URL+"/header.html")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeNavigationFailed {
		t.Fatalf("a template that never answers ended in %v", err)
	}
}

// The header and the footer of a PDF, and the PDFs of a batch, come from one host. Each fetch used to build a
// transport of its own and close it, so every template paid for a connection and its handshake. They share the
// connections of the engine now, and an answer that is an error is read too, so that it does not take the
// connection with it.
func TestTemplatesFromOneHostShareAConnection(t *testing.T) {
	var opened atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing.html" {
			http.Error(w, "no such template: "+strings.Repeat("x", 500), http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte("<b>from " + r.URL.Path + "</b>"))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	page := templatePage(&listedPolicy{}, nil)

	for _, path := range []string{"/header.html", "/footer.html", "/missing.html", "/header.html", "/footer.html"} {
		body, err := page.fetchTemplate(context.Background(), srv.URL+path)
		var e *Error
		switch {
		case path == "/missing.html" && (!errors.As(err, &e) || e.Code != CodeHTTPError):
			t.Fatalf("%s: a missing template ended in %v", path, err)
		case path != "/missing.html" && (err != nil || body != "<b>from "+path+"</b>"):
			t.Fatalf("%s: body %q, error %v", path, body, err)
		}
	}

	if got := opened.Load(); got != 1 {
		t.Fatalf("5 templates opened %d connections, want 1", got)
	}
	if st := page.engine.Outbound().Stats(); st.Requests != 5 || st.Dials != 1 {
		t.Fatalf("the pool counted %+v, want 5 requests and 1 connection", st)
	}
}

func TestStoppingTheEngineClosesTheConnectionsItKept(t *testing.T) {
	var closed atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<b>x</b>")) }))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	page := templatePage(&listedPolicy{}, nil)
	if _, err := page.fetchTemplate(context.Background(), srv.URL+"/header.html"); err != nil {
		t.Fatal(err)
	}
	if closed.Load() != 0 {
		t.Fatal("the connection was closed after the fetch: it is not kept")
	}

	if err := page.engine.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for closed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if closed.Load() != 1 {
		t.Fatalf("%d connections closed after Stop, want the one that was kept", closed.Load())
	}
}

// The engine opens the guarded connections through the policy when the policy can, and the pool does not, when it
// cannot: the checks of the URL are all that a policy without a dial has.
func TestTheOutboundPoolIsGuardedByAPolicyThatCanDial(t *testing.T) {
	srv, _ := counting("<b>x</b>")
	defer srv.Close()
	policy := &dialingPolicy{}
	engine := &Engine{policy: policy}
	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)

	_, err := (&http.Client{Transport: engine.Outbound().Guarded()}).Do(req)

	var denied *urlpolicy.DeniedError
	if !errors.As(err, &denied) || len(policy.dialled) != 1 {
		t.Fatalf("a policy that can dial was not asked: %v, dialled %v", err, policy.dialled)
	}
	// A policy that cannot dial leaves the pool without a guard, and the request goes through.
	plain := &Engine{policy: &listedPolicy{}}
	resp, err := (&http.Client{Transport: plain.Outbound().Guarded()}).Do(req)
	if err != nil {
		t.Fatalf("a pool without a guard refused: %v", err)
	}
	_ = resp.Body.Close()
}
