package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// site assembles a site of the development documentation and the versions of the plan, which passes the check.
func site(t *testing.T, plan Plan) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "site")
	if _, err := Assemble(AssembleOptions{Root: build(t, "dev"), Snapshots: snapshots(t, plan), Plan: plan, Out: out}); err != nil {
		t.Fatal(err)
	}
	if problems := Check(out); len(problems) > 0 {
		t.Fatalf("the site is wrong to begin with: %v", problems)
	}
	return out
}

func TestCheckFindsWhatIsWrongWithASite(t *testing.T) {
	plan := planOf(v2, v1)
	cases := []struct {
		name string
		mod  func(out string) error
		want string
	}{
		{"no manifest", func(out string) error { return os.Remove(filepath.Join(out, "versions.json")) }, "versions.json is missing"},
		{"a manifest that is not JSON", func(out string) error { return os.WriteFile(filepath.Join(out, "versions.json"), []byte("{"), 0o644) }, "not JSON of a manifest"},
		{"a schema the pages do not read", func(out string) error {
			return os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":2,"versions":[]}`), 0o644)
		}, "has schema 2"},
		{"no home page", func(out string) error { return os.Remove(filepath.Join(out, "index.html")) }, "no index.html"},
		{"a version that is listed and is not there", func(out string) error { return os.RemoveAll(filepath.Join(out, "v1")) }, "v1 is listed and has no v1/index.html"},
		{"no /latest/", func(out string) error { return os.RemoveAll(filepath.Join(out, "latest")) }, "no /latest/index.html"},
		{"a /latest/ that goes elsewhere", func(out string) error {
			return os.WriteFile(filepath.Join(out, "latest", "index.html"), []byte("<html>/v1/</html>"), 0o644)
		}, "does not go to /v2/"},
		{"a latest that is not the newest release", func(out string) error {
			return os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":1,"latest":"v1","versions":[{"id":"next","kind":"development","path":"/"},{"id":"v2","kind":"release","path":"/v2/","release":"2.0.1"},{"id":"v1","kind":"release","path":"/v1/","release":"1.4.2"}]}`), 0o644)
		}, `latest is "v1", and the newest release is v2`},
		{"a version listed twice", func(out string) error {
			return os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":1,"latest":"v2","versions":[{"id":"next","kind":"development","path":"/"},{"id":"v2","kind":"release","path":"/v2/","release":"2.0.1"},{"id":"v2","kind":"release","path":"/v2/","release":"2.0.1"}]}`), 0o644)
		}, "v2 is listed twice"},
		{"a release at the wrong address, with no name for its release and an id that is no id", func(out string) error {
			return os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":1,"latest":"v2","versions":[{"id":"next","kind":"development","path":"/"},{"id":"v2","kind":"release","path":"/two/"},{"id":"x","kind":"release","path":"/x/","release":"1"}]}`), 0o644)
		}, "v2 is at"},
		{"the first version is not the development documentation", func(out string) error {
			return os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":1,"latest":"v2","versions":[{"id":"v2","kind":"release","path":"/v2/","release":"2"}]}`), 0o644)
		}, "first version is not the development documentation"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := site(t, plan)
			if err := tc.mod(out); err != nil {
				t.Fatal(err)
			}
			problems := strings.Join(Check(out), "\n")
			if !strings.Contains(problems, tc.want) {
				t.Fatalf("the problems were\n%s\nwant one with %q", problems, tc.want)
			}
		})
	}
}

func TestCheckFindsAMismatchBetweenLatestAndTheReleases(t *testing.T) {
	out := site(t, planOf())
	if err := os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":1,"latest":"v1","versions":[{"id":"next","kind":"development","path":"/"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(Check(out), "\n"); !strings.Contains(got, "latest is v1 and there is no release") {
		t.Fatalf("got %s", got)
	}
	if err := os.WriteFile(filepath.Join(out, "versions.json"), []byte(`{"schema":1,"versions":[{"id":"next","kind":"development","path":"/"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTree(t, out, map[string]string{"latest/index.html": "x"})
	if got := strings.Join(Check(out), "\n"); !strings.Contains(got, "a /latest/ and no release") {
		t.Fatalf("got %s", got)
	}
}
