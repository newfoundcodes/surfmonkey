package main

import (
	"os"
	"path/filepath"
	"testing"
)

// writeTree writes files, named by their path under dir, and returns dir.
func writeTree(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// build is the pages that a build of the site has, with a marker of whose build it is.
func build(t *testing.T, marker string) string {
	t.Helper()
	return writeTree(t, t.TempDir(), map[string]string{
		"index.html":               "<html>home " + marker + "</html>",
		"404.html":                 "<html>not found " + marker + "</html>",
		"guides/pdf/index.html":    "<html>pdf " + marker + "</html>",
		"es/guides/pdf/index.html": "<html>pdf es " + marker + "</html>",
		"_astro/app.js":            "console.log('" + marker + "')",
		".well-known/security.txt": "Contact: " + marker,
		"openapi.json":             `{"marker":"` + marker + `"}`,
		"pagefind/pagefind.js":     "// " + marker,
	})
}
