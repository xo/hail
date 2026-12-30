package rsync

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"

	"github.com/klauspost/compress/zstd"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lz4"
)

// This file holds the data of a file on the wire: a row of tokens, each one
// data or the number of a block that the receiver has. With -z, the data is
// compressed.

const (
	// chunk is the most data in one token.
	chunk = 32 << 10
	// maxDeflated is the most compressed data after one byte of flags.
	maxDeflated = 1<<14 - 1
)

// The flags of a compressed stream.
const (
	zipEnd      = 0
	zipLong     = 0x20
	zipLongRun  = 0x21
	zipData     = 0x40
	zipToken    = 0x80
	zipTokenRun = 0xc0
)

// tokenWriter sends the data of files.
type tokenWriter interface {
	// literal sends the data p.
	literal(p []byte)
	// block sends the number n of a block, whose data is p.
	block(n int32, p []byte)
	// end ends the file.
	end()
}

// tokenReader reads the data of files.
type tokenReader interface {
	// begin starts a file.
	begin()
	// next returns the next data, which stays good until the next call, or
	// the number of a block. end is true at the end of the file.
	next() (p []byte, n int32, end bool)
	// matched gives the data of the last block, for the ones that need it.
	matched(p []byte)
	close()
}

func (s *session) tokenWriter() tokenWriter {
	switch s.zip {
	case "zstd":
		return newZipWriter(s.conn, newZstdCoder(s.o))
	case "lz4":
		w := newZipWriter(s.conn, &lz4Coder{})
		w.part = lz4Part
		return w
	case "zlib", "zlibx":
		return newZipWriter(s.conn, newFlateCoder(s.o, s.zip == "zlib"))
	}
	return &plainWriter{s.conn}
}

func (s *session) tokenReader() tokenReader {
	switch s.zip {
	case "zstd":
		return &zipReader{c: s.conn, dec: &zstdDecoder{}}
	case "lz4":
		return &zipReader{c: s.conn, dec: &lz4Decoder{}}
	case "zlib", "zlibx":
		return &zipReader{c: s.conn, dec: &flateDecoder{keep: s.zip == "zlib"}}
	}
	return &plainReader{c: s.conn}
}

// plainWriter sends tokens without compression.
type plainWriter struct{ c *conn }

func (w *plainWriter) literal(p []byte) {
	for len(p) > 0 {
		n := min(len(p), chunk)
		w.c.writeInt(int32(n))
		w.c.write(p[:n])
		p = p[n:]
	}
}

func (w *plainWriter) block(n int32, _ []byte) { w.c.writeInt(-(n + 1)) }
func (w *plainWriter) end()                    { w.c.writeInt(0) }

// plainReader reads tokens without compression.
type plainReader struct {
	c    *conn
	left int
}

func (r *plainReader) begin()         { r.left = 0 }
func (r *plainReader) matched([]byte) {}
func (r *plainReader) close()         {}

func (r *plainReader) next() ([]byte, int32, bool) {
	if r.left == 0 {
		n := r.c.readInt()
		switch {
		case n == 0:
			return nil, 0, true
		case n < 0:
			return nil, -(n + 1), false
		}
		r.left = int(n)
	}
	p := r.c.some(r.left)
	r.left -= len(p)
	return p, 0, false
}

// coder compresses data.
type coder interface {
	// begin starts a file.
	begin()
	// add compresses p, and returns what is ready.
	add(p []byte) []byte
	// flush returns the rest, so that the other side can read all of the
	// data so far.
	flush() []byte
	// matched gives data that the other side has.
	matched(p []byte)
}

// zipWriter sends compressed tokens.
type zipWriter struct {
	// part is the most data that code takes at a time.
	part  int
	c     *conn
	code  coder
	fresh bool
	// dirty is true after data that is not flushed.
	dirty bool
	// last is the end of the last run of blocks. from and to hold the run
	// that is open, when open is true.
	last, from, to int32
	open           bool
}

func newZipWriter(c *conn, code coder) *zipWriter {
	return &zipWriter{c: c, code: code, fresh: true, part: chunk}
}

func (w *zipWriter) start() {
	if w.fresh {
		w.fresh, w.last, w.open, w.dirty = false, 0, false, false
		w.code.begin()
	}
}

func (w *zipWriter) send(p []byte) {
	for len(p) > 0 {
		n := min(len(p), maxDeflated)
		w.c.write([]byte{zipData | byte(n>>8), byte(n)})
		w.c.write(p[:n])
		p = p[n:]
	}
}

func (w *zipWriter) literal(p []byte) {
	w.start()
	w.run()
	for len(p) > 0 {
		n := min(len(p), w.part)
		w.send(w.code.add(p[:n]))
		w.dirty = true
		p = p[n:]
	}
}

