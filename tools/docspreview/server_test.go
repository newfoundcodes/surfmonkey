package main

import (
	"context"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/urlpolicy"
)

// server.yaml is what lets a server open the site of a pull request, which can say anything, and reach nothing else. It is read
// by the real configuration loader, which refuses a key that does not exist, and judged by the real URL policy.
func TestTheServerOfThePreviewReachesNothingButTheSite(t *testing.T) {
	cfg := config.Default()
	if err := config.LoadFile(cfg, "server.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("the server listens on %q, and not on the loopback alone", cfg.Server.Host)
	}
	if !cfg.Browser.NoSandbox {
		t.Error("the browser asks for a sandbox that the runners do not give it")
	}
	policy := urlpolicy.New(cfg.Security.URLPolicy)
	ctx := context.Background()
	for _, url := range []string{"http://127.0.0.1:4321/", "http://127.0.0.1:4321/guides/sessions/", "http://localhost:4321/api/overview/", "http://127.0.0.1:1/x.css"} {
		if err := policy.Check(ctx, url); err != nil {
			t.Errorf("the site is refused at %s: %v", url, err)
		}
	}
	for url, why := range map[string]string{
		"https://example.com/":                            "the internet",
		"http://169.254.169.254/latest/meta-data/":        "the metadata service of a cloud",
		"http://10.0.0.5/":                                "a private network",
		"http://192.168.1.1/":                             "a private network",
		"http://[::1]:4321/":                              "a host that is not in the list",
		"http://127.0.0.1.example.com/":                   "a name that begins like the address",
		"http://user:secret@127.0.0.1:4321/":              "credentials in the address",
		"file:///etc/passwd":                              "a file",
		"ftp://127.0.0.1/":                                "another protocol",
		"http://metadata.google.internal/computeMetadata": "a name of a cloud",
	} {
		if err := policy.Check(ctx, url); err == nil {
			t.Errorf("%s is allowed, and it is %s", url, why)
		}
	}
}
