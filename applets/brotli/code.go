package brotli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/andybalholm/brotli"
)

// This file codes the data with the module, and reads and writes what the
// module does not: the comment, which is a block of metadata at the start of
// a stream, and the end of a stream that another one follows.

// maxReadWindow is the largest window that the applet reads. The window grows
// with the data, but a short file can hold much data, so the limit bounds
// the memory for a hostile file. RFC 7932 has windows up to 24 bits.
const maxReadWindow = 28

// bitReader reads the first bits of a stream.
type bitReader struct {
	p   []byte
	pos int
}

// bits reads n bits, the low bit first. It returns false after the end.
func (r *bitReader) bits(n int) (int, bool) {
	if r.pos+n > 8*len(r.p) {
		return 0, false
	}
	v := 0
	for i := range n {
		v |= int(r.p[r.pos>>3]>>(r.pos&7)&1) << i
		r.pos++
	}
	return v, true
}

// window reads the size of the window in bits from the start of a stream, by
// section 9.1 of RFC 7932, and by the format of large windows, RFC 9841. It
// returns 0 for a bad size or a stream that is too short.
func (r *bitReader) window() int {
	for _, f := range []struct{ base, bits int }{{16, 1}, {17, 3}, {8, 3}} {
		n, ok := r.bits(f.bits)
		switch {
		case !ok:
			return 0
		case f.base == 16 && n == 0:
			return 16
		case f.base == 17 && n != 0:
			return 17 + n
		case f.base == 8 && n == 0:
			return 17
		case f.base == 8 && n > 1:
			return 8 + n
		}
	}
	if n, ok := r.bits(1); !ok || n != 0 {
		return 0
	}
	n, _ := r.bits(6)
	return n
}

// metadata reads the header of a block of metadata, and returns the size of
// the data, which starts at the next byte. It returns false for another
// block.
func (r *bitReader) metadata() (int, bool) {
	// ISLAST is 0, MNIBBLES is 3 for metadata, and a bit is reserved.
	if v, ok := r.bits(4); !ok || v != 3<<1 {
		return 0, false
	}
	n, ok := r.bits(2)
	if !ok {
		return 0, false
	}
	size := 0
	if n > 0 {
		v, ok := r.bits(8 * n)
		if !ok {
			return 0, false
		}
		size = v + 1
	}
	if pad, ok := r.bits(-r.pos & 7); !ok || pad != 0 {
		return 0, false
	}
	return size, true
}

// The states of the check of a comment.
const (
	commentGood = iota
	commentBad
	// commentNone says that the stream does not start with a comment.
	commentNone
)

// checkComment compares the comment at the start of a stream with want.
func checkComment(head, want []byte) int {
	r := &bitReader{p: head}
	if r.window() == 0 {
		return commentNone
	}
	size, ok := r.metadata()
	if !ok {
		return commentNone
	}
	got := head[r.pos/8:]
	switch {
	case size != len(want):
		return commentBad
	case len(got) < size && bytes.HasPrefix(want, got):
		// The decoder finds that the data ends early.
		return commentNone
	case !bytes.HasPrefix(got, want):
		return commentBad
	}
	return commentGood
}

// commentBlock returns the start of a stream with the comment. window holds
// the bits of the size of the window, which are the first n bits of a
// stream.
func commentBlock(window byte, n int, comment []byte) []byte {
	// The header of a block with a size of one byte.
	v := uint32(window)&(1<<n-1) | (3<<1|1<<4|uint32(len(comment)-1)<<6)<<n
	out := []byte{byte(v), byte(v >> 8)}
	if n+14 > 16 {
		out = append(out, byte(v>>16))
	}
	return append(out, comment...)
}

// encode compresses src, which has size bytes, or -1.
func (c *coder) encode(w io.Writer, src io.Reader, size int64) error {
	window := c.window
	if window == 0 {
		window = maxWindow
		if size >= 0 {
			// The window is 2^window - 16 bytes.
			for window = minWindow; window < maxWindow && int64(1)<<window-16 < size; window++ {
			}
		}
	}
	out := &redirect{w}
	z := brotli.NewWriterOptions(out, brotli.WriterOptions{Quality: c.quality, LGWin: min(window, maxWindow)})
	if len(c.comment) > 0 {
		// The first flush writes the size of the window and an empty block
		// of metadata. The comment takes the place of that block.
		var head bytes.Buffer
		out.Writer = &head
		if err := z.Flush(); err != nil {
			return err
		}
		out.Writer = w
		r := &bitReader{p: head.Bytes()}
		if r.window() == 0 {
			return errors.New("the stream has no window")
		}
		if _, err := w.Write(commentBlock(head.Bytes()[0], r.pos, c.comment)); err != nil {
			return err
		}
	}
	buf := make([]byte, block)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, err := z.Write(buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return z.Close()
		}
		if err != nil {
			return err
		}
	}
}

// redirect is a writer whose output can change.
type redirect struct {
	io.Writer
}

// chunkSize is the size of the buffer of the module.
const chunkSize = 32 << 10

// keepBack is the least size of the last chunk of the input. The module says
// that data follows the stream when a stream ends in the first bytes of a
// chunk, because it holds the bytes before them in another buffer. With a
// last chunk of this size, that is so only when data follows.
const keepBack = 32

// chunkReader gives the input in chunks for a file with one stream.
type chunkReader struct {
	r *bufio.Reader
}

func (c *chunkReader) Read(p []byte) (int, error) {
	head, err := c.r.Peek(len(p) + keepBack)
	switch n := len(head); {
	case n == 0:
		return 0, err
	case n > len(p):
		p = p[:max(min(len(p), n-keepBack), 1)]
	}
	return c.r.Read(p[:min(len(p), len(head))])
}