func (w *zipWriter) block(n int32, p []byte) {
	w.start()
	if w.dirty {
		w.send(w.code.flush())
		w.dirty = false
	}
	if w.open && n == w.to+1 && w.to-w.from < 0xffff {
		w.to = n
	} else {
		w.run()
		w.from, w.to, w.open = n, n, true
	}
	w.code.matched(p)
}

// run sends the run of blocks that is open.
func (w *zipWriter) run() {
	if !w.open {
		return
	}
	w.open = false
	d, more := w.from-w.last, w.to-w.from
	var b []byte
	switch {
	case d >= 0 && d <= 63 && more == 0:
		b = append(b, zipToken|byte(d))
	case d >= 0 && d <= 63:
		b = append(b, zipTokenRun|byte(d))
	case more == 0:
		b = binary.LittleEndian.AppendUint32(append(b, zipLong), uint32(w.from))
	default:
		b = binary.LittleEndian.AppendUint32(append(b, zipLongRun), uint32(w.from))
	}
	if more > 0 {
		b = binary.LittleEndian.AppendUint16(b, uint16(more))
	}
	w.last = w.to
	w.c.write(b)
}

func (w *zipWriter) end() {
	w.start()
	if w.dirty {
		w.send(w.code.flush())
	}
	w.run()
	w.c.writeByte(zipEnd)
	w.fresh = true
}

// flateCoder compresses with deflate. The bytes that end a flush stay out,
// because the receiver knows them.
type flateCoder struct {
	level int
	// keep is true for the old way, in which the blocks that match are a
	// part of the window.
	keep bool
	buf  bytes.Buffer
	w    *flate.Writer
	win  []byte
}

// syncTail is the end of each flush of deflate.
var syncTail = []byte{0, 0, 0xff, 0xff}

func newFlateCoder(o *options, keep bool) *flateCoder {
	level := flate.DefaultCompression
	if o.zipLevelSet {
		level = min(max(o.zipLevel, -1), 9)
	}
	return &flateCoder{level: level, keep: keep}
}

func (f *flateCoder) begin() {
	f.buf.Reset()
	f.win = f.win[:0]
	if f.w == nil {
		f.w, _ = flate.NewWriter(&f.buf, f.level)
		return
	}
	if f.keep {
		// A writer with a dictionary starts with it again.
		f.w, _ = flate.NewWriter(&f.buf, f.level)
		return
	}
	f.w.Reset(&f.buf)
}

func (f *flateCoder) take() []byte {
	p := bytes.Clone(f.buf.Bytes())
	f.buf.Reset()
	return p
}

func (f *flateCoder) add(p []byte) []byte {
	_, _ = f.w.Write(p)
	if f.keep {
		f.window(p)
	}
	return f.take()
}

func (f *flateCoder) flush() []byte {
	_ = f.w.Flush()
	return bytes.TrimSuffix(f.take(), syncTail)
}

func (f *flateCoder) matched(p []byte) {
	if !f.keep {
		return
	}
	f.window(p)
	// The writer has no way to add data to its window. A new one starts
	// with the window as its dictionary. The stream is at the end of a
	// byte here, so its blocks go on after those of the old one.
	f.w, _ = flate.NewWriterDict(&f.buf, f.level, f.win)
}

// window keeps the last 32 KiB of the data.
func (f *flateCoder) window(p []byte) { f.win = keepLast(f.win, p, 32<<10) }

// keepLast adds p to win and cuts it to its last size bytes.
func keepLast(win, p []byte, size int) []byte {
	if len(p) >= size {
		return append(win[:0], p[len(p)-size:]...)
	}
	if n := len(win) + len(p) - size; n > 0 {
		win = win[:copy(win, win[n:])]
	}
	return append(win, p...)
}

// zstdCoder compresses all files as one stream of zstd.
type zstdCoder struct {
	buf bytes.Buffer
	w   *zstd.Encoder
}

func newZstdCoder(o *options) *zstdCoder {
	z := &zstdCoder{}
	level := zstd.SpeedDefault
	if o.zipLevelSet {
		level = zstd.EncoderLevelFromZstd(o.zipLevel)
	}
	z.w, _ = zstd.NewWriter(&z.buf, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(level), zstd.WithEncoderCRC(false),
		zstd.WithWindowSize(2<<20))
	return z
}

func (z *zstdCoder) begin()         {}
func (z *zstdCoder) matched([]byte) {}

func (z *zstdCoder) take() []byte {
	p := bytes.Clone(z.buf.Bytes())
	z.buf.Reset()
	return p
}

func (z *zstdCoder) add(p []byte) []byte {
	_, _ = z.w.Write(p)
	return z.take()
}

