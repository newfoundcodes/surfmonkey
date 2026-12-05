package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cdpio "github.com/chromedp/cdproto/io"

	"github.com/newfoundcodes/surfmonkey/internal/pdfx"
)

// noisePictures serves a page of n pictures of random pixels, each of which a document holds as it is: a document of
// n of them is about n × 1.5 MB, and the browser delivers it in many pieces.
func noisePictures(t testing.TB, n int) *httptest.Server {
	t.Helper()
	rnd := rand.New(rand.NewSource(7))
	img := image.NewNRGBA(image.Rect(0, 0, 1000, 520))
	for i := range img.Pix {
		img.Pix[i] = uint8(rnd.Intn(256))
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var enc bytes.Buffer
	if err := png.Encode(&enc, img); err != nil {
		t.Fatal(err)
	}
	pic := enc.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/pic/") {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pic)
			return
		}
		var page strings.Builder
		page.WriteString(`<!doctype html><html><head><title>Pictures</title></head><body style="margin:0">`)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&page, `<img src="/pic/%d.png" style="width:100%%;display:block">`, i)
		}
		page.WriteString(`</body></html>`)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(page.String()))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// loadedPage opens a page of a new session on the address.
func loadedPage(t *testing.T, eng *Engine, url string) *Page {
	t.Helper()
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: url, WaitUntil: "load"}); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	return pg
}

// pieceWriter keeps what is written to it and the size of every write.
type pieceWriter struct {
	buf    bytes.Buffer
	pieces []int
	// failAfter, when it is not zero, is the number of bytes after which a write fails.
	failAfter int
}

var errWriterGone = errors.New("the reader went away")

func (w *pieceWriter) Write(b []byte) (int, error) {
	if w.failAfter > 0 && w.buf.Len()+len(b) > w.failAfter {
		return 0, errWriterGone
	}
	w.pieces = append(w.pieces, len(b))
	return w.buf.Write(b)
}

func TestPDFOptionsStreamable(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts PDFOptions
		want bool
	}{
		{"defaults", PDFOptions{}, true},
		{"layout only", PDFOptions{Format: "A4", Landscape: true, Margin: "10mm", PageRanges: "1-2", Tagged: true, Outline: true}, true},
		{"empty metadata", PDFOptions{Metadata: &pdfx.Metadata{}}, true},
		{"metadata", PDFOptions{Metadata: &pdfx.Metadata{Title: "Report"}}, false},
		{"info", PDFOptions{Info: true}, false},
		{"metadata and info", PDFOptions{Info: true, Metadata: &pdfx.Metadata{Author: "A"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.opts.Streamable(); got != tc.want {
				t.Errorf("Streamable() = %v, want %v", got, tc.want)
			}
		})
	}
}

// A document of many megabytes arrives in pieces no larger than the size that is asked for, and the pieces
// together are the document: a valid one, with the pages of the same page printed in one piece.
func TestIntegrationPDFStreamIsTheDocumentInPieces(t *testing.T) {
	eng := testEngine(t)
	site := noisePictures(t, 4)
	pg := loadedPage(t, eng, site.URL+"/")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	printed, err := pg.PDF(ctx, PDFOptions{Info: true})
	if err != nil {
		t.Fatalf("pdf: %v", err)
	}
	if printed.Size < 3<<20 {
		t.Fatalf("the document of the pictures is %d bytes, and the test needs one of several megabytes", printed.Size)
	}

	statsBefore, bytesBefore := eng.Stats.PDFs.Load(), eng.Stats.BytesCaptured.Load()
	st, err := pg.PDFStream(ctx, PDFOptions{})
	if err != nil {
		t.Fatalf("pdf stream: %v", err)
	}
	defer st.Close()
	if _, whole := st.Whole(); whole {
		t.Fatalf("a document of %d bytes was in the first piece", printed.Size)
	}
	var w pieceWriter
	n, err := st.Copy(ctx, &w)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if int(n) != w.buf.Len() || st.Meta.Size != w.buf.Len() {
		t.Errorf("Copy returned %d and Meta.Size is %d, and %d bytes were written", n, st.Meta.Size, w.buf.Len())
	}
	if len(w.pieces) < 3 {
		t.Errorf("the document came in %d piece(s)", len(w.pieces))
	}
	for i, size := range w.pieces {
		if size > pdfChunkBytes {
			t.Errorf("piece %d is %d bytes, and a piece is at most %d", i, size, pdfChunkBytes)
		}
	}
	doc := w.buf.Bytes()
	if !bytes.HasPrefix(doc, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimRight(doc, "\r\n"), []byte("%%EOF")) {
		t.Fatalf("the document does not start with %%PDF- and end with %%%%EOF: it starts %q and ends %q", doc[:8], doc[len(doc)-8:])
	}
	info, err := pdfx.Describe(ctx, doc)
	if err != nil {
		t.Fatalf("describe the streamed document: %v", err)
	}
	if info.Pages != printed.Pages || info.Pages < 2 {
		t.Errorf("the streamed document has %d pages, the one printed whole has %d", info.Pages, printed.Pages)
	}
	// Two prints of a page are not the same bytes (the document carries the time it was made), but the size of one
	// is the size of the other to a fraction.
	if diff := float64(len(doc)-printed.Size) / float64(printed.Size); diff > 0.02 || diff < -0.02 {
		t.Errorf("the streamed document is %d bytes and the one printed whole %d", len(doc), printed.Size)
	}
	if st.Meta.ContentType != "application/pdf" || st.Meta.Extension != "pdf" || st.Meta.URL != site.URL+"/" || st.Meta.Title != "Pictures" {
		t.Errorf("Meta describes the document as %+v", st.Meta)
	}
	if got := eng.Stats.PDFs.Load() - statsBefore; got != 1 {
		t.Errorf("the print counts as %d pdfs, and a stream is one", got)
	}
	if got := eng.Stats.BytesCaptured.Load() - bytesBefore; got != int64(len(doc)) {
		t.Errorf("%d bytes are counted as captured, and the stream carried %d", got, len(doc))
	}
	if err := st.Close(); err != nil {
		t.Errorf("close after copy: %v", err)
	}
}

