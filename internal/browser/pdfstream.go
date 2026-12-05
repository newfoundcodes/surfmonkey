package browser

import (
	"bytes"
	"context"
	"io"
	"sync"
	"time"

	cdpio "github.com/chromedp/cdproto/io"
)

// pdfChunkBytes is how much of a printed document is asked of the browser in one read. Each read is a round trip, and
// what it brings is in memory twice for a moment, as the text that the browser sent and as the bytes decoded from it,
// so the size trades round trips (a 60 MB document is 120 of them) against memory. Reading 62 MB in pieces of 256 KiB,
// 1 MiB and 4 MiB took the same time, and held 28, 33 and 52 MB more than before the read; in one message the
// same document held 230 to 370 MB.
const pdfChunkBytes = 512 << 10

// Streamable reports whether the document can be handed over as the browser delivers it. A document that gets
// metadata or is described is changed or read as a whole, so it is not.
func (o PDFOptions) Streamable() bool {
	return (o.Metadata == nil || o.Metadata.IsZero()) && !o.Info
}

// readPDF reads a document that the browser holds in a stream, a piece at a time, and closes the stream. At most max
// bytes are held (0 holds all there is); the document that is larger is not read to its end, and the stream is
// closed.
func (p *Page) readPDF(ctx context.Context, handle cdpio.StreamHandle, max int64) ([]byte, error) {
	defer p.closeStream(ctx, handle)
	var buf []byte
	for {
		res, err := call(ctx, p, cdpio.Read, cdpio.ReadParams{Handle: handle, Size: pdfChunkBytes})
		if err != nil {
			return nil, p.streamReadError(ctx, err)
		}
		if buf == nil {
			// The first piece is the start of the document, as it is: a document that is one piece is not copied.
			buf = res.Data
		} else {
			buf = append(buf, res.Data...)
		}
		if max > 0 && int64(len(buf)) > max {
			return nil, p.tooLarge(max)
		}
		if res.EOF {
			return buf, nil
		}
	}
}

// streamReadError is the error of a read of a stream that failed. The server made the stream and the handle is its
// own, so a browser that refuses it (it was closed, or its page went away) has not been handed a bad argument by the
// client, which is what that answer means for every other command.
func (p *Page) streamReadError(ctx context.Context, err error) error {
	wrapped := WrapError(CodeProtocol, err, "read pdf")
	if wrapped.Code == CodeInvalidArgument {
		wrapped.Code = CodeProtocol
	}
	return p.classify(ctx, ctx, 0, wrapped)
}

// tooLarge is the error for a capture that is larger than what the server holds in memory for a response.
func (p *Page) tooLarge(max int64) error {
	e := NewError(CodeCaptureTooLarge, "the document is larger than limits.maxResponseBodyBytes (%d bytes) and has to be held in memory because of how it is asked for; ask for binary output, without metadata and info, which is sent as it is read and has no such limit, or raise the limit", max)
	e.Details = map[string]any{"limit": max, "limitName": "limits.maxResponseBodyBytes"}
	return e
}

// closeStream releases a stream of the browser. The context of the caller may be the reason that nobody reads it
// any more, so the close has a short one of its own.
func (p *Page) closeStream(ctx context.Context, handle cdpio.StreamHandle) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = call(cctx, p, cdpio.Close, cdpio.CloseParams{Handle: handle})
}

// PDFStream is a document that the browser has printed and that is read as it is passed on. Most documents are small,
// and the browser has delivered all of them by the time the first piece is read: Whole has those, to be sent like any
// other capture. The others are copied piece by piece with Copy, so that the server holds a piece and not the
// document.
type PDFStream struct {
	// Meta describes the document: its type, address and title. Data is empty and Size is the number of bytes
	// that have been read from the browser.
	Meta Capture

	p      *Page
	handle cdpio.StreamHandle

	mu     sync.Mutex
	first  [][]byte // what has been read already, in the order it was read
	more   bool     // the browser has more than that
	closed bool
}

