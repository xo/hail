package sz

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"io"

	"github.com/ulikunitz/xz/lzma"
	"github.com/xo/hail/applet"
)

// Method is one step of the compression of a new folder.
type Method struct {
	// ID is the identifier of the method.
	ID uint64
	// Dict is the size of the dictionary of LZMA and LZMA2.
	Dict int
	// Level is the level of Deflate, from 1 to 9.
	Level int
	// LC, LP and PB are the settings of the literals and the positions of
	// LZMA.
	LC, LP, PB int
	// Delta is the distance of the filter Delta.
	Delta int
	// Threads is the number of blocks of LZMA2 that the encoder packs at
	// once. Zero means one.
	Threads int
}

// CanEncode reports whether the package encodes the method.
func CanEncode(id uint64) bool {
	switch id {
	case MethodDeflate:
		return true
	case MethodBZip2, MethodBCJ2, MethodAES:
		return false
	}
	return Supported(id)
}

// isFilter reports whether the method changes data and does not make it
// shorter.
func (m *Method) isFilter() bool {
	switch m.ID {
	case MethodCopy, MethodLZMA, MethodLZMA2, MethodDeflate:
		return false
	}
	return true
}

// nopCloser is a writer whose Close does nothing.
type nopCloser struct {
	io.Writer
}

func (nopCloser) Close() error {
	return nil
}

// counter counts the bytes that go to w.
type counter struct {
	w io.WriteCloser
	n uint64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += uint64(n)
	return n, err
}

func (c *counter) Close() error {
	return c.w.Close()
}

// closeBoth closes the encoder w and then the writer below it.
type closeBoth struct {
	io.WriteCloser
	below io.Closer
}

func (c *closeBoth) Close() error {
	if err := c.WriteCloser.Close(); err != nil {
		return err
	}
	return c.below.Close()
}

// headless drops the header of a .lzma file, whose values lie in the header
// of the archive.
type headless struct {
	w    io.Writer
	drop int
}

func (h *headless) Write(p []byte) (int, error) {
	n := min(h.drop, len(p))
	h.drop -= n
	if n == len(p) {
		return n, nil
	}
	k, err := h.w.Write(p[n:])
	return n + k, err
}

// The sizes of a block of LZMA2, which the encoder packs on its own.
const (
	minBlock = 1 << 20
	maxBlock = 8 << 20
)

// blockWriter packs data as LZMA2 in blocks. Each block starts with an
// empty dictionary, so that blocks can be packed at the same time. The size
// of a block also bounds the memory of the encoder.
type blockWriter struct {
	w       io.WriteCloser
	cfg     lzma.Writer2Config
	size    int
	threads int
	buf     []byte
	// running holds the blocks that are not written yet, in order.
	running []*block
}

// block is one block of a blockWriter.
type block struct {
	out  bytes.Buffer
	err  error
	task *applet.Task
}

// pack packs the data p.
func (b *block) pack(cfg lzma.Writer2Config, p []byte) error {
	w, err := cfg.NewWriter2(&b.out)
	if err != nil {
		return err
	}
	if _, err := w.Write(p); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	// The last byte ends the data of LZMA2, and more blocks follow.
	b.out.Truncate(b.out.Len() - 1)
	return nil
}

func (b *blockWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), b.size-len(b.buf))
		b.buf = append(b.buf, p[:k]...)
		p = p[k:]
		if len(b.buf) == b.size {
			if err := b.start(); err != nil {
				return n - len(p), err
			}
		}
	}
	return n, nil
}

// start packs the block in buf, and writes the first of the running blocks
// when there are enough of them.
func (b *blockWriter) start() error {
	data := b.buf
	k := &block{}
	b.running = append(b.running, k)
	if b.threads == 1 {
		k.err = k.pack(b.cfg, data)
		b.buf = b.buf[:0]
	} else {
		b.buf = make([]byte, 0, b.size)
		k.task = applet.Go(func() { k.err = k.pack(b.cfg, data) })
	}
	if len(b.running) >= b.threads {
		return b.finish()
	}
	return nil
}

// finish waits for the first of the running blocks and writes it.
func (b *blockWriter) finish() error {
	k := b.running[0]
	b.running = b.running[1:]
	if k.task != nil {
		if err := k.task.Wait(); err != nil {
			return err
		}
	}
	if k.err != nil {
		return k.err
	}
	_, err := b.w.Write(k.out.Bytes())
	return err
}

// Stop waits for the running blocks, after an error.
func (b *blockWriter) Stop() {
	for _, k := range b.running {
		if k.task != nil {
			_ = k.task.Wait()
		}
	}
	b.running = nil
}

func (b *blockWriter) Close() error {
	if len(b.buf) > 0 {
		if err := b.start(); err != nil {
			return err
		}
	}
	for len(b.running) > 0 {
		if err := b.finish(); err != nil {
			return err
		}
	}
	if _, err := b.w.Write([]byte{0}); err != nil {
		return err
	}
	return b.w.Close()
}

// encoder returns a writer that encodes with the method m and writes to w,
// and the coder that decodes it.
func encoder(w io.WriteCloser, m Method) (io.WriteCloser, Coder, error) {
	c := Coder{Method: m.ID, NumIn: 1}
	props := lzma.Properties{LC: m.LC, LP: m.LP, PB: m.PB}
	switch m.ID {
	case MethodCopy:
		return w, c, nil
	case MethodDeflate:
		e, err := flate.NewWriter(w, m.Level)
		if err != nil {
			return nil, c, err
		}
		return &closeBoth{e, w}, c, nil
	case MethodLZMA:
		dict := max(m.Dict, lzma.MinDictCap)
		e, err := lzma.WriterConfig{Properties: &props, DictCap: dict, EOSMarker: true}.NewWriter(&headless{w, lzma.HeaderLen})
		if err != nil {
			return nil, c, err
		}
		c.Props = binary.LittleEndian.AppendUint32([]byte{props.Code()}, uint32(dict))
		return &closeBoth{e, w}, c, nil
	case MethodLZMA2:
		c.Props = []byte{lzma.EncodeDictCap(int64(max(m.Dict, lzma.MinDictCap)))}
		cfg := lzma.Writer2Config{Properties: &props, DictCap: int(min(DictLZMA2(c.Props[0]), maxBlock))}
		if err := cfg.Verify(); err != nil {
			return nil, c, err
		}
		return &blockWriter{w: w, cfg: cfg, size: max(cfg.DictCap, minBlock), threads: max(m.Threads, 1)}, c, nil
	case MethodDelta:
		c.Props = []byte{byte(m.Delta - 1)}
	}
	conv, err := newConverter(c, true)
	if err != nil {
		return nil, c, err
	}
	if conv == nil {
		return nil, c, ErrMethod
	}
	return newFilterWriter(w, conv), c, nil
}
