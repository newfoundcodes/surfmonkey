package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func planOf(versions ...Version) Plan { return Plan{Versions: versions, Key: "k"} }

var (
	v1 = Version{ID: "v1", Tag: "v1.4.2", SHA: "a", Path: "/v1/"}
	v2 = Version{ID: "v2", Tag: "v2.0.1", SHA: "b", Path: "/v2/"}
)

// snapshots makes the folder of builds that the plan names, each marked with its id.
func snapshots(t *testing.T, plan Plan) string {
	t.Helper()
	dir := t.TempDir()
	for _, v := range plan.Versions {
		for name, content := range map[string]string{
			"index.html":               "<html>home " + v.ID + "</html>",
			"404.html":                 "<html>404 " + v.ID + "</html>",
			"guides/pdf/index.html":    "<html>pdf " + v.ID + "</html>",
			"es/guides/pdf/index.html": "<html>pdf es " + v.ID + "</html>",
			"openapi.json":             `{"v":"` + v.ID + `"}`,
		} {
			writeTree(t, filepath.Join(dir, v.ID), map[string]string{name: content})
		}
	}
	return dir
}

func read(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAssembleWritesTheRootEachVersionTheManifestAndLatest(t *testing.T) {
	plan := planOf(v2, v1)
	root, snaps, out := build(t, "dev"), snapshots(t, plan), filepath.Join(t.TempDir(), "site")
	m, err := Assemble(AssembleOptions{Root: root, Snapshots: snaps, Plan: plan, Out: out, SiteURL: "https://docs.example.com/"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Latest != "v2" || len(m.Versions) != 3 {
		t.Fatalf("manifest %+v", m)
	}
	// The root is the development documentation, with everything of it, dotfiles too.
	for _, name := range []string{"index.html", "guides/pdf/index.html", "_astro/app.js", ".well-known/security.txt", "pagefind/pagefind.js", "404.html"} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(name))); err != nil {
			t.Errorf("the root has lost %s: %v", name, err)
		}
	}
	if got := read(t, out, "index.html"); !strings.Contains(got, "home dev") {
		t.Errorf("the root is %q", got)
	}
	// Each version is its own folder, from its own build.
	for _, v := range plan.Versions {
		if got := read(t, out, v.ID, "guides", "pdf", "index.html"); !strings.Contains(got, "pdf "+v.ID) {
			t.Errorf("%s has %q", v.ID, got)
		}
	}
	// versions.json is what the pages read.
	var onDisk Manifest
	if err := json.Unmarshal([]byte(read(t, out, "versions.json")), &onDisk); err != nil {
		t.Fatal(err)
	}
	want := []Entry{{ID: "next", Kind: "development", Path: "/"}, {ID: "v2", Kind: "release", Path: "/v2/", Release: "2.0.1"}, {ID: "v1", Kind: "release", Path: "/v1/", Release: "1.4.2"}}
	if onDisk.Schema != 1 || onDisk.Latest != "v2" || len(onDisk.Versions) != 3 {
		t.Fatalf("versions.json is %+v", onDisk)
	}
	for i, e := range want {
		if onDisk.Versions[i] != e {
			t.Errorf("version %d is %+v, want %+v", i, onDisk.Versions[i], e)
		}
	}
	// /latest/ goes to the newest release, page for page, in every language.
	for rel, target := range map[string]string{
		"index.html":               "/v2/",
		"guides/pdf/index.html":    "/v2/guides/pdf/",
		"es/guides/pdf/index.html": "/v2/es/guides/pdf/",
	} {
		page := read(t, out, "latest", filepath.FromSlash(rel))
		for _, must := range []string{`<meta http-equiv="refresh" content="0; url=` + target + `">`, `<link rel="canonical" href="https://docs.example.com` + target + `">`, `location.replace("` + target + `" + location.search + location.hash)`, `<meta name="robots" content="noindex">`} {
			if !strings.Contains(page, must) {
				t.Errorf("latest/%s lacks %s:\n%s", rel, must, page)
			}
		}
	}
	// The page that says a page is not there, and what is not a page, are not sent anywhere.
	for _, name := range []string{"404.html", "openapi.json"} {
		if _, err := os.Stat(filepath.Join(out, "latest", name)); err == nil {
			t.Errorf("latest/%s was written", name)
		}
	}
	if problems := Check(out); len(problems) > 0 {
		t.Errorf("the site that it wrote does not pass its own check: %v", problems)
	}
}

