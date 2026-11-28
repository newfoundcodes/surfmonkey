package golden

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func jpegEncode(w io.Writer, img image.Image) error {
	return jpeg.Encode(w, img, &jpeg.Options{Quality: 90})
}

func onLinux() bool { return runtime.GOOS == "linux" }

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func fill(img *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func encode(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var (
	white = color.NRGBA{255, 255, 255, 255}
	blue  = color.NRGBA{20, 60, 200, 255}
)

// Antialiasing moves a pixel by a few levels and a few pixels move; a box that is elsewhere moves a great many by a lot.
func TestACompareTellsTheRoundingOfEdgesFromAPictureThatChanged(t *testing.T) {
	want := solid(100, 100, white)
	fill(want, image.Rect(10, 10, 60, 60), blue)

	smoothed := solid(100, 100, white)
	fill(smoothed, image.Rect(10, 10, 60, 60), blue)
	for i := 0; i < 40; i++ { // 0.4% of the pixels, by 9 levels
		smoothed.SetNRGBA(10+i, 10, color.NRGBA{29, 69, 209, 255})
	}
	if d := Compare(want, smoothed, Tolerance{Channel: 12, Pixels: 0.0015}); !d.Within(Tolerance{Channel: 12, Pixels: 0.0015}) || d.Pixels != 0 || d.Max != 9 {
		t.Fatalf("a rounding of 9 levels is not a difference: %v", d)
	}
	// Past the level of a channel the pixels count, and past their share the picture differs.
	if d := Compare(want, smoothed, Tolerance{Channel: 4, Pixels: 0.01}); !d.Within(Tolerance{Channel: 4, Pixels: 0.01}) || d.Pixels != 40 {
		t.Fatalf("40 pixels of 10000 are within 1%%: %v", d)
	}
	if d := Compare(want, smoothed, Tolerance{Channel: 4, Pixels: 0.001}); d.Within(Tolerance{Channel: 4, Pixels: 0.001}) {
		t.Fatalf("40 pixels of 10000 are more than 0.1%%: %v", d)
	}

	moved := solid(100, 100, white)
	fill(moved, image.Rect(14, 10, 64, 60), blue)
	d := Compare(want, moved, Default)
	if d.Within(Default) || d.Pixels != 400 || d.Box != image.Rect(10, 10, 64, 60) {
		t.Fatalf("a box that moved by 4 pixels differs in 2 columns of 50 pixels: %+v", d)
	}
	if !strings.Contains(d.String(), "400 of 10000 pixels differ (4.000%)") {
		t.Fatalf("what is said of it: %s", d)
	}
}

func TestACompareOfImagesOfOtherSizesIsADifferenceThatNeedsNoPixel(t *testing.T) {
	d := Compare(solid(10, 10, white), solid(10, 11, white), Default)
	if d.Within(Default) || d.SameSize() || !strings.Contains(d.String(), "10x11") || !strings.Contains(d.String(), "10x10") {
		t.Fatalf("%+v: %s", d, d)
	}
}

// What is transparent is what shows through; a page that is drawn on a transparent background is white on a white one.
func TestACompareReadsATransparentPixelAsWhatItShowsOver(t *testing.T) {
	d := Compare(solid(4, 4, white), solid(4, 4, color.NRGBA{0, 0, 0, 0}), Tolerance{})
	if d.Max != 0 || d.Pixels != 0 {
		t.Fatalf("a transparent pixel is not a white one: %v", d)
	}
	half := Compare(solid(4, 4, white), solid(4, 4, color.NRGBA{0, 0, 0, 128}), Tolerance{})
	if half.Max < 120 || half.Max > 135 {
		t.Fatalf("half of black over white is a grey: %v", half)
	}
}

func TestADiffImageMarksTheDifferingPixelsInRed(t *testing.T) {
	want := solid(6, 6, color.NRGBA{0, 0, 0, 255})
	got := solid(6, 6, color.NRGBA{0, 0, 0, 255})
	got.SetNRGBA(2, 3, white)
	out := DiffImage(want, got, Tolerance{})
	if c := out.NRGBAAt(2, 3); c.R < 200 || c.G > 50 || c.B > 50 {
		t.Fatalf("the pixel that differs is %v", c)
	}
	if c := out.NRGBAAt(0, 0); c.R != 192 || c.R != c.G || c.G != c.B {
		t.Fatalf("the others are a faded copy of the golden: %v", c)
	}
}

func TestMajorReadsTheVersionOfABrowser(t *testing.T) {
	for in, want := range map[string]int{
		"HeadlessChrome/153.0.7632.46": 153,
		"Chrome/9.1.2.3":               9,
		"153.0.7632.46":                153,
		"Chromium 152.0.1.2":           152,
	} {
		if got, ok := Major(in); !ok || got != want {
			t.Errorf("%q: %d %v, want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "Chrome", "153"} {
		if _, ok := Major(in); ok {
			t.Errorf("%q has no version", in)
		}
	}
}

func TestALineDiffNamesTheLinesThatChanged(t *testing.T) {
	if d := lineDiff("a\nb\n", "a\nb\n"); d != "" {
		t.Fatalf("equal texts differ: %q", d)
	}
	want := "page 1\n(72,96) Quarterly report\n(72,120) first\n(72,140) second\n"
	got := "page 1\n(72,96) Quarterly report\n(72,121) first\n(72,140) second\n(72,160) third\n"
	d := lineDiff(want, got)
	for _, line := range []string{"  (72,96) Quarterly report", "- (72,120) first", "+ (72,121) first", "+ (72,160) third"} {
		if !strings.Contains(d, line) {
			t.Errorf("%q is missing from:\n%s", line, d)
		}
	}
	if strings.Contains(d, "second") && !strings.Contains(d, "  (72,140) second") {
		t.Errorf("a line that is the same is not context:\n%s", d)
	}
	long := lineDiff(strings.Repeat("a\n", 3), strings.Repeat("b\n", 300))
	if !strings.Contains(long, "... and more") || strings.Count(long, "\n") > 70 {
		t.Errorf("a long difference is cut:\n%s", long)
	}
}

func suite(t *testing.T, mode Mode, major int) *Suite {
	t.Helper()
	root := t.TempDir()
	return &Suite{Mode: mode, Major: major, root: root, Dir: filepath.Join(root, fmt.Sprintf("chrome-%d", major)), Out: filepath.Join(root, "_out", fmt.Sprintf("chrome-%d", major))}
}

func TestAGoldenIsWrittenInUpdateModeAndHoldsTheOutputInTheOthers(t *testing.T) {
	s := suite(t, ModeUpdate, 153)
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := solid(40, 30, white)
	fill(page, image.Rect(5, 5, 20, 20), blue)
	if err := s.CheckImage("page", encode(t, page), Default, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckText("page", "pages 1\n", nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"page.png", "page.txt"} {
		if _, err := os.Stat(filepath.Join(s.Dir, f)); err != nil {
			t.Fatalf("the golden was not written: %v", err)
		}
	}

	s.Mode = ModeCompare
	if err := s.CheckImage("page", encode(t, page), Default, nil); err != nil {
		t.Fatalf("the output that the golden was made from: %v", err)
	}
	if err := s.CheckText("page", "pages 1\n", nil); err != nil {
		t.Fatalf("the text that the golden was made from: %v", err)
	}

	// A box that moved fails, and what the browser made and the picture of the difference are kept.
	moved := solid(40, 30, white)
	fill(moved, image.Rect(9, 5, 24, 20), blue)
	err := s.CheckImage("page", encode(t, moved), Default, nil)
	if err == nil || !strings.Contains(err.Error(), "differs from") || !strings.Contains(err.Error(), "page.got.png") || !strings.Contains(err.Error(), "page.diff.png") {
		t.Fatalf("a moved box: %v", err)
	}
	for _, f := range []string{"page.got.png", "page.diff.png"} {
		if _, err := os.Stat(filepath.Join(s.Out, f)); err != nil {
			t.Fatalf("%s was not kept: %v", f, err)
		}
	}
	// So does a picture of another size, without a picture of the difference.
	if err := s.CheckImage("page", encode(t, solid(40, 31, white)), Default, nil); err == nil || !strings.Contains(err.Error(), "40x31") {
		t.Fatalf("another size: %v", err)
	}
	if err := s.CheckText("page", "pages 2\n", nil); err == nil || !strings.Contains(err.Error(), "- pages 1") || !strings.Contains(err.Error(), "+ pages 2") {
		t.Fatalf("another text: %v", err)
	}
	if err := s.CheckImage("absent", encode(t, page), Default, nil); err == nil || !strings.Contains(err.Error(), "no golden") {
		t.Fatalf("a golden that was never written: %v", err)
	}
	if err := s.CheckImage("page", []byte("not an image"), Default, nil); err == nil {
		t.Fatal("bytes that are no image were accepted")
	}
}

// The goldens of every format of screenshot are pictures: a jpeg or a webp is held to the pixels it decodes to.
func TestAScreenshotInAnotherFormatIsHeldToThePixelsItDecodesTo(t *testing.T) {
	s := suite(t, ModeUpdate, 153)
	page := solid(32, 32, white)
	fill(page, image.Rect(4, 4, 28, 28), blue)
	if err := s.CheckImage("page", encode(t, page), Default, nil); err != nil {
		t.Fatal(err)
	}
	s.Mode = ModeCompare
	var jpg bytes.Buffer
	if err := jpegEncode(&jpg, page); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckImage("page", jpg.Bytes(), Lossy, nil); err != nil {
		t.Fatalf("a jpeg of the page within the tolerance of a lossy format: %v", err)
	}
}

func TestTheDriftOfANewVersionFromTheOneBeforeIsReported(t *testing.T) {
	root := t.TempDir()
	older := &Suite{Mode: ModeUpdate, Major: 152, root: root, Dir: filepath.Join(root, "chrome-152"), Out: filepath.Join(root, "_out")}
	if err := os.MkdirAll(older.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := solid(40, 30, white)
	fill(page, image.Rect(5, 5, 20, 20), blue)
	for _, step := range []error{older.CheckImage("page", encode(t, page), Default, nil), older.CheckText("page", "a\nb\n", nil)} {
		if step != nil {
			t.Fatal(step)
		}
	}

	newer := &Suite{Mode: ModeUpdate, Major: 153, root: root, Dir: filepath.Join(root, "chrome-153"), Out: filepath.Join(root, "_out")}
	if err := os.MkdirAll(newer.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := newer.previous(); filepath.Base(got) != "chrome-152" {
		t.Fatalf("the version before: %q", got)
	}
	var logged []string
	logf := func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	moved := solid(40, 30, white)
	fill(moved, image.Rect(9, 5, 24, 20), blue)
	if err := newer.CheckImage("page", encode(t, moved), Default, logf); err != nil {
		t.Fatal(err)
	}
	if err := newer.CheckText("page", "a\nc\n", logf); err != nil {
		t.Fatal(err)
	}
	if err := newer.CheckImage("new", encode(t, moved), Default, logf); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(logged, "\n")
	for _, want := range []string{"page: against chrome-152: 120 of 1200 pixels differ", "- b", "+ c", "new: new golden (chrome-152 has none)"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is not in the report:\n%s", want, all)
		}
	}
}

// recorder is the part of a test that Open uses, with what it did kept.
type recorder struct {
	testing.TB
	skipped, failed string
}

var errStopped = errors.New("stopped")

func (r *recorder) Helper()                   {}
func (r *recorder) Skipf(f string, a ...any)  { r.skipped = fmt.Sprintf(f, a...); panic(errStopped) }
func (r *recorder) Fatalf(f string, a ...any) { r.failed = fmt.Sprintf(f, a...); panic(errStopped) }
func (r *recorder) open(root, product string) *Suite {
	var s *Suite
	func() {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); !ok || !errors.Is(err, errStopped) {
					panic(v)
				}
			}
		}()
		s = Open(r, root, product)
	}()
	return s
}

func TestAVersionWithoutGoldensIsSkippedOrFailsOrIsWrittenByTheMode(t *testing.T) {
	if !onLinux() {
		t.Skip("the goldens are for Linux")
	}
	root := t.TempDir()
	t.Setenv(EnvMode, "")
	t.Setenv(EnvOut, "")
	if r := (&recorder{}); r.open(root, "HeadlessChrome/153.0.1.2") != nil || !strings.Contains(r.skipped, "no goldens for Chrome 153") {
		t.Fatalf("a version without goldens is skipped: skipped=%q failed=%q", r.skipped, r.failed)
	}
	t.Setenv(EnvMode, "require")
	if r := (&recorder{}); r.open(root, "HeadlessChrome/153.0.1.2") != nil || !strings.Contains(r.failed, "no goldens for Chrome 153") {
		t.Fatalf("the update of the browser requires them: skipped=%q failed=%q", r.skipped, r.failed)
	}
	// The weekly update of the browser holds a version to its goldens, and gives a new major version a set.
	t.Setenv(EnvMode, "auto")
	if s := (&recorder{}).open(root, "HeadlessChrome/154.0.1.2"); s == nil || s.Mode != ModeUpdate || filepath.Base(s.Dir) != "chrome-154" {
		t.Fatalf("a new major version gets a set in auto mode: %+v", s)
	}
	if s := (&recorder{}).open(root, "HeadlessChrome/154.0.9.9"); s == nil || s.Mode != ModeRequire {
		t.Fatalf("a version that has a set is held to it in auto mode: %+v", s)
	}
	if s := (&recorder{}).open(root, "HeadlessChrome/155.0.1.1"); s == nil || s.Mode != ModeUpdate {
		t.Fatalf("the next major version has none: %+v", s)
	}
	t.Setenv(EnvMode, "update")
	r := &recorder{}
	s := r.open(root, "HeadlessChrome/153.0.1.2")
	if s == nil || s.Mode != ModeUpdate || s.Major != 153 {
		t.Fatalf("update mode makes the set: %+v skipped=%q failed=%q", s, r.skipped, r.failed)
	}
	if _, err := os.Stat(filepath.Join(root, "chrome-153")); err != nil {
		t.Fatal(err)
	}
	// With the set made, a run that compares finds it, and a patch of the version is held to it.
	t.Setenv(EnvMode, "")
	t.Setenv(EnvOut, filepath.Join(root, "elsewhere"))
	r = &recorder{}
	s = r.open(root, "HeadlessChrome/153.0.9.9")
	if s == nil || s.Mode != ModeCompare || filepath.Base(s.Dir) != "chrome-153" || !strings.HasPrefix(s.Out, filepath.Join(root, "elsewhere")) {
		t.Fatalf("a patch of the version: %+v", s)
	}
	if r := (&recorder{}); r.open(root, "no version here") != nil || !strings.Contains(r.failed, "did not say its version") {
		t.Fatalf("a browser without a version: %q", r.failed)
	}
}
