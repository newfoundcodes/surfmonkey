package browser

import "testing"

func BenchmarkGlobMatch(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		globMatch("*://*.example.com/assets/*.js", "https://cdn.example.com/assets/app.bundle.js")
	}
}

func BenchmarkJSCall(b *testing.B) {
	args := ElementQuery{Selector: "a", Limit: 10}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jsCall(jsQuery, args); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkImageSize(b *testing.B) {
	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0x0D, 'I', 'H', 'D', 'R', 0, 0, 5, 0, 0, 0, 3, 32}
	for i := 0; i < b.N; i++ {
		imageSize(png)
	}
}
