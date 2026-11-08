package imagediff

import (
	"image/color"
	"testing"
)

func BenchmarkCompare(b *testing.B) {
	a := solid(800, 600, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	c := solid(800, 600, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	for y := 100; y < 300; y++ {
		for x := 100; x < 400; x++ {
			c.SetRGBA(x, y, color.RGBA{R: 10, G: 10, B: 10, A: 255})
		}
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, _, err := Compare(a, c, Options{}); err != nil {
			b.Fatal(err)
		}
	}
}
