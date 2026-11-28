package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// AssembleOptions are what Assemble needs.
type AssembleOptions struct {
	// Root is the build of the development documentation, which is the root of the published site.
	Root string
	// Snapshots is a folder with the build of each planned version in a folder of its id (v1/).
	Snapshots string
	Plan      Plan
	// Out is the folder that the site is written to; it has to be new, or empty.
	Out string
	// SiteURL is the origin of the site, such as https://surfmonkey.newfoundcodes.com (no path: that is Base), which the canonical
	// links of /latest/ use.
	SiteURL string
	// Base is the path that the whole site is served under: empty at the root of a domain, /surfmonkey for a project site.
	Base string
}

// idPattern is what the id of a version looks like. The plan is a file, and an id is a folder name, so it is held to this.
var idPattern = regexp.MustCompile(`^v[0-9]+$`)

// Assemble puts the site together: the development documentation at the root, the documentation of each release in a folder of
// its id, versions.json, and a page under /latest/ for every page of the newest release that goes to it. It returns the
// manifest that it wrote.
func Assemble(o AssembleOptions) (Manifest, error) {
	if err := o.validate(); err != nil {
		return Manifest{}, err
	}
	if err := copyTree(o.Root, o.Out); err != nil {
		return Manifest{}, err
	}
	for _, v := range o.Plan.Versions {
		if err := copyTree(filepath.Join(o.Snapshots, v.ID), filepath.Join(o.Out, v.ID)); err != nil {
			return Manifest{}, err
		}
	}
	manifest := NewManifest(o.Plan)
	data, err := manifest.JSON()
	if err != nil {
		return Manifest{}, err
	}
	if err := os.WriteFile(filepath.Join(o.Out, "versions.json"), data, 0o644); err != nil {
		return Manifest{}, err
	}
	if manifest.Latest != "" {
		if err := writeLatest(o.Out, manifest.Latest, o.SiteURL, o.Base); err != nil {
			return Manifest{}, err
		}
	}
	return manifest, nil
}

func (o AssembleOptions) validate() error {
	if o.Root == "" || o.Out == "" {
		return errors.New("the root build and the output folder are needed")
	}
	if !isFile(filepath.Join(o.Root, "index.html")) {
		return fmt.Errorf("%s is not a build of the site: it has no index.html", o.Root)
	}
	if len(o.Plan.Versions) > 0 && o.Snapshots == "" {
		return errors.New("the plan has versions, so the folder of their builds is needed")
	}
	seen := map[string]bool{}
	for _, v := range o.Plan.Versions {
		if !idPattern.MatchString(v.ID) {
			return fmt.Errorf("%q is not the id of a version (v1, v2, …)", v.ID)
		}
		if seen[v.ID] {
			return fmt.Errorf("the plan has %s twice", v.ID)
		}
		seen[v.ID] = true
		if !isFile(filepath.Join(o.Snapshots, v.ID, "index.html")) {
			return fmt.Errorf("there is no build of %s (%s): %s has no index.html", v.ID, v.Tag, filepath.Join(o.Snapshots, v.ID))
		}
		if exists(filepath.Join(o.Root, v.ID)) {
			return fmt.Errorf("the development documentation has a %s of its own, which the documentation of %s would replace", v.ID, v.ID)
		}
	}
	for _, name := range []string{"versions.json", "latest"} {
		if exists(filepath.Join(o.Root, name)) {
			return fmt.Errorf("the development documentation has a %s of its own, which this tool writes", name)
		}
	}
	if entries, err := os.ReadDir(o.Out); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", o.Out)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, in := range append([]string{o.Root}, o.Snapshots) {
		if in != "" && within(o.Out, in) {
			return fmt.Errorf("%s is inside %s, which it would copy into itself", o.Out, in)
		}
	}
	return nil
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// within reports whether child is parent or inside it.
func within(child, parent string) bool {
	c, err1 := filepath.Abs(child)
	p, err2 := filepath.Abs(parent)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(p, c)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// copyTree copies the files of src into dst, with their modes. A build has no links, and one is refused rather than followed
// out of the build.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a link, which a build of the site does not have", p)
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a file", p)
		}
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// pageURL is the address of a page of a build, from the file that it is: x/y/index.html is /x/y/, and index.html is /.
func pageURL(rel string) string {
	if path.Base(rel) != "index.html" {
		return "/" + rel
	}
	dir := path.Dir(rel)
	if dir == "." {
		return "/"
	}
	return "/" + dir + "/"
}

// writeLatest writes, for every page of the version id, a page under /latest/ at the same place that goes to it, so that an
// address that was written down as /latest/guides/pdf/ still works, with the language and the page that it names.
func writeLatest(out, id, siteURL, base string) error {
	src := filepath.Join(out, id)
	base = strings.TrimRight(base, "/")
	siteURL = strings.TrimRight(siteURL, "/")
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".html") {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "404.html" {
			return nil
		}
		target := base + "/" + id + pageURL(rel)
		dst := filepath.Join(out, "latest", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, redirectPage(target, siteURL+target), 0o644)
	})
}

// redirectPage is a page that sends the reader to target: by the page itself when there is script (which keeps the query and the
// fragment), and by a refresh when there is none. It is for readers and not for search engines, which are told where the page
// really is.
func redirectPage(target, canonical string) []byte {
	js, _ := json.Marshal(target)
	script := strings.ReplaceAll(string(js), "<", `<`)
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<title>Redirecting to the latest documentation</title>\n")
	b.WriteString("<meta name=\"robots\" content=\"noindex\">\n")
	fmt.Fprintf(&b, "<link rel=\"canonical\" href=\"%s\">\n", html.EscapeString(canonical))
	fmt.Fprintf(&b, "<meta http-equiv=\"refresh\" content=\"0; url=%s\">\n", html.EscapeString(target))
	fmt.Fprintf(&b, "<script>location.replace(%s + location.search + location.hash);</script>\n", script)
	b.WriteString("</head>\n<body>\n")
	fmt.Fprintf(&b, "<p>The latest documentation of this page is at <a href=\"%s\">%s</a>.</p>\n", html.EscapeString(target), html.EscapeString(target))
	b.WriteString("</body>\n</html>\n")
	return []byte(b.String())
}
