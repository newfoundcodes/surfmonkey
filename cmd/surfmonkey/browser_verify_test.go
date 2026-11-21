package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/newfoundcodes/surfmonkey/internal/bundled"
)

// `browser verify` prints the hashes that a release publishes, so that the
// archive inside a binary can be compared with the release notes.
func TestBrowserVerifyReportsTheArchiveHashes(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := cmdBrowser([]string{"verify", "--json", "--browser.bundle-dir", dir}, &stdout, &stderr)
	var got map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("verify --json is not JSON: %v\n%s", err, stdout.String())
	}

	if !bundled.Available() {
		// A slim build has no archive and so no hashes to report.
		if code != 0 || got["archive"] != "not embedded" {
			t.Fatalf("slim build: exit %d, %v", code, got)
		}
		if _, ok := got["archiveSha256"]; ok {
			t.Errorf("a slim build reported an archive hash: %v", got)
		}
		return
	}

	m, err := bundled.Get()
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || got["archive"] != "ok" {
		t.Fatalf("exit %d, %v, stderr %s", code, got, stderr.String())
	}
	if got["archiveSha256"] != m.ArchiveSHA {
		t.Errorf("archiveSha256 %v, the manifest says %s", got["archiveSha256"], m.ArchiveSHA)
	}
	if m.SourceSHA256 != "" && got["sourceSha256"] != m.SourceSHA256 {
		t.Errorf("sourceSha256 %v, the manifest says %s", got["sourceSha256"], m.SourceSHA256)
	}

	// The text form lists the same values, one per line, for people and for
	// the install scripts that print it.
	stdout.Reset()
	if code := cmdBrowser([]string{"verify", "--browser.bundle-dir", dir}, &stdout, &stderr); code != 0 {
		t.Fatalf("verify exit %d: %s", code, stderr.String())
	}
	text := stdout.String()
	for _, want := range []string{`(?m)^archive\s+ok$`, `(?m)^archiveSha256 ` + m.ArchiveSHA + `$`} {
		if !regexp.MustCompile(want).MatchString(text) {
			t.Errorf("text output lacks %s:\n%s", want, text)
		}
	}
}