func (z *zstdCoder) flush() []byte {
	_ = z.w.Flush()
	return z.take()
}

// lz4Coder compresses each chunk as a block of its own.
type lz4Coder struct {
	w   lz4.BlockWriter
	buf []byte
}

func (l *lz4Coder) begin()         {}
func (l *lz4Coder) matched([]byte) {}
func (l *lz4Coder) flush() []byte  { return nil }

// lz4Part is the most data in one block, so that a block that does not
// compress fits after one byte of flags.
const lz4Part = 16000

func (l *lz4Coder) add(p []byte) []byte {
	l.buf = l.w.Append(l.buf[:0], p)
	return l.buf
}

// decoder takes compressed data apart.
type decoder interface {
	begin()
	// data starts to read the compressed data that src gives.
	data(src *zipSource)
	// read returns more data, or nil when the data of src is at its end.
	read() []byte
	matched(p []byte)
}

// zipSource gives the compressed data between two other tokens. The data of
// one run can come in many parts.
type zipSource struct {
	c *conn
	// left is the rest of the part that is open.
	left int
	// flag is the token after the data, when done is true.
	flag byte
	done bool
	one  [1]byte
}

// errPause is the error of a read after the end of the data. The stream goes
// on later.
var errPause = errors.New("no more data for now")

// more reports whether there is more data. It reads the next flag when the
// part is at its end.
func (z *zipSource) more() bool {
	for z.left == 0 && !z.done {
		f := z.c.readByte()
		if f&0xc0 != zipData {
			z.flag, z.done = f, true
			break
		}
		z.left = int(f&0x3f)<<8 | int(z.c.readByte())
	}
	return !z.done
}

func (z *zipSource) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !z.more() {
		return 0, errPause
	}
	b := z.c.some(min(z.left, len(p)))
	z.left -= len(b)
	return copy(p, b), nil
}

func (z *zipSource) ReadByte() (byte, error) {
	if _, err := z.Read(z.one[:]); err != nil {
		return 0, err
	}
	return z.one[0], nil
}

// zipReader reads compressed tokens.
type zipReader struct {
	c   *conn
	dec decoder
	src zipSource
	// inData is true while dec has data.
	inData bool
	// token is the last block, and run the number of blocks after it.
	token int32
	run   int
}

func (r *zipReader) begin() {
	r.src = zipSource{c: r.c, done: true}
	r.inData, r.token, r.run = false, 0, 0
	r.dec.begin()
}

func (r *zipReader) matched(p []byte) { r.dec.matched(p) }

func (r *zipReader) close() {
	if d, ok := r.dec.(*zstdDecoder); ok {
		d.close()
	}
}

func (r *zipReader) next() ([]byte, int32, bool) {
	if r.run > 0 {
		r.run--
		r.token++
		return nil, r.token, false
	}
	flag, have := byte(0), false
	if r.inData {
		if p := r.dec.read(); p != nil {
			return p, 0, false
		}
		r.inData = false
		flag, have = r.src.flag, true
	}
	if !have {
		flag = r.c.readByte()
	}
	if flag&0xc0 == zipData {
		r.src = zipSource{c: r.c, left: int(flag&0x3f)<<8 | int(r.c.readByte())}
		r.inData = true
		r.dec.data(&r.src)
		return r.next()
	}
	return r.other(flag)
}

// other reads a token that is no data.
func (r *zipReader) other(flag byte) ([]byte, int32, bool) {
	run := false
	switch {
	case flag == zipEnd:
		return nil, 0, true
	case flag&0x80 != 0:
		r.token += int32(flag & 0x3f)
		run = flag&0x40 != 0
	case flag == zipLong || flag == zipLongRun:
		r.token = r.c.readInt()
		run = flag == zipLongRun
	default:
		failf(exitStream, "wrong flag %#x in compressed data", flag)
	}
	if run {
		r.run = r.c.readShort()
	}
	if r.token < 0 {
		failf(exitStream, "wrong block %d in compressed data", r.token)
	}
	return nil, r.token, false
}

// flateDecoder reads deflate.
type flateDecoder struct {
	// keep is true when the blocks that match are a part of the window.
	keep bool
	r    io.ReadCloser
	win  []byte
	src  flateSource
	buf  [chunk]byte
}

// flateSource adds the end of a flush to the data of a zipSource.
type flateSource struct {
	src  *zipSource
	tail []byte
}

func (f *flateSource) Read(p []byte) (int, error) {
	if f.src.more() {
		return f.src.Read(p)
	}
	if len(f.tail) == 0 {
		return 0, errPause
	}
	n := copy(p, f.tail)
	f.tail = f.tail[n:]
	return n, nil
}

