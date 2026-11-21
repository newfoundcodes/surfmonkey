package urlpolicy

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	out := make([]net.IPAddr, 0, len(ips))
	for _, ip := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
	}
	return out, nil
}

func newPolicy(t *testing.T, mutate func(*config.URLPolicyConfig)) *Policy {
	t.Helper()
	cfg := config.Default().Security.URLPolicy
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg).WithResolver(fakeResolver{
		"example.com":   {"93.184.216.34"},
		"internal.corp": {"10.0.0.5"},
		"mixed.corp":    {"93.184.216.34", "192.168.1.1"},
		"v6.example":    {"2606:4700::1"},
		"v6local":       {"fd00::1"},
		"meta":          {"169.254.169.254"},
		"nat64":         {"64:ff9b::a00:1"},
	})
}

func TestDefaultPolicy(t *testing.T) {
	p := newPolicy(t, nil)
	ctx := context.Background()
	allowed := []string{"https://example.com/", "http://example.com:8080/path?q=1", "https://v6.example/", "about:blank", "HTTPS://EXAMPLE.COM"}
	for _, u := range allowed {
		if err := p.Check(ctx, u); err != nil {
			t.Errorf("%s should be allowed: %v", u, err)
		}
	}
	denied := map[string]string{
		"http://internal.corp/":         "private",
		"http://mixed.corp/":            "private",
		"http://localhost:8080/":        "localhost",
		"http://127.0.0.1/":             "loopback",
		"http://[::1]/":                 "loopback",
		"http://meta/latest":            "link-local",
		"http://v6local/":               "private",
		"http://nat64/":                 "nat64",
		"http://10.1.2.3/":              "private",
		"http://0.0.0.0/":               "unspecified",
		"http://100.64.1.1/":            "shared-address-space",
		"file:///etc/passwd":            "file: urls are disabled",
		"data:text/html,hi":             "data: urls are disabled",
		"javascript:alert(1)":           "not allowed",
		"ftp://example.com/":            "not allowed",
		"example.com":                   "no scheme",
		"http://":                       "no host",
		"http://user:pass@example.com/": "credentials",
		"about:config":                  "about:",
		"http://nonexistent.invalid/":   "resolved",
		"chrome://settings":             "not allowed",
	}
	for u, want := range denied {
		err := p.Check(ctx, u)
		if err == nil {
			t.Errorf("%s should be denied", u)
			continue
		}
		if !errors.Is(err, ErrDenied) {
			t.Errorf("%s: error should wrap ErrDenied", u)
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected reason containing %q, got %v", u, want, err)
		}
	}
}

func TestAllowLocalhost(t *testing.T) {
	p := newPolicy(t, func(c *config.URLPolicyConfig) { c.AllowLocalhost = true })
	for _, u := range []string{"http://localhost:3000/", "http://127.0.0.1:9876/"} {
		if err := p.Check(context.Background(), u); err != nil {
			t.Errorf("%s should be allowed: %v", u, err)
		}
	}
	if err := p.Check(context.Background(), "http://10.0.0.1/"); err == nil {
		t.Error("private network must still be blocked")
	}
}

func TestHostLists(t *testing.T) {
	p := newPolicy(t, func(c *config.URLPolicyConfig) {
		c.AllowedHosts = []string{"*.example.com", "trusted.org"}
		c.DeniedHosts = []string{"evil.example.com"}
		c.BlockPrivateNetworks = false
	})
	ctx := context.Background()
	cases := map[string]bool{
		"https://example.com/":      true,
		"https://www.example.com/":  true,
		"https://trusted.org/":      true,
		"https://evil.example.com/": false,
		"https://other.org/":        false,
	}
	for u, ok := range cases {
		err := p.Check(ctx, u)
		if ok && err != nil {
			t.Errorf("%s should be allowed: %v", u, err)
		}
		if !ok && err == nil {
			t.Errorf("%s should be denied", u)
		}
	}
}

