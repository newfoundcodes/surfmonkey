package imagediff

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func solid(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestIdentical(t *testing.T) {
	a := solid(20, 20, color.RGBA{R: 200, G: 200, B: 200, A: 255})
	res, diff, err := Compare(a, a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Match || res.DiffPixels != 0 || res.DiffPercent != 0 || res.BoundingBox != nil {
		t.Fatalf("identical images should match: %+v", res)
	}
	if _, err := png.Decode(bytes.NewReader(diff)); err != nil {
		t.Fatalf("diff image is not a png: %v", err)
	}
}

func TestDifference(t *testing.T) {
	a := solid(10, 10, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	b := solid(10, 10, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	for y := 2; y < 5; y++ {
		for x := 3; x < 7; x++ {
			b.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 255})
		}
	}
	res, diff, err := Compare(a, b, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Match || res.DiffPixels != 12 || res.DiffPercent != 12 {
		t.Fatalf("expected 12 differing pixels: %+v", res)
	}
	if res.BoundingBox == nil || res.BoundingBox.X != 3 || res.BoundingBox.Y != 2 || res.BoundingBox.Width != 4 || res.BoundingBox.Height != 3 {
		t.Fatalf("bounding box %+v", res.BoundingBox)
	}
	img, err := png.Decode(bytes.NewReader(diff))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b2, _ := img.At(4, 3).RGBA()
	if r>>8 != 255 || g>>8 != 0 || b2>>8 != 0 {
		t.Fatalf("diff pixel should be red, got %d %d %d", r>>8, g>>8, b2>>8)
	}
}

func TestSizeMismatchAndLimit(t *testing.T) {
	a := solid(10, 10, color.RGBA{A: 255})
	b := solid(12, 8, color.RGBA{A: 255})
	res, _, err := Compare(a, b, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.SizeMismatch || res.Width != 10 || res.Height != 8 || res.Match {
		t.Fatalf("size mismatch not reported: %+v", res)
	}
	if _, _, err := Compare(a, b, Options{MaxPixels: 10}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge, got %v", err)
	}
}

func TestThreshold(t *testing.T) {
	a := solid(5, 5, color.RGBA{R: 100, G: 100, B: 100, A: 255})
	b := solid(5, 5, color.RGBA{R: 104, G: 104, B: 104, A: 255})
	res, _, _ := Compare(a, b, Options{Threshold: 0.1})
	if !res.Match {
		t.Fatalf("small difference should be within threshold: %+v", res)
	}
	res, _, _ = Compare(a, b, Options{Threshold: 0.001})
	if res.Match {
		t.Fatal("tiny threshold should report the difference")
	}
}

func TestDecode(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, solid(3, 3, color.RGBA{A: 255})); err != nil {
		t.Fatal(err)
	}
	img, format, err := Decode(buf.Bytes())
	if err != nil || format != "png" || img.Bounds().Dx() != 3 {
		t.Fatalf("decode: %v %s", err, format)
	}
	jpg, err := EncodeJPEG(solid(4, 4, color.RGBA{R: 255, A: 255}), 80)
	if err != nil {
		t.Fatal(err)
	}
	if _, format, err := Decode(jpg); err != nil || format != "jpeg" {
		t.Fatalf("jpeg decode: %v %s", err, format)
	}
	if _, _, err := Decode([]byte("not an image")); err == nil {
		t.Fatal("garbage should fail")
	}
}
