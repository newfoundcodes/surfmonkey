package browser

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"image"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/newfoundcodes/surfmonkey/internal/config"
	"github.com/newfoundcodes/surfmonkey/internal/golden"
	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

// The visual tests hold what Surfmonkey makes of fixed pages (the pixels of its screenshots, the text and the breaks of
// its printed documents) to goldens kept per browser version, so that an update of Chromium that changes the output, or
// a change here that does, is seen in a picture and not in a customer's report. Every page is in testdata/visual/site
// and draws only from the files there: its fonts are subsets of DejaVu, which every machine draws with the same glyphs,
// and the browser is told to smooth their edges in greys (greyscaleText), whatever the machine asks for.
//
//	go test -tags bundled -run '^TestVisual' ./internal/browser  compare (make visual-test TAGS=bundled)
//	SURFMONKEY_VISUAL=require go test -tags bundled ...          the same, but a version without goldens fails
//	SURFMONKEY_VISUAL=update go test -tags bundled ...           write the goldens (make visual-update TAGS=bundled)
//
// The goldens are the embedded headless shell's, and only it is held to them: see visualSuite.
//
// See the package golden for how the goldens are kept and compared.

//go:embed all:testdata/visual/site
var visualSite embed.FS

func visualServer(t *testing.T) *httptest.Server {
	t.Helper()
	site, err := fs.Sub(visualSite, "testdata/visual/site")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.FS(site)))
	t.Cleanup(srv.Close)
	return srv
}

