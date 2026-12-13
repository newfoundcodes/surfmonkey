package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Surfmonkey is a program, and its Go packages are not an API: record 0006 keeps every one of them under
// internal/. A directory outside it may hold programs, tests of what it deploys or packages, and the
// documentation of a directory that has tests only (a doc.go that declares nothing).
func TestNoGoPackageIsMeantToBeImported(t *testing.T) {
	root := filepath.Join("..", "..")
	var checked int
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", "dist", "vendor":
				return filepath.SkipDir
			}
			// Under internal/ nobody else can import it, at any depth; examples are not Go.
			if rel == "internal" || strings.HasSuffix(rel, "/internal") || strings.HasPrefix(rel, "docs/") && strings.Contains(rel, "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, 0)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			return nil
		}
		checked++
		if f.Name.Name != "main" && len(f.Decls) > 0 {
			t.Errorf("%s declares package %s outside internal/: move it under internal/, or make it a program (record 0006)", rel, f.Name.Name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("only %d files were looked at", checked)
	}
	if _, err := os.Stat(filepath.Join(root, "pkg")); err == nil {
		t.Error("there is a pkg/ directory: record 0006 says there is none")
	}
}