func TestAssembleUnderABasePath(t *testing.T) {
	plan := planOf(v1)
	out := filepath.Join(t.TempDir(), "site")
	if _, err := Assemble(AssembleOptions{Root: build(t, "dev"), Snapshots: snapshots(t, plan), Plan: plan, Out: out, SiteURL: "https://user.github.io", Base: "/surfmonkey/"}); err != nil {
		t.Fatal(err)
	}
	page := read(t, out, "latest", "guides", "pdf", "index.html")
	for _, must := range []string{`url=/surfmonkey/v1/guides/pdf/"`, `href="https://user.github.io/surfmonkey/v1/guides/pdf/"`, `location.replace("/surfmonkey/v1/guides/pdf/"`} {
		if !strings.Contains(page, must) {
			t.Errorf("the page lacks %s:\n%s", must, page)
		}
	}
}

func TestAssembleWithNoReleaseIsTheRootAndAManifestOfOneVersion(t *testing.T) {
	out := filepath.Join(t.TempDir(), "site")
	m, err := Assemble(AssembleOptions{Root: build(t, "dev"), Plan: planOf(), Out: out})
	if err != nil {
		t.Fatal(err)
	}
	if m.Latest != "" || len(m.Versions) != 1 || m.Versions[0].ID != "next" {
		t.Fatalf("manifest %+v", m)
	}
	if strings.Contains(read(t, out, "versions.json"), "latest") {
		t.Errorf("versions.json names a latest: %s", read(t, out, "versions.json"))
	}
	if _, err := os.Stat(filepath.Join(out, "latest")); err == nil {
		t.Error("there is a /latest/ and nothing for it to go to")
	}
	if problems := Check(out); len(problems) > 0 {
		t.Errorf("%v", problems)
	}
}