// byteReader gives one byte, and then errGate, so that the caller knows how
// far the decoder read. With ended it gives the end of the file. It is for
// a file with more than one stream.
type byteReader struct {
	r           *bufio.Reader
	gave, ended bool
}

// errGate stops the decoder after one byte. The decoder can go on later.
var errGate = errors.New("one byte was read")

func (b *byteReader) Read(p []byte) (int, error) {
	switch {
	case b.ended:
		return 0, io.EOF
	case b.gave:
		return 0, errGate
	}
	b.gave = true
	return b.r.Read(p[:1])
}

// The errors in the data that the decoder of the module does not name.
const (
	errComment = corruptError("comment mismatch")
	errExtra   = corruptError("extra input")
	errShort   = corruptError("truncated input")
)

// formatErrors holds the names of the errors in the data, in the order of
// their codes from -1 down, as decode.h of brotli gives them.
const formatErrors = "EXUBERANT_NIBBLE RESERVED EXUBERANT_META_NIBBLE SIMPLE_HUFFMAN_ALPHABET SIMPLE_HUFFMAN_SAME CL_SPACE HUFFMAN_SPACE " +
	"CONTEXT_MAP_REPEAT BLOCK_LENGTH_1 BLOCK_LENGTH_2 TRANSFORM DICTIONARY WINDOW_BITS PADDING_1 PADDING_2 DISTANCE BLOCK_SWITCH"

// decodeReason returns the error err of the decoder as brotli names it. The
// module gives only the text of its errors.
func decodeReason(err error) corruptError {
	text := strings.TrimPrefix(err.Error(), "brotli: ")
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return errShort
	case text == "excessive input":
		return errExtra
	}
	for i, name := range strings.Fields(formatErrors) {
		if name == text {
			return corruptError(fmt.Sprintf("FORMAT_%s (%d)", name, -i-1))
		}
	}
	return corruptError(text)
}

// output holds the data of a file up to the size of the buffer of the
// program, so that a file with a fault gives the same part of its data.
type output struct {
	w   io.Writer
	buf []byte
}

// read reads from z into the buffer, and writes the buffer when it is full.
func (o *output) read(z *brotli.Reader) error {
	n, err := z.Read(o.buf[len(o.buf):cap(o.buf)])
	o.buf = o.buf[:len(o.buf)+n]
	if len(o.buf) == cap(o.buf) {
		if werr := o.flush(); werr != nil {
			return werr
		}
	}
	return err
}

// flush writes the buffer.
func (o *output) flush() error {
	if len(o.buf) == 0 {
		return nil
	}
	_, err := o.w.Write(o.buf)
	o.buf = o.buf[:0]
	return err
}

// one decodes a file with one stream.
func (o *output) one(in *bufio.Reader) error {
	z := brotli.NewReaderOptions(&chunkReader{in}, brotli.ReaderOptions{LargeWindow: true})
	for {
		err := o.read(z)
		switch {
		case err == nil:
		case errors.Is(err, io.EOF):
			return nil
		default:
			return err
		}
	}
}

// next decodes the next stream of a file, and reads nothing after it.
func (o *output) next(in *bufio.Reader) error {
	src := &byteReader{r: in}
	z := brotli.NewReaderOptions(src, brotli.ReaderOptions{LargeWindow: true})
	for {
		src.gave, src.ended = false, false
		err := o.read(z)
		if err == errGate {
			continue
		}
		for err == nil {
			// The stream can be at its end. The decoder says so when its
			// input ends too, and it changes nothing when it needs more.
			src.ended = true
			err = o.read(z)
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case errors.Is(err, io.ErrUnexpectedEOF) && src.ended:
		case decodeReason(err) == errExtra:
			// The stream was not at its end before the last byte, so this
			// byte is a part of it.
			return nil
		default:
			return err
		}
	}
}

// decode decompresses src.
func (c *coder) decode(w *sink, src *source) error {
	in := bufio.NewReaderSize(src, block)
	out := &output{w: w, buf: make([]byte, 0, block)}
	comment := commentGood
	for {
		// The header of a stream has at most 14 bits, and that of a block of
		// metadata at most 30.
		head, _ := in.Peek(6 + maxComment)
		if src.err != nil {
			return src.err
		}
		if n := (&bitReader{p: head}).window(); n > maxReadWindow && n <= maxLargeWindow {
			return corruptError(fmt.Sprintf("the window of %d bits is larger than %d bits, the limit of this applet", n, maxReadWindow))
		}
		if len(c.comment) > 0 {
			if comment = checkComment(head, c.comment); comment == commentBad {
				return errComment
			}
		}
		var err error
		if c.concatenated {
			err = out.next(in)
		} else {
			err = out.one(in)
		}
		if err != nil {
			reason := decodeReason(err)
			if reason == errExtra {
				// The data before the fault is good.
				if err := out.flush(); err != nil {
					return err
				}
			}
			return reason
		}
		if err := out.flush(); err != nil {
			return err
		}
		if _, err := in.Peek(1); err != nil {
			break
		}
		if c.verbose {
			_ = c.errorf("extra input")
		}
	}
	c.in, c.out = src.n, w.n
	c.progress("Decompressed")
	if comment == commentNone {
		// brotli keeps the output and gives the status 0.
		_ = c.errorf("corrupt input [%s]", printable(c.name))
		if c.verbose {
			_ = c.errorf("reason: %s", errComment)
		}
	}
	return nil
}
