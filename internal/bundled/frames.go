package bundled

// The archive format.
//
// bundle.tar.zst is the tar stream of the browser's files compressed with
// zstd. A single zstd frame depends on everything before it, so it can only
// be decoded on one core, and decoding was most of the time a first start
// spent unpacking. The archive is therefore written as a series of
// independent frames that each hold the same amount of the tar stream
// (DefaultFrameBytes, the last one less), and the frames are decoded on
// several cores at once. A frame table in a skippable frame at the end of the
// archive records the compressed and the decoded size of every frame:
//
//	frame 0 | frame 1 | … | frame n-1 | skippable frame { n × (compressed, decoded), n, "SMF1" }
//
// Every number is a little endian uint32. The table is the last thing in the
// file, so the packer writes the archive in one pass without knowing the
// sizes in advance, and the table is covered by the archive checksum like
// everything else.
//
// The archive stays an ordinary zstd stream. A decoder that does not know the
// table skips the skippable frame and joins the frames, so
// `zstd -dc bundle.tar.zst | tar -t` lists the files, and an archive without
// a table (one frame, as the first releases wrote it) is read the same way on
// one core. Independent frames cost compression: the encoder cannot match
// against data in an earlier frame (about 2 % at 16 MiB).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"

	"github.com/klauspost/compress/zstd"
)

const (
	// DefaultFrameBytes is the amount of tar stream in one frame. Larger
	// frames compress better and parallelise less: with 16 MiB the archive of
	// the browser is about 2 % larger than one frame and unpacks in about
	// half the time on two cores.
	DefaultFrameBytes = 16 << 20

	minFrameBytes = 1 << 10  // the smallest window zstd has
	maxFrameBytes = 64 << 20 // the largest decoded frame the reader accepts
	maxFrames     = 1 << 14

	skippableMagic uint32 = 0x184D2A5E // the first of the 16 skippable frame magic numbers is 0x184D2A50
	frameTag              = "SMF1"     // ends the frame table: Surfmonkey frames, version 1
	tableTrailer          = 8          // the entry count and the tag
)

// frameSpan locates one frame of an archive.
type frameSpan struct {
	off  int // where the frame starts in the archive
	size int // compressed bytes
	raw  int // decoded bytes
}

// parseFrameTable returns the frames of an archive that carries a frame
// table. It reports false, without an error, for an archive that does not
// (a plain zstd stream), and an error for a table that cannot be right: the
// frames must follow each other exactly up to the table.
func parseFrameTable(data []byte) ([]frameSpan, bool, error) {
	if len(data) < 8+tableTrailer || string(data[len(data)-len(frameTag):]) != frameTag {
		return nil, false, nil
	}
	count := int64(binary.LittleEndian.Uint32(data[len(data)-tableTrailer:]))
	if count < 1 || count > maxFrames {
		return nil, false, fmt.Errorf("frame table lists %d frames", count)
	}
	payload := int(count)*8 + tableTrailer
	start := len(data) - 8 - payload
	if start < 0 || binary.LittleEndian.Uint32(data[start:]) != skippableMagic || int(binary.LittleEndian.Uint32(data[start+4:])) != payload {
		return nil, false, errors.New("frame table is malformed")
	}
	spans := make([]frameSpan, count)
	off := 0
	for i := range spans {
		e := data[start+8+8*i:]
		size, raw := int(binary.LittleEndian.Uint32(e)), int(binary.LittleEndian.Uint32(e[4:]))
		if size < 1 || size > start-off {
			return nil, false, fmt.Errorf("frame %d claims %d compressed bytes, %d are left", i, size, start-off)
		}
		if raw < 1 || raw > maxFrameBytes {
			return nil, false, fmt.Errorf("frame %d claims %d decoded bytes", i, raw)
		}
		spans[i] = frameSpan{off: off, size: size, raw: raw}
		off += size
	}
	if off != start {
		return nil, false, fmt.Errorf("the frames cover %d of the %d bytes before the table", off, start)
	}
	return spans, true, nil
}

// FrameCount returns how many independent frames an archive is made of: 0 for
// a plain zstd stream, an error for a frame table that cannot be right.
func FrameCount(archive []byte) (int, error) {
	spans, framed, err := parseFrameTable(archive)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	if !framed {
		return 0, nil
	}
	return len(spans), nil
}

// decodedSize is the length of the tar stream the frames hold.
func decodedSize(spans []frameSpan) int64 {
	var n int64
	for _, s := range spans {
		n += int64(s.raw)
	}
	return n
}

// ---------------------------------------------------------------------------
// reading

// frameWorkers is how many frames are decoded at the same time: every core,
// but at least two so that decoding goes on while the reader waits for the
// disk, and at most four, past which the disk is the limit. Tests change it.
var frameWorkers = func() int { return min(max(runtime.GOMAXPROCS(0), 2), 4) }

