package scripts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStore(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("title.js", "// The document title\ndocument.title")
	write("sum.js", "/* Adds two numbers */\n(a, b) => a + b")
	write("ready.js", "function () { return document.readyState === 'complete' }")
	write("notes.txt", "ignored")
	write(".hidden.js", "ignored")
	st, err := New(dir, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if st.Count() != 3 {
		t.Fatalf("count %d", st.Count())
	}
	list := st.List()
	if list[0].ID != "ready" || list[1].ID != "sum" || list[2].ID != "title" {
		t.Fatalf("order: %v", list)
	}
	if list[1].Description != "Adds two numbers" || !list[1].Function || list[2].Description != "The document title" || list[2].Function || !list[0].Function {
		t.Fatalf("metadata: %+v", list)
	}
	if list[2].Source() != "" {
		t.Fatal("list leaks sources")
	}
	sc, err := st.Get("title")
	if err != nil || sc.Source() != "document.title" || len(sc.SHA256) != 64 {
		t.Fatalf("get: %+v %v", sc, err)
	}
	if _, err := st.Get("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// Reload picks up changes and refuses bad files.
	write("extra.js", "1 + 1")
	if err := st.Reload(); err != nil || st.Count() != 4 {
		t.Fatalf("reload: %v %d", err, st.Count())
	}
	write("bad id!.js", "1")
	if err := st.Reload(); err == nil || !strings.Contains(err.Error(), "not a valid script id") {
		t.Fatalf("bad id: %v", err)
	}
	if st.Count() != 4 {
		t.Fatal("a failed reload replaced the scripts")
	}
	_ = os.Remove(filepath.Join(dir, "bad id!.js"))
	write("big.js", strings.Repeat("x", 2000))
	small, _ := New("", 0)
	if small.Count() != 0 || small.Reload() != nil {
		t.Fatal("empty store")
	}
	if _, err := New(dir, 1000); err == nil || !strings.Contains(err.Error(), "maxScriptLength") {
		t.Fatalf("size limit: %v", err)
	}
	if _, err := New(filepath.Join(dir, "nope"), 0); err == nil {
		t.Fatal("missing directory accepted")
	}
}

func TestLooksLikeFunction(t *testing.T) {
	yes := []string{"function () {}", "async function f() {}", "() => 1", "(a, b) => a", "x => x", "async (a) => a", "async x => x"}
	no := []string{"document.title", "1 + 1", "(1 + 2) * 3", "const a = 1; a", "window.x ? 1 : 2"}
	for _, s := range yes {
		if !LooksLikeFunction(s) {
			t.Errorf("%q should be a function", s)
		}
	}
	for _, s := range no {
		if LooksLikeFunction(s) {
			t.Errorf("%q should not be a function", s)
		}
	}
}

// TestCheck reports what a reload would do without doing it.
func TestCheck(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.js", "1")
	st, err := New(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	write("b.js", "2")
	if n, err := st.Check(100); err != nil || n != 2 || st.Count() != 1 {
		t.Fatalf("check: %d %v, registered %d", n, err, st.Count())
	}
	write("c.js", strings.Repeat("x", 200))
	if _, err := st.Check(100); err == nil || !strings.Contains(err.Error(), "maxScriptLength") {
		t.Fatalf("size limit: %v", err)
	}
	if n, err := st.Check(0); err != nil || n != 3 {
		t.Fatalf("no size limit: %d %v", n, err)
	}
	if st.Count() != 1 {
		t.Fatal("check changed the store")
	}
	none, _ := New("", 0)
	if n, err := none.Check(10); err != nil || n != 0 {
		t.Fatalf("no directory: %d %v", n, err)
	}
	if st.MaxSize() != 100 {
		t.Fatalf("MaxSize %d", st.MaxSize())
	}
}