// greyscaleText has the browser smooth the edges of text as it did for the goldens. Chrome on Linux takes that from
// fontconfig, for the fonts of a page too, and a system that asks for subpixel antialiasing, as Ubuntu does, draws
// every letter with coloured edges. The configuration is the one of the system with that one thing replaced.
func greyscaleText(t *testing.T) func(*config.Config) {
	t.Helper()
	const fonts = `<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "fonts.dtd">
<fontconfig>
  <include ignore_missing="yes">/etc/fonts/fonts.conf</include>
  <match target="font">
    <edit name="antialias" mode="assign"><bool>true</bool></edit>
    <edit name="rgba" mode="assign"><const>none</const></edit>
  </match>
</fontconfig>
`
	file := filepath.Join(t.TempDir(), "fonts.conf")
	if err := os.WriteFile(file, []byte(fonts), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(c *config.Config) { c.Browser.Env = append(c.Browser.Env, "FONTCONFIG_FILE="+file) }
}

// visualPage opens a page of the site in a viewport of 1280 by 800 and waits until its fonts are in.
func visualPage(t *testing.T, eng *Engine, srv *httptest.Server, file string) *Page {
	t.Helper()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := pg.SetViewport(ctx, Viewport{Width: 1280, Height: 800, DeviceScaleFactor: 1}); err != nil {
		t.Fatalf("set the viewport: %v", err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/" + file, WaitUntil: "networkidle"}); err != nil {
		t.Fatalf("open %s: %v", file, err)
	}
	return pg
}

// visualSuite opens the goldens of the engine's browser. The embedded headless shell makes them and only it is held to
// them: a full Chrome of the same version, or a distribution's Chromium, places and smooths text its own way.
func visualSuite(t *testing.T, eng *Engine) *golden.Suite {
	t.Helper()
	if eng.Source() != "bundled" || bundledFlavor() != "chrome-headless-shell" {
		const why = "the goldens are the embedded headless shell's: build with -tags bundled to run it"
		// A run that asks for the comparison, or for new goldens, must not pass without doing either.
		if golden.ModeFromEnv() != golden.ModeCompare {
			t.Fatal(why)
		}
		t.Skip(why)
	}
	return golden.Open(t, filepath.Join("testdata", "visual"), eng.Version().Product)
}

func TestVisualScreenshots(t *testing.T) {
	eng := testEngine(t, greyscaleText(t))
	suite := visualSuite(t, eng)
	srv := visualServer(t)

	cases := []struct {
		name string
		page string
		opts ScreenshotOptions
		tol  golden.Tolerance
		// check is something that has to be true of the picture whatever the golden says, so that a golden that was
		// written from a broken run is caught by the next one.
		check func(t *testing.T, img image.Image)
	}{
		{name: "article-viewport", page: "article.html", tol: golden.Default},
		{name: "article-fullpage", page: "article.html", opts: ScreenshotOptions{FullPage: true}, tol: golden.Default, check: taller(800)},
		{name: "article-element", page: "article.html", opts: ScreenshotOptions{Selector: "#cards", Scale: 2}, tol: golden.Default, check: sized(2000, 0)},
		{name: "article-clip", page: "article.html", opts: ScreenshotOptions{Clip: &Rect{X: 40, Y: 90, Width: 640, Height: 260}, Padding: 12}, tol: golden.Default, check: sized(664, 284)},
		{name: "article-masked", page: "article.html", opts: ScreenshotOptions{FullPage: true, MaskSelectors: []string{"#clock", "#cards .card:nth-child(2)"}, MaskColor: "#ff00ff", HideSelectors: []string{".nav"}, HighlightSelector: "#signup"}, tol: golden.Default, check: containsColour(0xff, 0x00, 0xff, 2000)},
		{name: "article-print-media", page: "article.html", opts: ScreenshotOptions{Media: "print"}, tol: golden.Default},
		{name: "article-jpeg", page: "article.html", opts: ScreenshotOptions{Format: "jpeg", Quality: 80}, tol: golden.Lossy},
		{name: "article-webp", page: "article.html", opts: ScreenshotOptions{Format: "webp", Quality: 80}, tol: golden.Lossy},
		{name: "shapes-fullpage", page: "shapes.html", opts: ScreenshotOptions{FullPage: true}, tol: golden.Default},
		// omitBackground asks for a transparent background, and the browsers of 153 to 159 that were tried (the full Chrome,
		// the headless shell, and a plain chromedp session with either) answer with an opaque black one: the override of the
		// background colour does reach the page, and the screenshot has no alpha channel. The golden is that picture; the
		// day that a browser draws it transparent it differs, and somebody decides what to do about the option.
		{name: "shapes-omit-background", page: "shapes.html", opts: ScreenshotOptions{FullPage: true, OmitBackground: true}, tol: golden.Default},
		{name: "theme-light", page: "theme.html", opts: ScreenshotOptions{ColorScheme: "light"}, tol: golden.Default, check: cornerIs(0xff, 0xff, 0xff)},
		{name: "theme-dark", page: "theme.html", opts: ScreenshotOptions{ColorScheme: "dark"}, tol: golden.Default, check: cornerIs(0x11, 0x15, 0x1f)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pg := visualPage(t, eng, srv, c.page)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			shot, err := pg.Screenshot(ctx, c.opts)
			if err != nil {
				t.Fatalf("screenshot: %v", err)
			}
			if c.check != nil {
				img, _, err := image.Decode(bytes.NewReader(shot.Data))
				if err != nil {
					t.Fatalf("the screenshot cannot be read: %v", err)
				}
				c.check(t, img)
			}
			suite.Image(t, c.name, shot.Data, c.tol)
		})
	}
}

// taller is for a picture that is more than min pixels high.
func taller(min int) func(*testing.T, image.Image) {
	return func(t *testing.T, img image.Image) {
		t.Helper()
		if h := img.Bounds().Dy(); h <= min {
			t.Errorf("the picture is %d pixels high, and it should be taller than %d", h, min)
		}
	}
}

// sized is for a picture of a size: a w or an h of 0 leaves that side alone.
func sized(w, h int) func(*testing.T, image.Image) {
	return func(t *testing.T, img image.Image) {
		t.Helper()
		if b := img.Bounds(); w > 0 && b.Dx() != w || h > 0 && b.Dy() != h {
			t.Errorf("the picture is %dx%d, and it should be %dx%d", b.Dx(), b.Dy(), w, h)
		}
	}
}

// containsColour is for a picture with at least n pixels of a colour.
func containsColour(r, g, b uint8, n int) func(*testing.T, image.Image) {
	return func(t *testing.T, img image.Image) {
		t.Helper()
		count := 0
		bounds := img.Bounds()
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				pr, pg, pb, _ := img.At(x, y).RGBA()
				if uint8(pr>>8) == r && uint8(pg>>8) == g && uint8(pb>>8) == b {
					count++
				}
			}
		}
		if count < n {
			t.Errorf("%d pixels are #%02x%02x%02x, and there should be at least %d", count, r, g, b, n)
		}
	}
}