// frameStream returns the decoded frames one after the other while workers
// decode the ones that follow. At most workers+1 frames are decoded or
// waiting at a time, so it holds about (workers+1) × DefaultFrameBytes.
type frameStream struct {
	data  []byte
	spans []frameSpan
	slots []chan frameResult // one per frame, filled by a worker
	free  chan []byte        // decoded buffers that can be used again
	ahead chan struct{}      // one token per frame decoded or waiting
	stop  chan struct{}
	wg    sync.WaitGroup
	once  sync.Once

	next int    // the frame to be read after the current one
	cur  []byte // what is left of the current frame
	buf  []byte // its buffer
	err  error  // the first error, returned from then on
}

type frameResult struct {
	buf []byte
	err error
}

func newFrameStream(data []byte, spans []frameSpan, workers int) *frameStream {
	workers = max(1, min(workers, len(spans)))
	s := &frameStream{
		data:  data,
		spans: spans,
		slots: make([]chan frameResult, len(spans)),
		free:  make(chan []byte, workers+1),
		ahead: make(chan struct{}, workers+1),
		stop:  make(chan struct{}),
	}
	for i := range s.slots {
		s.slots[i] = make(chan frameResult, 1)
	}
	jobs := make(chan int)
	s.wg.Add(1 + workers)
	go func() {
		defer s.wg.Done()
		defer close(jobs)
		for i := range spans {
			select {
			case s.ahead <- struct{}{}:
			case <-s.stop:
				return
			}
			select {
			case jobs <- i:
			case <-s.stop:
				return
			}
		}
	}()
	for range workers {
		go s.decode(jobs)
	}
	return s
}

// decode is a worker: it decodes the frames it is given into buffers that
// hold exactly what the frame table says.
func (s *frameStream) decode(jobs <-chan int) {
	defer s.wg.Done()
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxFrameBytes))
	if err != nil {
		for i := range jobs {
			s.slots[i] <- frameResult{err: fmt.Errorf("open zstd decoder: %w", err)}
		}
		return
	}
	defer dec.Close()
	for i := range jobs {
		sp := s.spans[i]
		out, err := dec.DecodeAll(s.data[sp.off:sp.off+sp.size], s.buffer(sp.raw))
		switch {
		case err != nil:
			err = fmt.Errorf("frame %d of %d: %w", i+1, len(s.spans), err)
		case len(out) != sp.raw:
			err = fmt.Errorf("frame %d of %d decodes to %d bytes, the frame table says %d", i+1, len(s.spans), len(out), sp.raw)
		}
		s.slots[i] <- frameResult{buf: out, err: err}
	}
}

// buffer returns an empty buffer with room for n bytes, one that was used
// before when there is one.
func (s *frameStream) buffer(n int) []byte {
	select {
	case b := <-s.free:
		if cap(b) >= n {
			return b[:0]
		}
	default:
	}
	return make([]byte, 0, n)
}

func (s *frameStream) Read(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	for len(s.cur) == 0 {
		if s.buf != nil {
			select {
			case s.free <- s.buf:
			default:
			}
			s.buf = nil
			<-s.ahead
		}
		if s.next == len(s.slots) {
			return 0, io.EOF
		}
		r := <-s.slots[s.next]
		s.next++
		if r.err != nil {
			s.err = r.err
			return 0, r.err
		}
		s.buf, s.cur = r.buf, r.buf
	}
	n := copy(p, s.cur)
	s.cur = s.cur[n:]
	return n, nil
}

// Close stops the workers and waits for them.
func (s *frameStream) Close() error {
	s.once.Do(func() { close(s.stop) })
	s.wg.Wait()
	return nil
}

// plainStream reads an archive that is one zstd stream.
type plainStream struct{ *zstd.Decoder }

func (p plainStream) Close() error { p.Decoder.Close(); return nil }

// openArchive returns the tar stream inside an archive. Frames are decoded in
// parallel; an archive without a frame table is decoded as one stream. The
// number of frames is 0 for the latter. limit bounds the tar stream.
func openArchive(data []byte, limit int64) (rd io.ReadCloser, frames int, err error) {
	spans, framed, err := parseFrameTable(data)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	if framed {
		if n := decodedSize(spans); n > limit {
			return nil, 0, fmt.Errorf("%w: the frames hold %d bytes, more than the %d the manifest allows", ErrCorrupt, n, limit)
		}
		return newFrameStream(data, spans, frameWorkers()), len(spans), nil
	}
	dec, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(0))
	if err != nil {
		return nil, 0, fmt.Errorf("open zstd stream: %w", err)
	}
	return plainStream{dec}, 0, nil
}

// ---------------------------------------------------------------------------
// writing

// FrameOptions configure a FrameWriter.
type FrameOptions struct {
	Level       zstd.EncoderLevel // zstd.SpeedDefault when zero
	FrameBytes  int               // tar bytes per frame, DefaultFrameBytes when zero
	Concurrency int               // frames compressed at the same time, one when zero
}

// FrameWriter compresses what it is given into independent zstd frames of a
// fixed size, several at a time, and writes the frame table when it is
// closed. The bytes it writes do not depend on Concurrency: every frame is a
// function of its own input.
type FrameWriter struct {
	w    io.Writer
	enc  *zstd.Encoder
	size int

	buf    []byte // the frame being filled
	free   chan []byte
	queue  chan chan encodedFrame // frames in the order they are written
	done   chan struct{}
	spans  []frameSpan // written by the collector, read after done
	closed bool

	mu  sync.Mutex
	err error
}