func TestAssembleRefusesWhatWouldMakeAWrongSite(t *testing.T) {
	plan := planOf(v1)
	out := func() string { return filepath.Join(t.TempDir(), "site") }
	cases := []struct {
		name string
		mod  func(t *testing.T) AssembleOptions
		want string
	}{
		{"no root or no output", func(t *testing.T) AssembleOptions { return AssembleOptions{} }, "are needed"},
		{"a root that is not a build", func(t *testing.T) AssembleOptions {
			return AssembleOptions{Root: t.TempDir(), Plan: planOf(), Out: out()}
		}, "has no index.html"},
		{"versions and no folder of builds", func(t *testing.T) AssembleOptions {
			return AssembleOptions{Root: build(t, "dev"), Plan: plan, Out: out()}
		}, "folder of their builds"},
		{"a version that was not built", func(t *testing.T) AssembleOptions {
			return AssembleOptions{Root: build(t, "dev"), Snapshots: t.TempDir(), Plan: plan, Out: out()}
		}, "there is no build of v1 (v1.4.2)"},
		{"an id that is a path", func(t *testing.T) AssembleOptions {
			bad := planOf(Version{ID: "../x", Tag: "v1.0.0", Path: "/v1/"})
			return AssembleOptions{Root: build(t, "dev"), Snapshots: t.TempDir(), Plan: bad, Out: out()}
		}, "is not the id of a version"},
		{"the same id twice", func(t *testing.T) AssembleOptions {
			twice := planOf(v1, v1)
			return AssembleOptions{Root: build(t, "dev"), Snapshots: snapshots(t, plan), Plan: twice, Out: out()}
		}, "twice"},
		{"a root that has the folder of a version", func(t *testing.T) AssembleOptions {
			root := build(t, "dev")
			writeTree(t, root, map[string]string{"v1/index.html": "x"})
			return AssembleOptions{Root: root, Snapshots: snapshots(t, plan), Plan: plan, Out: out()}
		}, "has a v1 of its own"},
		{"a root that has a versions.json", func(t *testing.T) AssembleOptions {
			root := build(t, "dev")
			writeTree(t, root, map[string]string{"versions.json": "{}"})
			return AssembleOptions{Root: root, Plan: planOf(), Out: out()}
		}, "has a versions.json of its own"},
		{"a root that has a latest", func(t *testing.T) AssembleOptions {
			root := build(t, "dev")
			writeTree(t, root, map[string]string{"latest/index.html": "x"})
			return AssembleOptions{Root: root, Plan: planOf(), Out: out()}
		}, "has a latest of its own"},
		{"an output that is not empty", func(t *testing.T) AssembleOptions {
			full := writeTree(t, t.TempDir(), map[string]string{"old.html": "x"})
			return AssembleOptions{Root: build(t, "dev"), Plan: planOf(), Out: full}
		}, "is not empty"},
		{"an output inside the root", func(t *testing.T) AssembleOptions {
			root := build(t, "dev")
			return AssembleOptions{Root: root, Plan: planOf(), Out: filepath.Join(root, "site")}
		}, "copy into itself"},
		{"an output inside the folder of builds", func(t *testing.T) AssembleOptions {
			snaps := snapshots(t, plan)
			return AssembleOptions{Root: build(t, "dev"), Snapshots: snaps, Plan: plan, Out: filepath.Join(snaps, "out")}
		}, "copy into itself"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := tc.mod(t)
			_, err := Assemble(o)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
			if o.Out != "" && !strings.HasPrefix(o.Out, o.Root) {
				if entries, err := os.ReadDir(o.Out); err == nil && len(entries) > 0 && tc.name != "an output that is not empty" {
					t.Errorf("something was written to %s before the problem was found", o.Out)
				}
			}
		})
	}
}

func TestAssembleDoesNotFollowALinkOutOfABuild(t *testing.T) {
	root := build(t, "dev")
	if err := os.Symlink("/etc", filepath.Join(root, "etc")); err != nil {
		t.Skip("links cannot be made here: " + err.Error())
	}
	_, err := Assemble(AssembleOptions{Root: root, Plan: planOf(), Out: filepath.Join(t.TempDir(), "site")})
	if err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Fatalf("got %v", err)
	}
}

func TestCopyKeepsTheModeOfAFile(t *testing.T) {
	root := build(t, "dev")
	script := filepath.Join(root, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "site")
	if _, err := Assemble(AssembleOptions{Root: root, Plan: planOf(), Out: out}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(out, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 && filepath.Separator == '/' {
		t.Errorf("the mode of run.sh is %v", info.Mode())
	}
}

func TestPageURL(t *testing.T) {
	for rel, want := range map[string]string{
		"index.html":            "/",
		"guides/pdf/index.html": "/guides/pdf/",
		"es/index.html":         "/es/",
		"offline.html":          "/offline.html",
		"a/b/c.html":            "/a/b/c.html",
	} {
		if got := pageURL(rel); got != want {
			t.Errorf("pageURL(%q) = %q, want %q", rel, got, want)
		}
	}
}

func TestARedirectPageEscapesWhatItWritesIntoMarkupAndScript(t *testing.T) {
	page := string(redirectPage(`/v1/a"b<c>/`, `https://x.test/v1/a"b<c>/`))
	if strings.Contains(page, `a"b<c>`) {
		t.Fatalf("an address went into the page as it is:\n%s", page)
	}
	for _, must := range []string{`a&#34;b&lt;c&gt;`, `\u003c`} {
		if !strings.Contains(page, must) {
			t.Errorf("the page lacks %q:\n%s", must, page)
		}
	}
}