// maxFirstReads bounds how many reads it takes to have the first piece of a document, for a browser that answers
// with less than what it was asked for.
const maxFirstReads = 8

// pdfStreamTraced prints the page like pdfTraced, and returns the document unread, but for its first piece. A
// document that gets metadata or is described (PDFOptions.Streamable) is not for a stream and is refused.
func (p *Page) pdfStreamTraced(ctx context.Context, o PDFOptions) (*PDFStream, error) {
	if !o.Streamable() {
		return nil, NewError(CodeInvalidArgument, "a document with metadata or info is changed or read as a whole and cannot be streamed")
	}
	pr, err := p.printPDF(ctx, o)
	if err != nil {
		return nil, err
	}
	s := &PDFStream{p: p, handle: pr.handle}
	s.Meta = Capture{ContentType: "application/pdf", Extension: "pdf", DurationMs: time.Since(pr.start).Milliseconds(), URL: pr.url, Title: pr.title}
	p.engine.Stats.PDFs.Add(1)
	if pr.handle == "" {
		// A browser that did not offer a stream sent the document itself.
		if len(pr.data) > 0 {
			s.first = [][]byte{pr.data}
		}
		s.closed = true
		return s, nil
	}
	// The first piece is read now, so that a document that could not be read fails here, before the caller has
	// said anything to its client; and so that a small one is known to be small. The browser says that a document
	// has ended with a read that brings nothing, so a document that is shorter than a piece is known to be whole
	// by the read after the one that brought it.
	var held int
	s.more = true
	for reads := 0; s.more && held < pdfChunkBytes && reads < maxFirstReads; reads++ {
		res, err := call(ctx, p, cdpio.Read, cdpio.ReadParams{Handle: pr.handle, Size: pdfChunkBytes})
		if err != nil {
			p.closeStream(ctx, pr.handle)
			return nil, p.streamReadError(ctx, err)
		}
		if len(res.Data) > 0 {
			s.first = append(s.first, res.Data)
			held += len(res.Data)
		}
		s.more = !res.EOF
	}
	if !s.more {
		p.closeStream(ctx, pr.handle)
		s.closed = true
	}
	return s, nil
}

// Whole returns the document when all of it has been read already, and reports false when there is more to read. The
// document it returns is complete, and the stream needs only to be closed.
func (s *PDFStream) Whole() ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.more {
		return nil, false
	}
	doc := bytes.Join(s.first, nil)
	s.first = nil
	s.Meta.Size = len(doc)
	s.Meta.Data = doc
	s.p.engine.Stats.BytesCaptured.Add(int64(len(doc)))
	return doc, true
}

// Copy writes the document to w, a piece at a time, and returns the number of bytes written. The context bounds the
// reads from the browser and nothing else: when the caller wants the write to give up, w has to.
func (s *PDFStream) Copy(ctx context.Context, w io.Writer) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	defer func() {
		s.Meta.Size = int(n)
		s.p.engine.Stats.BytesCaptured.Add(n)
	}()
	write := func(b []byte) error {
		m, err := w.Write(b)
		n += int64(m)
		return err
	}
	for len(s.first) > 0 {
		piece := s.first[0]
		s.first = s.first[1:]
		if err := write(piece); err != nil {
			return n, err
		}
	}
	for s.more {
		res, err := call(ctx, s.p, cdpio.Read, cdpio.ReadParams{Handle: s.handle, Size: pdfChunkBytes})
		if err != nil {
			return n, s.p.streamReadError(ctx, err)
		}
		s.more = !res.EOF
		if err := write(res.Data); err != nil {
			return n, err
		}
	}
	s.closeLocked()
	return n, nil
}

// Close releases the document in the browser. It is safe to call more than once, and after Copy.
func (s *PDFStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeLocked()
	return nil
}

func (s *PDFStream) closeLocked() {
	if !s.closed {
		s.closed = true
		s.p.closeStream(context.Background(), s.handle)
	}
}
