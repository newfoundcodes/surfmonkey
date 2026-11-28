package golden

import (
	"fmt"
	"image"
	"image/color"
)

// Tolerance says how far a screenshot may be from its golden and still be the same picture.
//
// Two renderings of one page are not equal to the last bit: the edges of glyphs and curves are smoothed by code
// that differs between CPUs, and a browser update moves a few pixels of antialiasing. A page that really changed
// (a box that moved, a colour that is another, text that wrapped elsewhere) differs in far more pixels, or by far
// more than the rounding of a channel.
type Tolerance struct {
	// Channel is the largest difference of one colour channel (0-255) that still counts as the same pixel.
	Channel uint8
	// Pixels is the share (0-1) of the pixels that may differ by more than Channel.
	Pixels float64
}

// Default is for screenshots of lossless captures: the rounding of the antialiasing, and nothing that is visible.
var Default = Tolerance{Channel: 12, Pixels: 0.0015}

// Lossy is for captures that a lossy encoder wrote (jpeg, lossy webp): the encoder moves colours near every edge.
var Lossy = Tolerance{Channel: 40, Pixels: 0.01}

// Difference describes how two images compare.
type Difference struct {
	// Want and Got are the sizes of the images.
	Want, Got image.Point
	// Pixels is the number of pixels that differ by more than the tolerance of a channel; it is 0 when the
	// sizes differ, as no pixel can be matched with another then.
	Pixels int
	// Fraction is Pixels as a share of all the pixels of the golden.
	Fraction float64
	// Max is the largest difference of one channel, of any pixel.
	Max uint8
	// Box encloses the pixels that differ.
	Box image.Rectangle
}

// SameSize reports whether the images are as large as one another.
func (d Difference) SameSize() bool { return d.Want == d.Got }

// Within reports whether the images are the same picture, for the tolerance.
func (d Difference) Within(t Tolerance) bool {
	return d.SameSize() && d.Fraction <= t.Pixels
}

// String says what differs, for a failure.
func (d Difference) String() string {
	if !d.SameSize() {
		return fmt.Sprintf("the image is %dx%d and the golden %dx%d", d.Got.X, d.Got.Y, d.Want.X, d.Want.Y)
	}
	if d.Pixels == 0 {
		return fmt.Sprintf("no pixel differs by more than the tolerance (largest difference of a channel: %d)", d.Max)
	}
	return fmt.Sprintf("%d of %d pixels differ (%.3f%%), by up to %d of 255, within %v", d.Pixels, d.Want.X*d.Want.Y, d.Fraction*100, d.Max, d.Box)
}

// Compare measures how far got is from want.
func Compare(want, got image.Image, tol Tolerance) Difference {
	wb, gb := want.Bounds(), got.Bounds()
	d := Difference{Want: wb.Size(), Got: gb.Size()}
	if !d.SameSize() {
		return d
	}
	box := image.Rectangle{Min: image.Point{X: wb.Dx(), Y: wb.Dy()}}
	for y := 0; y < wb.Dy(); y++ {
		for x := 0; x < wb.Dx(); x++ {
			delta := distance(want.At(wb.Min.X+x, wb.Min.Y+y), got.At(gb.Min.X+x, gb.Min.Y+y))
			if delta > d.Max {
				d.Max = delta
			}
			if delta <= tol.Channel {
				continue
			}
			d.Pixels++
			box.Min.X, box.Min.Y = min(box.Min.X, x), min(box.Min.Y, y)
			box.Max.X, box.Max.Y = max(box.Max.X, x+1), max(box.Max.Y, y+1)
		}
	}
	if d.Pixels > 0 {
		d.Box = box
		d.Fraction = float64(d.Pixels) / float64(wb.Dx()*wb.Dy())
	}
	return d
}

// distance is the largest difference of one channel of two colours, as 8 bit values over a white background, so that
// a transparent pixel is not told from a white one by the colour that the encoder left under it.
func distance(a, b color.Color) uint8 {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	// RGBA is premultiplied: a pixel over white is its channel plus what the alpha lets through.
	over := func(c, alpha uint32) uint32 { return (c + (0xffff - alpha)) >> 8 }
	m := uint32(0)
	for _, p := range [...][2]uint32{{over(ar, aa), over(br, ba)}, {over(ag, aa), over(bg, ba)}, {over(ab, aa), over(bb, ba)}} {
		d := p[0] - p[1]
		if p[1] > p[0] {
			d = p[1] - p[0]
		}
		m = max(m, d)
	}
	return uint8(min(m, 255))
}

// DiffImage draws the differences: the golden faded, and each pixel that differs by more than the tolerance in red.
// The images must be as large as one another.
func DiffImage(want, got image.Image, tol Tolerance) *image.NRGBA {
	b := want.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	gb := got.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			w := want.At(b.Min.X+x, b.Min.Y+y)
			if x < gb.Dx() && y < gb.Dy() && distance(w, got.At(gb.Min.X+x, gb.Min.Y+y)) > tol.Channel {
				out.SetNRGBA(x, y, color.NRGBA{R: 0xe0, G: 0x10, B: 0x10, A: 0xff})
				continue
			}
			r, g, bl, _ := w.RGBA()
			// A quarter of the golden over white.
			fade := func(c uint32) uint8 { return uint8((c>>8)/4 + 192) } //nolint:gosec // c>>8 is at most 255, so the result is at most 255
			out.SetNRGBA(x, y, color.NRGBA{R: fade(r), G: fade(g), B: fade(bl), A: 0xff})
		}
	}
	return out
}
