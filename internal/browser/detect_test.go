package browser

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestNoBrowserHintPerPlatform(t *testing.T) {
	cases := []struct {
		goos, goarch string
		want         []string
		reject       []string
	}{
		{"linux", "amd64", []string{"embedded browser", "use a release build"}, []string{"pkg"}},
		{"darwin", "arm64", []string{"use a release build"}, []string{"pkg"}},
		{"freebsd", "amd64", []string{"no build for freebsd/amd64", "`pkg install chromium`", "/usr/local/bin/chrome", "browser.path"}, []string{"use a release build"}},
		{"freebsd", "arm64", []string{"no build for freebsd/arm64", "`pkg install chromium`"}, []string{"use a release build"}},
		{"openbsd", "amd64", []string{"no build for openbsd/amd64", "`pkg_add chromium`", "/usr/local/bin/chrome"}, []string{"use a release build", "pkg install"}},
		{"netbsd", "amd64", []string{"no build for netbsd/amd64", "install Chromium", "browser.path"}, []string{"use a release build", "`pkg"}},
		// Chrome for Testing has no 32-bit Linux build either.
		{"linux", "386", []string{"no build for linux/386"}, []string{"use a release build"}},
	}
	for _, c := range cases {
		got := noBrowserHint(c.goos, c.goarch)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s/%s: %q does not mention %q", c.goos, c.goarch, got, w)
			}
		}
		for _, r := range c.reject {
			if strings.Contains(got, r) {
				t.Errorf("%s/%s: %q must not mention %q", c.goos, c.goarch, got, r)
			}
		}
	}
}

func TestStartHintForAMissingBrowserIsTheOneOfThisPlatform(t *testing.T) {
	want := noBrowserHint(runtime.GOOS, runtime.GOARCH)
	if got := StartHint(ErrBrowserNotFound); got != want {
		t.Fatalf("StartHint(ErrBrowserNotFound) = %q, want the hint of %s/%s: %q", got, runtime.GOOS, runtime.GOARCH, want)
	}
	if got := StartHint(fmt.Errorf("resolve browser: %w", ErrBrowserNotFound)); got != want {
		t.Fatalf("a wrapped error gets %q, want %q", got, want)
	}
}
