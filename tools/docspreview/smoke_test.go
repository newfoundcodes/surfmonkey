package main

import (
	"encoding/json"
	"image"
	"image/color"
	_ "image/png" // the decoder of the screenshots
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func build(t *testing.T, out, pkg string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", out, pkg)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, output)
	}
}

func pixel(t *testing.T, file string, x, y int) color.RGBA {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
}

// The whole of the preview against a small site, with a real Surfmonkey server and a real Chrome: the script, the server and its
// configuration, the tool and the requests that it makes. DOCSPREVIEW_SMOKE=1 and SURFMONKEY_BROWSER_PATH make it run (the
// workflow docs-preview-test.yml does); SURFMONKEY is a server that is already built.
func TestAgainstARealServer(t *testing.T) {
	if os.Getenv("DOCSPREVIEW_SMOKE") == "" {
		t.Skip("set DOCSPREVIEW_SMOKE=1 and SURFMONKEY_BROWSER_PATH to render a small site with a real server and browser")
	}
	if runtime.GOOS != "linux" {
		t.Skip("the preview runs on Linux")
	}
	if os.Getenv("SURFMONKEY_BROWSER_PATH") == "" {
		t.Fatal("SURFMONKEY_BROWSER_PATH names the browser, and is not set")
	}
	for _, tool := range []string{"bash", "python3", "curl", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s is needed: %v", tool, err)
		}
	}
	dir := t.TempDir()
	server := os.Getenv("SURFMONKEY")
	if server == "" {
		server = filepath.Join(dir, "surfmonkey")
		build(t, server, "../../cmd/surfmonkey")
	}
	tool := filepath.Join(dir, "docspreview")
	build(t, tool, ".")

	pages := filepath.Join(dir, "pages.json")
	if err := os.WriteFile(pages, []byte(`{"pages": ["/", "/guides/short/", "/guides/tall/"], "more": 0}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	cmd := exec.Command("bash", "run.sh", "testdata/site", pages, out)
	cmd.Env = append(os.Environ(), "SURFMONKEY="+server, "DOCSPREVIEW="+tool, "DOCSPREVIEW_STRICT=1", "DOCSPREVIEW_PORT="+freePort(t), "DOCSPREVIEW_SITE_PORT="+freePort(t))
	if output, err := cmd.CombinedOutput(); err != nil {
		logs, _ := os.ReadFile(filepath.Join(out, "server.log"))
		t.Fatalf("run.sh: %v\n%s\nthe log of the server:\n%s", err, output, logs)
	}

	data, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Pages) != 3 || m.rendered() != 6 {
		t.Fatalf("%d pages and %d views: %s", len(m.Pages), m.rendered(), data)
	}
	for _, name := range []string{"index.html", "server.log", "site.log"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Error(err)
		}
	}
	file := func(page Page, view string) (Shot, string) {
		for _, s := range page.Shots {
			if s.Name == view {
				return s, filepath.Join(out, s.File)
			}
		}
		t.Fatalf("%s has no %s view", page.Path, view)
		return Shot{}, ""
	}

	// The theme of a view is the one that was asked for, and the diagram was drawn before the shot: a page that starts dark is
	// light in the desktop view, and the diagram that a script draws 1.5 s after the page has loaded is red, and not yellow.
	front := m.Pages[0]
	desktop, desktopFile := file(front, "desktop")
	phone, phoneFile := file(front, "mobile")
	if desktop.Width != 1280 || phone.Width != 390 || desktop.Cut != 0 || phone.Cut != 0 {
		t.Errorf("the size of the front page: %+v, %+v", desktop, phone)
	}
	if c := pixel(t, desktopFile, 5, 5); c.R < 0xf0 || c.G < 0xf0 || c.B < 0xf0 {
		t.Errorf("the desktop view is not light: %v", c)
	}
	if c := pixel(t, phoneFile, 5, 5); c.R > 0x30 || c.G > 0x30 || c.B > 0x30 {
		t.Errorf("the phone view is not dark: %v", c)
	}
	for _, f := range []string{desktopFile, phoneFile} {
		if c := pixel(t, f, 10, 100); c.R < 0xb0 || c.G > 0x30 || c.B > 0x30 {
			t.Errorf("%s: the diagram was not drawn when the shot was taken: %v", filepath.Base(f), c)
		}
	}

	// A page of 20000 px cannot be one image: it is cut to its top, and says so.
	short, tall := m.Pages[1], m.Pages[2]
	for _, view := range []string{"desktop", "mobile"} {
		if s, _ := file(short, view); s.Cut != 0 || s.Height >= 2000 {
			t.Errorf("the short page, %s: %+v", view, s)
		}
		if s, _ := file(tall, view); s.Cut != maxHeight || s.Height != maxHeight {
			t.Errorf("the tall page, %s: %+v", view, s)
		}
	}
}
