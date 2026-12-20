// Package imagediff compares raster images pixel by pixel and renders a
// highlighted difference image. It is used by the visual comparison endpoint.
package imagediff

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"

	_ "golang.org/x/image/webp" // register webp decoding
)

// Options tune the comparison.
type Options struct {
	// Threshold is the per-channel colour distance (0-1) below which pixels
	// are considered equal. Default 0.1.
	Threshold float64
	// IgnoreAntialiasing skips pixels that look like anti-aliasing artefacts.
	IgnoreAntialiasing bool
	// DiffColor highlights differing pixels. Default red.
	DiffColor color.RGBA
	// Alpha fades the unchanged pixels in the diff image (0-1). Default 0.3.
	Alpha float64
	// MaxPixels limits the compared area (0 = unlimited).
	MaxPixels int64
}

// Result describes a comparison.
type Result struct {
	Width           int     `json:"width" doc:"Compared width in pixels."`
	Height          int     `json:"height" doc:"Compared height in pixels."`
	TotalPixels     int64   `json:"totalPixels" doc:"Pixels compared."`
	DiffPixels      int64   `json:"diffPixels" doc:"Pixels that differ."`
	DiffPercent     float64 `json:"diffPercent" doc:"Percentage of differing pixels."`
	Match           bool    `json:"match" doc:"True when the images are identical within the threshold."`
	SizeMismatch    bool    `json:"sizeMismatch" doc:"The images have different dimensions; only the overlapping area was compared."`
	BoundingBox     *Box    `json:"boundingBox,omitempty" doc:"Smallest box containing every differing pixel."`
	AntialiasedSkip int64   `json:"antialiasedSkipped,omitempty" doc:"Pixels skipped as anti-aliasing."`
}

// Box is a rectangle.
type Box struct {
	X      int `json:"x" doc:"Left edge of the box, in pixels from the left of the image."`
	Y      int `json:"y" doc:"Top edge of the box, in pixels from the top of the image."`
	Width  int `json:"width" doc:"Width of the box in pixels."`
	Height int `json:"height" doc:"Height of the box in pixels."`
}

// ErrTooLarge is returned when the images exceed MaxPixels.
var ErrTooLarge = errors.New("images exceed the maximum pixel count")

// Decode decodes png, jpeg or webp data.
func Decode(data []byte) (image.Image, string, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	return img, format, nil
}

// Compare compares two images and returns the result plus a PNG diff image.
func Compare(a, b image.Image, opts Options) (*Result, []byte, error) {
	if opts.Threshold <= 0 {
		opts.Threshold = 0.1
	}
	if opts.DiffColor == (color.RGBA{}) {
		opts.DiffColor = color.RGBA{R: 255, G: 0, B: 0, A: 255}
	}
	if opts.Alpha <= 0 {
		opts.Alpha = 0.3
	}
	ab, bb := a.Bounds(), b.Bounds()
	w := min(ab.Dx(), bb.Dx())
	h := min(ab.Dy(), bb.Dy())
	res := &Result{Width: w, Height: h, TotalPixels: int64(w) * int64(h), SizeMismatch: ab.Dx() != bb.Dx() || ab.Dy() != bb.Dy()}
	if opts.MaxPixels > 0 && res.TotalPixels > opts.MaxPixels {
		return nil, nil, ErrTooLarge
	}
	ra := toRGBA(a)
	rb := toRGBA(b)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	maxDelta := 35215.0 * opts.Threshold * opts.Threshold
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			pa := ra.RGBAAt(ab.Min.X+x, ab.Min.Y+y)
			pb := rb.RGBAAt(bb.Min.X+x, bb.Min.Y+y)
			delta := colorDelta(pa, pb)
			if delta > maxDelta {
				if opts.IgnoreAntialiasing && (isAntialiased(ra, ab.Min.X+x, ab.Min.Y+y, ab) || isAntialiased(rb, bb.Min.X+x, bb.Min.Y+y, bb)) {
					res.AntialiasedSkip++
					out.SetRGBA(x, y, fade(pa, opts.Alpha))
					continue
				}
				res.DiffPixels++
				out.SetRGBA(x, y, opts.DiffColor)
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
				continue
			}
			out.SetRGBA(x, y, fade(pa, opts.Alpha))
		}
	}
	if res.TotalPixels > 0 {
		res.DiffPercent = math.Round(float64(res.DiffPixels)/float64(res.TotalPixels)*100*10000) / 10000
	}
	res.Match = res.DiffPixels == 0 && !res.SizeMismatch
	if maxX >= 0 {
		res.BoundingBox = &Box{X: minX, Y: minY, Width: maxX - minX + 1, Height: maxY - minY + 1}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, nil, err
	}
	return res, buf.Bytes(), nil
}

func toRGBA(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	return out
}

func fade(c color.RGBA, alpha float64) color.RGBA {
	// Blend towards white to de-emphasise unchanged content.
	gray := uint8(0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B))
	v := uint8(255 - float64(255-gray)*alpha)
	return color.RGBA{R: v, G: v, B: v, A: 255}
}

// colorDelta computes the YIQ colour difference used by pixelmatch.
func colorDelta(a, b color.RGBA) float64 {
	if a == b {
		return 0
	}
	r1, g1, b1 := blendAlpha(a)
	r2, g2, b2 := blendAlpha(b)
	y := rgb2y(r1, g1, b1) - rgb2y(r2, g2, b2)
	i := rgb2i(r1, g1, b1) - rgb2i(r2, g2, b2)
	q := rgb2q(r1, g1, b1) - rgb2q(r2, g2, b2)
	return 0.5053*y*y + 0.299*i*i + 0.1957*q*q
}

func blendAlpha(c color.RGBA) (float64, float64, float64) {
	a := float64(c.A) / 255
	return 255 + (float64(c.R)-255)*a, 255 + (float64(c.G)-255)*a, 255 + (float64(c.B)-255)*a
}

func rgb2y(r, g, b float64) float64 { return r*0.29889531 + g*0.58662247 + b*0.11448223 }
func rgb2i(r, g, b float64) float64 { return r*0.59597799 - g*0.27417610 - b*0.32180189 }
func rgb2q(r, g, b float64) float64 { return r*0.21147017 - g*0.52261711 + b*0.31114694 }

// isAntialiased follows the pixelmatch heuristic: a pixel is anti-aliasing
// when it has both darker and lighter neighbours and few equal neighbours.
func isAntialiased(img *image.RGBA, x, y int, bounds image.Rectangle) bool {
	c := img.RGBAAt(x, y)
	zeroes, positives, negatives := 0, 0, 0
	minDelta, maxDelta := 0.0, 0.0
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			nx, ny := x+dx, y+dy
			if nx < bounds.Min.X || ny < bounds.Min.Y || nx >= bounds.Max.X || ny >= bounds.Max.Y {
				zeroes++
				continue
			}
			n := img.RGBAAt(nx, ny)
			r1, g1, b1 := blendAlpha(c)
			r2, g2, b2 := blendAlpha(n)
			delta := rgb2y(r1, g1, b1) - rgb2y(r2, g2, b2)
			switch {
			case delta == 0:
				zeroes++
				if zeroes > 2 {
					return false
				}
			case delta < minDelta:
				minDelta = delta
				negatives++
			case delta > maxDelta:
				maxDelta = delta
				positives++
			default:
				if delta < 0 {
					negatives++
				} else {
					positives++
				}
			}
		}
	}
	return negatives != 0 && positives != 0
}

// EncodeJPEG encodes an image as JPEG (used for size comparisons in tests).
func EncodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