func TestSchemesAndFileData(t *testing.T) {
	p := newPolicy(t, func(c *config.URLPolicyConfig) {
		c.AllowFileURLs = true
		c.AllowDataURLs = true
		c.AllowedSchemes = []string{"http", "https", "file", "data"}
	})
	for _, u := range []string{"file:///tmp/x.html", "data:text/html,<h1>hi</h1>"} {
		if err := p.Check(context.Background(), u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestMaxURLLength(t *testing.T) {
	p := newPolicy(t, func(c *config.URLPolicyConfig) { c.MaxURLLength = 30 })
	if err := p.Check(context.Background(), "https://example.com/"+strings.Repeat("a", 40)); err == nil {
		t.Fatal("long url should be denied")
	}
}

func TestHostMatch(t *testing.T) {
	cases := []struct {
		pattern, host string
		want          bool
	}{
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "example.com", true},
		{"*.example.com", "aexample.com", false},
		{"example.com", "example.com", true},
		{"*", "anything", true},
		{"10.0.0.0/8", "10.1.2.3", true},
		{"10.0.0.0/8", "11.1.2.3", false},
		{"", "x", false},
	}
	for _, c := range cases {
		if got := hostMatch(c.pattern, c.host); got != c.want {
			t.Errorf("hostMatch(%q,%q)=%v want %v", c.pattern, c.host, got, c.want)
		}
	}
}

func TestCheckCallback(t *testing.T) {
	p := newPolicy(t, nil)
	if err := p.CheckCallback(context.Background(), "https://hooks.example.com/x", []string{"*.example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := p.CheckCallback(context.Background(), "https://evil.org/x", []string{"*.example.com"}); err == nil {
		t.Fatal("callback host not in list must fail")
	}
	if err := p.CheckCallback(context.Background(), "http://internal.corp/", nil); err == nil {
		t.Fatal("private callback must fail under the url policy")
	}
}

func TestResolveCache(t *testing.T) {
	calls := 0
	p := New(config.Default().Security.URLPolicy)
	p.resolver = resolverFunc(func(ctx context.Context, host string) ([]net.IPAddr, error) {
		calls++
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	})
	for i := 0; i < 3; i++ {
		if err := p.Check(context.Background(), "https://cached.example/"); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("expected one DNS lookup, got %d", calls)
	}
}

type resolverFunc func(ctx context.Context, host string) ([]net.IPAddr, error)

func (f resolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

func TestPrivateReason(t *testing.T) {
	cases := map[string]string{
		"8.8.8.8":         "",
		"192.168.0.1":     "private",
		"172.16.5.5":      "private",
		"127.0.0.1":       "loopback",
		"169.254.1.1":     "link-local",
		"224.0.0.1":       "link-local",
		"239.1.1.1":       "multicast",
		"240.0.0.1":       "reserved",
		"198.18.0.1":      "benchmarking",
		"192.0.0.1":       "ietf-protocol",
		"2001:db8::1":     "documentation",
		"fe80::1":         "link-local",
		"fc00::1":         "private",
		"::1":             "loopback",
		"2606:4700::1111": "",
	}
	for ip, want := range cases {
		if got := privateReason(net.ParseIP(ip)); got != want {
			t.Errorf("privateReason(%s)=%q want %q", ip, got, want)
		}
	}
}

// TestUpdate swaps the configuration while checks keep running.
func TestUpdate(t *testing.T) {
	p := newPolicy(t, nil)
	ctx := context.Background()
	if err := p.Check(ctx, "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	if err := p.Check(ctx, "https://internal.corp/"); err == nil {
		t.Fatal("a private host passed the default policy")
	}
	cfg := p.Config()
	cfg.AllowedHosts = []string{"*.corp"}
	cfg.BlockPrivateNetworks = false
	p.Update(cfg)
	if err := p.Check(ctx, "https://internal.corp/"); err != nil {
		t.Fatalf("update did not apply: %v", err)
	}
	if err := p.Check(ctx, "https://example.com/"); err == nil {
		t.Fatal("a host outside the new allow-list passed")
	}
	if got := p.Config().AllowedHosts; len(got) != 1 || got[0] != "*.corp" {
		t.Fatalf("Config() = %v", got)
	}
	// Concurrent checks and updates are race free (run with -race).
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			c := p.Config()
			c.MaxURLLength = 100 + i
			p.Update(c)
		}
	}()
	for i := 0; i < 200; i++ {
		_ = p.Check(ctx, "https://internal.corp/")
	}
	<-done
}
