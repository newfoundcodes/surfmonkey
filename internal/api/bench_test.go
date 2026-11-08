package api

import (
	"errors"
	"net/url"
	"testing"
)

func BenchmarkDecodeQuery(b *testing.B) {
	q, _ := url.ParseQuery("url=https://example.com&fullPage=true&quality=80&viewport.width=800&viewport.height=600&device=iPhone+14+Pro")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var req ScreenshotRequest
		if err := decodeQuery(q, &req); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkToProblem(b *testing.B) {
	err := errors.New("something failed")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = toProblem(err, "/x", "rid")
	}
}

func BenchmarkServerConstruction(b *testing.B) {
	for i := 0; i < b.N; i++ {
		newTestServer(&testing.T{}, nil)
	}
}