// A page of a few lines is a document of a few kilobytes, which is in the first piece and is the document as it is:
// it does not have to be copied, and it is complete.
func TestIntegrationPDFStreamOfASmallDocumentIsWhole(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/", WaitUntil: "load"}); err != nil {
		t.Fatal(err)
	}
	before := eng.Stats.BytesCaptured.Load()
	st, err := pg.PDFStream(ctx, PDFOptions{})
	if err != nil {
		t.Fatalf("pdf stream: %v", err)
	}
	defer st.Close()
	doc, whole := st.Whole()
	if !whole {
		t.Fatal("a small document was not whole in the first piece")
	}
	if !bytes.HasPrefix(doc, []byte("%PDF-")) || st.Meta.Size != len(doc) || !bytes.Equal(st.Meta.Data, doc) {
		t.Errorf("the document is %d bytes (Meta.Size %d) and starts %q", len(doc), st.Meta.Size, doc[:5])
	}
	if got := eng.Stats.BytesCaptured.Load() - before; got != int64(len(doc)) {
		t.Errorf("%d bytes are counted as captured, and the document is %d", got, len(doc))
	}
	// The same document can still be copied: a caller that does not ask what it is gets it all the same.
	st2, err := pg.PDFStream(ctx, PDFOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	var w pieceWriter
	if n, err := st2.Copy(ctx, &w); err != nil || int(n) != w.buf.Len() || !bytes.HasPrefix(w.buf.Bytes(), []byte("%PDF-")) {
		t.Errorf("copy of a small document: %d, %v, %q", n, err, w.buf.Bytes()[:min(5, w.buf.Len())])
	}
	if len(w.pieces) != 1 {
		t.Errorf("a small document is one piece, and it came in %d", len(w.pieces))
	}
}

// Metadata and info change the document or read all of it, so a document that gets them is not for a stream.
func TestIntegrationPDFStreamRefusesWhatIsChangedAsAWhole(t *testing.T) {
	eng := testEngine(t)
	srv := testServer(t)
	_, pg := newTestPage(t, eng)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := pg.Navigate(ctx, NavigateOptions{URL: srv.URL + "/", WaitUntil: "load"}); err != nil {
		t.Fatal(err)
	}
	for name, opts := range map[string]PDFOptions{
		"info":     {Info: true},
		"metadata": {Metadata: &pdfx.Metadata{Title: "Report"}},
	} {
		t.Run(name, func(t *testing.T) {
			st, err := pg.PDFStream(ctx, opts)
			if st != nil {
				_ = st.Close()
				t.Fatal("a stream was returned")
			}
			if e := AsError(err); e == nil || e.Code != CodeInvalidArgument || !strings.Contains(e.Message, "streamed") {
				t.Fatalf("error %v, want invalid_argument that says the document cannot be streamed", err)
			}
		})
	}
}

