package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"

	"github.com/newfoundcodes/surfmonkey/internal/config"
)

// peakHeap runs f and returns how much more heap than before it the process held at the most, sampled every few
// milliseconds. Memory that f has stopped using and the collector has not taken back is held, and is counted: it is
// what the process takes from the machine.
func peakHeap(f func()) uint64 {
	runtime.GC()
	var base runtime.MemStats
	runtime.ReadMemStats(&base)
	var stop atomic.Bool
	done := make(chan uint64)
	go func() {
		var peak uint64
		var m runtime.MemStats
		for !stop.Load() {
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak {
				peak = m.HeapInuse
			}
			time.Sleep(2 * time.Millisecond)
		}
		done <- peak
	}()
	f()
	stop.Store(true)
	if peak := <-done; peak > base.HeapInuse {
		return peak - base.HeapInuse
	}
	return 0
}

// benchPage opens a page on the address and waits for it to load.
func benchPage(b *testing.B, eng *Engine, url string) *Page {
	b.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sess, err := eng.Sessions.Create(ctx, SessionOptions{Name: b.Name()}, false)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = eng.Sessions.Close(sess.ID, "benchmark done") })
	pg, err := sess.NewPage(ctx, PageOptions{})
	if err != nil {
		b.Fatal(err)
	}
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: url, WaitUntil: "load"}); err != nil {
		b.Fatal(err)
	}
	return pg
}

// printInline asks for the document the way the server did before it read documents in pieces: in the one message
// that answers the command.
func printInline(ctx context.Context, pg *Page) (int, error) {
	params, err := pdfParams(PDFOptions{})
	if err != nil {
		return 0, err
	}
	res, err := call(ctx, pg, page.PrintToPDF, params)
	return len(res.Data), err
}

// BenchmarkLargePDF is what the server holds while it prints a document of 60 MB, and how long it takes:
//
//	inline    the document in one message, as the server did before (and held, whole, to send it)
//	buffered  the document read in pieces and held, as it is for base64 and JSON output
//	streamed  the document read in pieces and passed on, as it is for the bytes of a PDF
//
//	go test ./internal/browser -run '^$' -bench LargePDF -benchtime 3x -count 3
func BenchmarkLargePDF(b *testing.B) {
	eng := poolEngine(b, func(c *config.Config) { c.Limits.MaxResponseBodyBytes = 0 })
	pg := benchPage(b, eng, noisePictures(b, 40).URL+"/")
	ctx := context.Background()
	for _, mode := range []string{"inline", "buffered", "streamed"} {
		b.Run(mode, func(b *testing.B) {
			var worst uint64
			var size int
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				peak := peakHeap(func() {
					switch mode {
					case "inline":
						n, err := printInline(ctx, pg)
						if err != nil {
							b.Fatal(err)
						}
						size = n
					case "buffered":
						doc, err := pg.PDF(ctx, PDFOptions{})
						if err != nil {
							b.Fatal(err)
						}
						size = doc.Size
					case "streamed":
						st, err := pg.PDFStream(ctx, PDFOptions{})
						if err != nil {
							b.Fatal(err)
						}
						n, err := st.Copy(ctx, io.Discard)
						_ = st.Close()
						if err != nil {
							b.Fatal(err)
						}
						size = int(n)
					}
				})
				worst = max(worst, peak)
			}
			b.StopTimer()
			b.ReportMetric(float64(size)/1e6, "doc-MB")
			b.ReportMetric(float64(worst)/1e6, "heap-MB")
		})
	}
}

// BenchmarkSmallPDF is what reading a document in pieces costs a document of a few kilobytes, which the browser
// used to send in the answer to the command: a read to have it, a read to know that it ends, and a close.
//
//	go test ./internal/browser -run '^$' -bench SmallPDF -benchtime 200x -count 3
func BenchmarkSmallPDF(b *testing.B) {
	eng := poolEngine(b, func(c *config.Config) {})
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>Report</title></head><body><h1>Report</h1><p>A page of a few lines, which makes a document of a few kilobytes.</p><p>Second paragraph.</p></body></html>`)
	}))
	b.Cleanup(site.Close)
	pg := benchPage(b, eng, site.URL+"/")
	ctx := context.Background()
	for _, mode := range []string{"inline", "buffered", "streamed"} {
		b.Run(mode, func(b *testing.B) {
			var size int
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				switch mode {
				case "inline":
					n, err := printInline(ctx, pg)
					if err != nil {
						b.Fatal(err)
					}
					size = n
				case "buffered":
					doc, err := pg.PDF(ctx, PDFOptions{})
					if err != nil {
						b.Fatal(err)
					}
					size = doc.Size
				case "streamed":
					st, err := pg.PDFStream(ctx, PDFOptions{})
					if err != nil {
						b.Fatal(err)
					}
					doc, whole := st.Whole()
					_ = st.Close()
					if !whole {
						b.Fatal("a small document is not whole")
					}
					size = len(doc)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(size)/1e3, "doc-kB")
		})
	}
}
