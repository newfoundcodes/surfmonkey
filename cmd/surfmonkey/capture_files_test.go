package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shot and pdf open the file whose path they are given, whatever is in its
// name: a space, a # and a % are no part of the address of a page.
func TestShotAndPDFOpenFilesWhateverTheirName(t *testing.T) {
	requireBrowser(t)
	dir := t.TempDir()
	page := filepath.Join(dir, "a b#c%d.html")
	if err := os.WriteFile(page, []byte(`<h1 style="font-size:60px">odd name</h1>`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command, out, magic string
	}{
		{"shot", filepath.Join(dir, "shot.png"), "\x89PNG"},
		{"pdf", filepath.Join(dir, "page.pdf"), "%PDF"},
	} {
		var stdout, stderr strings.Builder
		if code := run([]string{tc.command, page, "-o", tc.out, "--browser.no-sandbox=true"}, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit = %d\n%s", tc.command, code, withoutBrowserNotices(stderr.String()))
		}
		data, err := os.ReadFile(tc.out)
		if err != nil || !strings.HasPrefix(string(data), tc.magic) {
			t.Errorf("%s: %q is not what was asked for (%v)", tc.command, tc.out, err)
		}
	}
}