// cornerIs is for a picture whose top left corner is a colour, give or take the rounding of a channel.
func cornerIs(r, g, b uint8) func(*testing.T, image.Image) {
	return func(t *testing.T, img image.Image) {
		t.Helper()
		bounds := img.Bounds()
		pr, pg, pb, _ := img.At(bounds.Min.X+2, bounds.Min.Y+2).RGBA()
		near := func(a uint32, b uint8) bool {
			d := int(a>>8) - int(b)
			return d >= -3 && d <= 3
		}
		if !near(pr, r) || !near(pg, g) || !near(pb, b) {
			t.Errorf("the corner is #%02x%02x%02x, and it should be #%02x%02x%02x", pr>>8, pg>>8, pb>>8, r, g, b)
		}
	}
}

func TestVisualDocuments(t *testing.T) {
	eng := testEngine(t, greyscaleText(t))
	suite := visualSuite(t, eng)
	srv := visualServer(t)

	const (
		header = `<div style="font: 9px sans-serif; padding-left: 15mm;">Fieldnotes survey office</div>`
		footer = `<div style="font: 9px sans-serif; padding-left: 15mm;">Page <span class="pageNumber"></span> of <span class="totalPages"></span></div>`
	)
	cases := []struct {
		name string
		page string
		opts PDFOptions
		// margins, when there are a header and a footer: the heights of the bands (in points) in which the browser draws them,
		// with the fonts of the system and word by word, so that where its text is differs from one machine to the next.
		// The golden holds the body; the header and the footer are held to what they say on every page.
		margins *[2]float64
		// minPages and contains are what has to be true of the document whatever the golden says.
		minPages int
		contains []string
	}{
		{name: "report-a4", page: "report.html", opts: PDFOptions{Format: "A4", Margin: "15mm"}, minPages: 3, contains: []string{"Survey report: third quarter", "Outlook"}},
		{name: "report-letter-breaks", page: "report.html", opts: PDFOptions{Format: "Letter", Margin: "0.75in", PageBreakBefore: []string{"h2"}, AvoidBreakInside: []string{"table"}}, minPages: 5, contains: []string{"Coast stations", "Highlands stations"}},
		{name: "report-landscape-range", page: "report.html", opts: PDFOptions{Format: "A4", Landscape: true, Scale: 0.8, PageRanges: "2-3", Margin: "12mm"}, minPages: 2},
		{name: "report-header-footer", page: "report.html", opts: PDFOptions{Format: "A4", DisplayHeaderFooter: true, HeaderTemplate: header, FooterTemplate: footer, MarginTop: "25mm", MarginBottom: "20mm", MarginLeft: "15mm", MarginRight: "15mm"}, margins: &[2]float64{70, 56}, minPages: 3, contains: []string{"Survey report: third quarter"}},
		{name: "article-print", page: "article.html", opts: PDFOptions{Format: "A4", EmulateMedia: "print", Margin: "12mm"}, minPages: 1, contains: []string{"Printed copy: the signup form and the navigation are left out."}},
		{name: "report-tagged-outline", page: "report.html", opts: PDFOptions{Format: "A4", Margin: "15mm", Tagged: true, Outline: true, Metadata: &pdfx.Metadata{Title: "Survey report", Author: "Fieldnotes survey office", Subject: "Third quarter", Keywords: []string{"survey", "quarterly"}}}, minPages: 3, contains: []string{"Readings"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pg := visualPage(t, eng, srv, c.page)
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			doc, err := pg.PDF(ctx, c.opts)
			if err != nil {
				t.Fatalf("pdf: %v", err)
			}
			text, err := golden.PDFText(doc.Data)
			if err != nil {
				t.Fatalf("read the text of the document: %v", err)
			}
			info, err := pdfx.Describe(ctx, doc.Data)
			if err != nil {
				t.Fatalf("describe the document: %v", err)
			}
			if info.Pages != len(text.Pages) || info.Pages < c.minPages {
				t.Errorf("the document has %d pages (%d were read), and it should have at least %d", info.Pages, len(text.Pages), c.minPages)
			}
			if c.margins != nil {
				text = withoutMargins(t, text, c.margins[0], c.margins[1])
			}
			plain := text.Plain()
			for _, want := range c.contains {
				if !strings.Contains(plain, want) {
					t.Errorf("%q is not in the text of the document:\n%s", want, plain)
				}
			}
			body := text.String() + documentInfo(info)
			if err := suite.CheckText("pdf-"+c.name, body, t.Logf); err != nil {
				if kept := suite.Keep("pdf-"+c.name+".got.pdf", doc.Data); kept != "" {
					err = fmt.Errorf("%w\nthe document is in %s", err, kept)
				}
				t.Error(err)
			}
		})
	}
}