type encodedFrame struct {
	data []byte // the compressed frame
	raw  []byte // what it was made from
}

var errAborted = errors.New("archive writer aborted")

// NewFrameWriter returns a FrameWriter that writes to w. Close must be called
// to write the last frame and the table (Abort to give up).
func NewFrameWriter(w io.Writer, o FrameOptions) (*FrameWriter, error) {
	size := o.FrameBytes
	if size == 0 {
		size = DefaultFrameBytes
	}
	if size < minFrameBytes || size > maxFrameBytes {
		return nil, fmt.Errorf("frame size %d out of range (%d to %d bytes)", size, minFrameBytes, maxFrameBytes)
	}
	conc := max(o.Concurrency, 1)
	level := o.Level
	if level == 0 {
		level = zstd.SpeedDefault
	}
	// Frames are encoded one at a time on their own, so a window as large as
	// the frame lets every byte of it be matched against the ones before.
	window := minFrameBytes
	for window < size {
		window <<= 1
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level), zstd.WithWindowSize(window), zstd.WithEncoderConcurrency(conc))
	if err != nil {
		return nil, err
	}
	f := &FrameWriter{w: w, enc: enc, size: size, free: make(chan []byte, conc+2), queue: make(chan chan encodedFrame, conc), done: make(chan struct{})}
	go f.collect()
	return f, nil
}

func (f *FrameWriter) failed() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *FrameWriter) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err == nil {
		f.err = err
	}
}

// collect writes the compressed frames in the order they were handed in.
func (f *FrameWriter) collect() {
	defer close(f.done)
	for res := range f.queue {
		e := <-res
		if f.failed() == nil {
			if _, err := f.w.Write(e.data); err != nil {
				f.fail(err)
			} else {
				f.spans = append(f.spans, frameSpan{size: len(e.data), raw: len(e.raw)})
			}
		}
		select {
		case f.free <- e.raw[:0]:
		default:
		}
	}
}

// Write implements io.Writer.
func (f *FrameWriter) Write(p []byte) (int, error) {
	if f.closed {
		return 0, errors.New("write to a closed archive writer")
	}
	if err := f.failed(); err != nil {
		return 0, err
	}
	n := 0
	for len(p) > 0 {
		if f.buf == nil {
			select {
			case f.buf = <-f.free:
			default:
				f.buf = make([]byte, 0, f.size)
			}
		}
		take := min(f.size-len(f.buf), len(p))
		f.buf = append(f.buf, p[:take]...)
		p, n = p[take:], n+take
		if len(f.buf) == f.size {
			f.submit()
			if err := f.failed(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// submit hands the frame being filled to the encoder. It blocks while as many
// frames as Concurrency allows are waiting to be written.
func (f *FrameWriter) submit() {
	raw := f.buf
	f.buf = nil
	res := make(chan encodedFrame, 1)
	f.queue <- res
	go func() { res <- encodedFrame{data: f.enc.EncodeAll(raw, nil), raw: raw} }()
}

// Close writes the last frame and the frame table.
func (f *FrameWriter) Close() error {
	if f.closed {
		return f.failed()
	}
	f.closed = true
	if len(f.buf) > 0 && f.failed() == nil {
		f.submit()
	}
	f.buf = nil
	close(f.queue)
	<-f.done
	_ = f.enc.Close()
	if err := f.failed(); err != nil {
		return err
	}
	if len(f.spans) == 0 {
		return errors.New("an archive needs at least one byte")
	}
	n := len(f.spans)
	if n > maxFrames {
		return fmt.Errorf("%d frames, a frame table lists %d at most: use larger frames", n, maxFrames)
	}
	// Every number below is at most the size of a frame or the number of
	// frames, which the checks above and the frame size keep far below 4 GiB.
	table := make([]byte, 0, 8+8*n+tableTrailer)
	table = binary.LittleEndian.AppendUint32(table, skippableMagic)
	table = binary.LittleEndian.AppendUint32(table, u32(8*n+tableTrailer))
	for _, s := range f.spans {
		table = binary.LittleEndian.AppendUint32(table, u32(s.size))
		table = binary.LittleEndian.AppendUint32(table, u32(s.raw))
	}
	table = binary.LittleEndian.AppendUint32(table, u32(n))
	table = append(table, frameTag...)
	_, err := f.w.Write(table)
	f.fail(err)
	return err
}

// u32 converts a size that is known to be small.
func u32(n int) uint32 {
	if n < 0 || n > math.MaxUint32 {
		panic(fmt.Sprintf("%d does not fit a frame table entry", n))
	}
	return uint32(n)
}

// Frames returns the number of frames written. It is only meaningful once
// Close returned.
func (f *FrameWriter) Frames() int { return len(f.spans) }

// Abort releases the writer without writing the last frame and the table. It
// does nothing once Close was called.
func (f *FrameWriter) Abort() {
	if f.closed {
		return
	}
	f.fail(errAborted)
	_ = f.Close()
}