// A document that has to be held in memory is held up to limits.maxResponseBodyBytes; a larger one is refused with
// its own error, and a document that is sent as it is read is not bounded by it.
func TestIntegrationPDFHeldInMemoryHasALimit(t *testing.T) {
	eng := testEngine(t)
	const limit = 1 << 20
	l := *eng.lim()
	l.MaxResponseBodyBytes = limit
	eng.SetLimits(l)

	big := loadedPage(t, eng, noisePictures(t, 4).URL+"/")
	small := loadedPage(t, eng, testServer(t).URL+"/")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	_, err := big.PDF(ctx, PDFOptions{})
	e := AsError(err)
	if e == nil || e.Code != CodeCaptureTooLarge || e.HTTPStatus() != http.StatusRequestEntityTooLarge {
		t.Fatalf("a document of several megabytes under a limit of %d bytes: %v, want capture_too_large (413)", limit, err)
	}
	if d, _ := e.Details.(map[string]any); d["limit"] != int64(limit) || d["limitName"] != "limits.maxResponseBodyBytes" {
		t.Errorf("details %v do not name the limit", e.Details)
	}
	if !strings.Contains(e.Message, "without metadata and info") {
		t.Errorf("the message does not say how to get the document: %q", e.Message)
	}
	// The same document, with metadata, is held to read it, and so it is refused too.
	if _, err := big.PDF(ctx, PDFOptions{Metadata: &pdfx.Metadata{Title: "t"}}); AsError(err) == nil || AsError(err).Code != CodeCaptureTooLarge {
		t.Errorf("a large document with metadata: %v", err)
	}

	// A stream is not held, so there is nothing to bound.
	st, err := big.PDFStream(ctx, PDFOptions{})
	if err != nil {
		t.Fatalf("stream of the same document: %v", err)
	}
	defer st.Close()
	var w pieceWriter
	if n, err := st.Copy(ctx, &w); err != nil || n <= limit {
		t.Fatalf("copy: %d bytes, %v; a stream is bigger than the limit that bounds what is held", n, err)
	}

	// A small document is under the limit, and so is whatever is asked of it.
	doc, err := small.PDF(ctx, PDFOptions{Info: true, Metadata: &pdfx.Metadata{Title: "t"}})
	if err != nil {
		t.Fatalf("a small document under the limit: %v", err)
	}
	if doc.Size == 0 || doc.Size > limit || doc.Pages < 1 || doc.Info == nil || doc.Info.Title != "t" {
		t.Fatalf("a small document under the limit is %d bytes and %d pages, and its info is %+v", doc.Size, doc.Pages, doc.Info)
	}

	// A limit of zero holds everything.
	l.MaxResponseBodyBytes = 0
	eng.SetLimits(l)
	if doc, err := big.PDF(ctx, PDFOptions{}); err != nil || doc.Size <= limit {
		t.Fatalf("with no limit: %v", err)
	}
}

// A document that is refused for its size is not read to its end, and the stream that the browser holds for it is
// released at once, not when the page goes away.
func TestIntegrationPDFCapReleasesTheStream(t *testing.T) {
	eng := testEngine(t)
	pg := loadedPage(t, eng, noisePictures(t, 4).URL+"/")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	printed, err := pg.printPDF(ctx, PDFOptions{})
	if err != nil {
		t.Fatalf("print: %v", err)
	}
	if printed.handle == "" {
		t.Fatal("the browser did not offer a stream")
	}
	if _, err := pg.readPDF(ctx, printed.handle, 1<<20); AsError(err) == nil || AsError(err).Code != CodeCaptureTooLarge {
		t.Fatalf("read of a document over the limit: %v", err)
	}
	if _, err := call(ctx, pg, cdpio.Read, cdpio.ReadParams{Handle: printed.handle, Size: 1}); err == nil {
		t.Fatal("the stream of a refused document can still be read: it was not closed")
	}

	// And the same when the document is read to its end: it is closed as well.
	printed, err = pg.printPDF(ctx, PDFOptions{})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := pg.readPDF(ctx, printed.handle, 0)
	if err != nil || !bytes.HasPrefix(doc, []byte("%PDF-")) {
		t.Fatalf("read without a limit: %d bytes, %v", len(doc), err)
	}
	if _, err := call(ctx, pg, cdpio.Read, cdpio.ReadParams{Handle: printed.handle, Size: 1}); err == nil {
		t.Fatal("the stream of a document that was read can still be read: it was not closed")
	}
}

// What goes wrong while a document is copied is reported to the caller as it is: the writer that gave up, the
// browser that did not answer.
func TestIntegrationPDFStreamFailures(t *testing.T) {
	eng := testEngine(t)
	pg := loadedPage(t, eng, noisePictures(t, 4).URL+"/")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	t.Run("the writer fails", func(t *testing.T) {
		st, err := pg.PDFStream(ctx, PDFOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		w := pieceWriter{failAfter: 2 * pdfChunkBytes}
		n, err := st.Copy(ctx, &w)
		if !errors.Is(err, errWriterGone) {
			t.Fatalf("error %v, want the one of the writer", err)
		}
		if int(n) != w.buf.Len() || n == 0 || n > 2*pdfChunkBytes {
			t.Errorf("%d bytes were reported as written, and the writer holds %d", n, w.buf.Len())
		}
		if st.Meta.Size != int(n) {
			t.Errorf("Meta.Size is %d, and %d bytes were written", st.Meta.Size, n)
		}
	})

	t.Run("the browser stops answering", func(t *testing.T) {
		st, err := pg.PDFStream(ctx, PDFOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		// The stream is closed behind the back of the reader, as it is when the page that holds it goes.
		pg.closeStream(ctx, st.handle)
		var w pieceWriter
		n, err := st.Copy(ctx, &w)
		if e := AsError(err); e == nil || e.Code != CodeProtocol {
			t.Fatalf("error %v, want a protocol error", err)
		}
		if n == 0 || n > pdfChunkBytes {
			t.Errorf("%d bytes were written before the failure, and the first piece is up to %d", n, pdfChunkBytes)
		}
	})
}