// withoutMargins checks what the header and the footer of every page say, and returns the pages without them. A header
// is the text above the top band and a footer the text below the bottom one, and what they say is held to the template
// with the spaces left out, as the browser places the text word by word with a font of the system.
func withoutMargins(t *testing.T, doc *golden.Text, top, bottom float64) *golden.Text {
	t.Helper()
	out := &golden.Text{}
	for i, p := range doc.Pages {
		var header, footer []golden.Run
		body := golden.Page{Width: p.Width, Height: p.Height}
		for _, r := range p.Runs {
			switch {
			case r.Y < top:
				header = append(header, r)
			case r.Y > p.Height-bottom:
				footer = append(footer, r)
			default:
				body.Runs = append(body.Runs, r)
			}
		}
		if got, want := compact(header), "Fieldnotessurveyoffice"; got != want {
			t.Errorf("page %d: the header says %q, and it should say %q", i+1, got, want)
		}
		if got, want := compact(footer), fmt.Sprintf("Page%dof%d", i+1, len(doc.Pages)); got != want {
			t.Errorf("page %d: the footer says %q, and it should say %q", i+1, got, want)
		}
		out.Pages = append(out.Pages, body)
	}
	return out
}

// ligatures takes apart what a font of the system may draw as one glyph, such as the ffi of "office".
var ligatures = strings.NewReplacer("\ufb00", "ff", "\ufb01", "fi", "\ufb02", "fl", "\ufb03", "ffi", "\ufb04", "ffl")

// compact is the text of the runs from the left to the right, without the spaces and the ligatures.
func compact(runs []golden.Run) string {
	runs = append([]golden.Run(nil), runs...)
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].X < runs[j].X })
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(ligatures.Replace(strings.ReplaceAll(r.Text, " ", "")))
	}
	return b.String()
}

// documentInfo is what the golden of a document says besides its text: what the options of the print changed in its
// structure. The dates, and the producer (which names the version of the browser), are left out.
func documentInfo(i *pdfx.Info) string {
	var b strings.Builder
	b.WriteString("\ndocument\n")
	fmt.Fprintf(&b, "pages: %d\ntagged: %v\noutlines: %v\n", i.Pages, i.Tagged, i.Outlines)
	for _, s := range i.PageSizes {
		fmt.Fprintf(&b, "size: %vx%v\n", s.Width, s.Height)
	}
	for _, kv := range [][2]string{{"title", i.Title}, {"author", i.Author}, {"subject", i.Subject}, {"keywords", strings.Join(i.Keywords, ", ")}} {
		if kv[1] != "" {
			fmt.Fprintf(&b, "%s: %s\n", kv[0], kv[1])
		}
	}
	return b.String()
}
