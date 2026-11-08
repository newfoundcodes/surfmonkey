package urlpolicy

import (
	"context"
	"errors"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

func FuzzCheck(f *testing.F) {
	for _, s := range []string{"https://example.com/", "http://127.0.0.1/", "file:///etc/passwd", "javascript:alert(1)", "http://[::1]:80/", "http://10.0.0.1", "about:blank", "", "https://user:pw@host/", "http://%zz", "http://exa mple.com", "http://255.255.255.255/", "http://[fe80::1%25eth0]/"} {
		f.Add(s)
	}
	cfg := config.Default().Security.URLPolicy
	p := New(cfg).WithResolver(fakeResolver{"example.com": {"93.184.216.34"}})
	f.Fuzz(func(t *testing.T, raw string) {
		err := p.Check(context.Background(), raw)
		if err != nil && !errors.Is(err, ErrDenied) {
			t.Fatalf("errors must wrap ErrDenied: %v", err)
		}
	})
}

func FuzzHostMatch(f *testing.F) {
	f.Add("*.example.com", "a.example.com")
	f.Add("[", "x")
	f.Add("10.0.0.0/8", "10.1.1.1")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, pattern, host string) {
		_ = hostMatch(pattern, host)
	})
}