func (f *flateSource) ReadByte() (byte, error) {
	var b [1]byte
	n, err := f.Read(b[:])
	if n == 0 && err == nil {
		err = errPause
	}
	return b[0], err
}

func (d *flateDecoder) begin() { d.win = d.win[:0] }

func (d *flateDecoder) data(src *zipSource) {
	d.src = flateSource{src: src, tail: syncTail}
	// The stream is at the end of a byte after each flush, so a new reader
	// goes on with the window of the old one.
	if d.r == nil {
		d.r = flate.NewReaderDict(&d.src, d.win)
		return
	}
	if err := d.r.(flate.Resetter).Reset(&d.src, d.win); err != nil {
		failf(exitStream, "reading compressed data: %v", err)
	}
}

func (d *flateDecoder) read() []byte {
	n, err := d.r.Read(d.buf[:])
	if n > 0 {
		d.win = keepLast(d.win, d.buf[:n], 32<<10)
		return d.buf[:n]
	}
	if !errors.Is(err, errPause) {
		failf(exitStream, "reading compressed data: %v", err)
	}
	return nil
}

func (d *flateDecoder) matched(p []byte) {
	if d.keep {
		d.win = keepLast(d.win, p, 32<<10)
	}
}

// zstdDecoder reads one stream of zstd for all files. The library asks for
// more input only when it has no output left, but it cannot go on after an
// input that ends. So it runs in a task of its own, which waits in the read
// of the input while other tokens pass. Only one of the two goroutines runs
// at a time.
type zstdDecoder struct {
	src    *zipSource
	resume chan struct{}
	out    chan zstdPart
}

// zstdPart is data of the task, or the news that it needs more input.
type zstdPart struct {
	p     []byte
	pause bool
	err   error
}

// maxZstdWindow is the largest window that a sender can ask for, the one of
// the highest level of zstd.
const maxZstdWindow = 128 << 20

func (d *zstdDecoder) begin()         {}
func (d *zstdDecoder) matched([]byte) {}

func (d *zstdDecoder) data(src *zipSource) {
	d.src = src
	if d.resume == nil {
		d.resume, d.out = make(chan struct{}), make(chan zstdPart)
		applet.Go(d.run)
	}
}

// close ends the task.
func (d *zstdDecoder) close() {
	if d.resume != nil {
		close(d.resume)
		d.resume = nil
	}
}

func (d *zstdDecoder) read() []byte {
	d.resume <- struct{}{}
	part := <-d.out
	if part.err != nil {
		d.resume = nil
		fail(part.err)
	}
	return part.p
}

// run is the task. It gives one part for each value of resume.
func (d *zstdDecoder) run() {
	resume, out := d.resume, d.out
	if _, ok := <-resume; !ok {
		return
	}
	stopped := false
	err := guard(func() {
		r, err := zstd.NewReader(&zstdInput{d, resume, &stopped}, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(maxZstdWindow), zstd.WithDecoderLowmem(true))
		if err != nil {
			failf(exitStream, "reading compressed data: %v", err)
		}
		defer r.Close()
		buf := make([]byte, chunk)
		for {
			n, err := r.Read(buf)
			switch {
			case stopped:
				return
			case n > 0:
				out <- zstdPart{p: buf[:n]}
				if _, ok := <-resume; !ok {
					stopped = true
					return
				}
			case err != nil:
				failf(exitStream, "reading compressed data: %v", err)
			}
		}
	})
	if err != nil && !stopped {
		out <- zstdPart{err: err}
	}
}

// zstdInput is the input of the library.
type zstdInput struct {
	d       *zstdDecoder
	resume  <-chan struct{}
	stopped *bool
}

func (z *zstdInput) Read(p []byte) (int, error) {
	for !z.d.src.more() {
		z.d.out <- zstdPart{pause: true}
		if _, ok := <-z.resume; !ok {
			*z.stopped = true
			return 0, io.EOF
		}
	}
	return z.d.src.Read(p)
}

// lz4Decoder reads one block for each part of the data.
type lz4Decoder struct {
	src *zipSource
	in  [maxDeflated]byte
	out [64 << 10]byte
}

func (d *lz4Decoder) begin()              {}
func (d *lz4Decoder) matched([]byte)      {}
func (d *lz4Decoder) data(src *zipSource) { d.src = src }

func (d *lz4Decoder) read() []byte {
	for d.src.more() {
		p := d.in[:d.src.left]
		if _, err := io.ReadFull(d.src, p); err != nil {
			failf(exitStream, "reading compressed data: %v", err)
		}
		n, ok := lz4.DecodeBlock(d.out[:], p)
		if !ok {
			failf(exitStream, "reading compressed data: wrong block of lz4")
		}
		if n > 0 {
			return d.out[:n]
		}
	}
	return nil
}
