package zstd

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"math/bits"

	"github.com/klauspost/compress/zstd"
	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lz4"
	"github.com/xo/hail/applets/xz"
)

// This file decompresses. Each decoder reads one frame, and leaves the data
// after it to the next one. The memory of each has a bound: --memory for the
// window of a frame of zstd and the dictionary of xz, and a fixed size for
// gzip and lz4.

// decoder holds the decoders, for more than one frame.
type decoder struct {
	zstd  *zstd.Decoder
	gzip  *gzip.Reader
	frame frameReader
	buf   []byte
}

// decompress decompresses or tests all the inputs.
func (p *prog) decompress() error {
	o := &p.o
	if err := p.loadDict(0); err != nil {
		return err
	}
	if o.memory < zstd.MinWindowSize || o.memory > 1<<maxWindowLog {
		return p.fail(11, "Parameter is out of bound")
	}
	var failed bool
	var err error
	switch {
	case p.single():
		failed, err = p.into(p.decompressFile)
	case o.hasOut:
		if !p.concat() {
			return &stop{1}
		}
		if o.op != opTest {
			out, ok := p.openOutput(o.out, nil)
			if !ok {
				return p.fail(19, "cannot open %s", o.out)
			}
			p.shared = out
		}
		failed, err = p.into(p.decompressFile)
		if p.shared != nil {
			if cerr := p.shared.close(); cerr != nil && err == nil {
				if err = p.broken(cerr); err == nil {
					err = p.fail(72, "Write error : %s : cannot properly close output file", applet.ErrorText(cerr))
				}
			}
		}
	default:
		failed, err = p.each(p.decompressFile, p.plainName, "decompress", "\n")
	}
	if err != nil {
		return err
	}
	if p.processed > 0 && len(p.files) > 1 {
		p.blank()
		p.summary("%d files decompressed : %6d bytes total \n", p.processed, p.written)
	}
	if failed {
		return &stop{1}
	}
	return nil
}

// decompressFile decompresses the file in into the file out. ok is false
// after a message about one of the files.
func (p *prog) decompressFile(in, out string) (ok bool, err error) {
	if in != stdinName {
		if info, err := p.inv.Stat(in); err == nil && info.IsDir() {
			p.log(showErrors, "zstd: %s is a directory -- ignored \n", in)
			return false, nil
		}
	}
	f, info, ok := p.openInput(in)
	if !ok {
		return false, nil
	}
	dst := p.shared
	if dst == nil {
		if dst, ok = p.openOutput(out, info); !ok {
			_ = f.Close()
			return false, nil
		}
	}
	ok, err = p.frames(&input{ctx: p.ctx, r: f}, dst, in, out)
	// Windows removes no file that is open.
	_ = f.Close()
	if p.shared == nil {
		ok, err = p.finish(dst, info, ok, err)
	}
	if err != nil || !ok {
		return false, err
	}
	if p.o.remove && in != stdinName {
		dst.done()
		if err := p.removeInput(in); err != nil {
			p.log(showErrors, "zstd: %s: %s \n", in, applet.ErrorText(err))
			return false, nil
		}
	}
	return true, nil
}

// frames decodes each frame of the input src into dst. in and out are the
// names of both.
func (p *prog) frames(src *input, dst *output, in, out string) (ok bool, err error) {
	pass := p.o.force && out == stdoutName
	if p.o.passSet {
		pass = p.o.pass
	}
	before := dst.n
	r := bufio.NewReaderSize(src, 64<<10)
	for first := true; ; first = false {
		head, _ := r.Peek(4)
		switch {
		case src.err != nil:
			return false, p.readError()
		case len(head) == 0 && first:
			p.log(showErrors, "zstd: %s: unexpected end of file \n", in)
			return false, nil
		case len(head) == 0:
			p.written += dst.n - before
			p.blank()
			if p.showFile() {
				p.summary("%s: %d bytes \n", pad(in), dst.n-before)
			}
			return true, nil
		}
		magic := uint32(0)
		if len(head) == 4 {
			magic = binary.LittleEndian.Uint32(head)
		}
		switch {
		case len(head) < 4 && !pass:
			p.log(showErrors, "zstd: %s: unknown header \n", in)
			return false, nil
		case len(head) < 4:
			return p.copyRest(src, r, dst)
		case magic == frameMagic:
			err = p.zstdFrame(r, dst, in)
		case magic&^15 == skipMagic:
			err = skipFrame(r)
		case magic&0xffff == 0x8b1f:
			err = p.gzipFrame(r, dst)
		case magic&0xffff == 0x37fd, magic&0xffff == 0x5d:
			err = xz.DecodeOne(dst, r, magic&0xff == 0x5d, p.o.memory)
		case magic == lz4.Magic:
			if _, err = r.Discard(4); err == nil {
				_, err = new(lz4.Decoder).Frame(dst, r)
			}
		case pass:
			return p.copyRest(src, r, dst)
		default:
			p.log(showErrors, "zstd: %s: unsupported format \n", in)
			return false, nil
		}
		switch {
		case dst.err != nil:
			return false, p.writeError(dst.err)
		case src.err != nil:
			return false, p.readError()
		case err != nil:
			p.decodeError(in, magic, err)
			return false, nil
		}
	}
}

// copyRest copies the rest of the input as it is.
func (p *prog) copyRest(src *input, r *bufio.Reader, dst *output) (ok bool, err error) {
	if err := copyAll(nopCloser{dst}, r); err != nil {
		if dst.err != nil {
			return false, p.writeError(dst.err)
		}
		if src.err != nil {
			return false, p.readError()
		}
	}
	return true, nil
}

// skipFrame skips a skippable frame.
func skipFrame(r *bufio.Reader) error {
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return ended(err)
	}
	_, err := io.CopyN(io.Discard, r, int64(binary.LittleEndian.Uint32(head[4:])))
	return ended(err)
}

// windowError is the fault of a frame whose window is above the limit.
type windowError struct {
	// window is the size of the window, or 0 when the header names a window
	// that zstd does not read at all.
	window uint64
}

func (e *windowError) Error() string {
	return string(errWindow)
}

// zstdFrame decodes one frame of zstd from r to dst.
func (p *prog) zstdFrame(r *bufio.Reader, dst *output, in string) error {
	head, _ := r.Peek(maxHeader)
	h, err := parseHeader(head)
	switch {
	case errors.Is(err, errWindow):
		return &windowError{}
	case err != nil:
		return err
	case h.dictID != 0 && h.dictID != p.dict.id:
		return errDictionary
	case h.window > p.o.memory:
		return &windowError{h.window}
	}
	d := &p.dec
	if d.zstd == nil {
		opts := []zstd.DOption{
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderLowmem(true),
			zstd.WithDecoderMaxWindow(p.o.memory),
			zstd.WithDecodeBuffersBelow(0),
			zstd.IgnoreChecksum(p.o.noSum),
		}
		switch {
		case p.dict.id != 0:
			opts = append(opts, zstd.WithDecoderDicts(p.dict.data))
		case p.dict.data != nil:
			opts = append(opts, zstd.WithDecoderDictRaw(0, p.dict.data))
		}
		if d.zstd, err = zstd.NewReader(nil, opts...); err != nil {
			return errCorrupt
		}
	}
	if err := d.frame.start(r, h, p.dict.id); err != nil {
		return err
	}
	if err := d.zstd.Reset(&d.frame); err != nil {
		return err
	}
	if _, err = d.zstd.WriteTo(dst); err != nil && d.frame.err != nil {
		// The reader knows the fault better than the decoder.
		return d.frame.err
	}
	return err
}

// gzipFrame decodes one member of gzip from r to dst.
func (p *prog) gzipFrame(r *bufio.Reader, dst *output) error {
	d := &p.dec
	var err error
	if d.gzip == nil {
		d.gzip, err = gzip.NewReader(r)
	} else {
		err = d.gzip.Reset(r)
	}
	if err != nil {
		return err
	}
	// zlib stops after one member too.
	d.gzip.Multistream(false)
	return copyAll(nopCloser{dst}, d.gzip)
}

// decodeError reports the fault err of the frame with the magic number
// magic, in the input in.
func (p *prog) decodeError(in string, magic uint32, err error) {
	switch {
	case magic&0xffff == 0x8b1f:
		if isEnd(err) {
			p.log(showErrors, "zstd: %s: premature gz end \n", in)
		} else {
			// Z_DATA_ERROR of zlib
			p.log(showErrors, "zstd: %s: inflate error -3 \n", in)
		}
	case magic&0xffff == 0x37fd, magic&0xffff == 0x5d:
		p.xzError(in, err)
	case magic == lz4.Magic:
		var lerr lz4.Error
		if errors.As(err, &lerr) {
			p.log(showErrors, "zstd: %s: lz4 decompression error : %s \n", in, lerr)
		} else {
			p.log(showErrors, "zstd: %s: unfinished lz4 stream \n", in)
		}
	default:
		p.zstdError(in, err)
	}
}

// xzError reports the fault err of a stream of xz or lzma.
func (p *prog) xzError(in string, err error) {
	var f *xz.Fault
	if !errors.As(err, &f) {
		f = &xz.Fault{Code: xz.FaultData}
	}
	switch f.Code {
	case xz.FaultEnd:
		p.log(showErrors, "zstd: %s: premature lzma end \n", in)
	case xz.FaultMemory:
		p.log(showErrors, "%s : Memory needed by xz/lzma decoder larger than maximum : %d > %d \n", in, f.Need, p.o.memory)
		p.log(showErrors, "%s : Use --memory=%dMB \n", in, megabytes(f.Need))
	default:
		p.log(showErrors, "zstd: %s: lzma_code decoding error %d \n", in, f.Code)
	}
}

// megabytes returns n in units of 1 MiB, and rounds up.
func megabytes(n uint64) uint64 {
	return (n + 1<<20 - 1) >> 20
}

// zstdError reports the fault err of a frame of zstd.
func (p *prog) zstdError(in string, err error) {
	var f fault
	var we *windowError
	switch {
	case errors.Is(err, errEnd):
		p.log(showErrors, "%s : Read error (39) : premature end \n", in)
		return
	case errors.As(err, &we):
		f = errWindow
	case errors.Is(err, zstd.ErrCRCMismatch):
		f = errChecksum
	case !errors.As(err, &f):
		f = errCorrupt
	}
	p.log(showErrors, "%s : Decoding error (36) : %s \n", in, f)
	switch {
	case we == nil:
	case we.window != 0:
		p.log(showErrors, "%s : Window size larger than maximum : %d > %d \n", in, we.window, p.o.memory)
		if log := bits.Len64(we.window - 1); log <= maxWindowLog {
			p.log(showErrors, "%s : Use --long=%d or --memory=%dMB \n", in, log, megabytes(we.window))
			return
		}
		fallthrough
	default:
		p.log(showErrors, "%s : Window log larger than ZSTD_WINDOWLOG_MAX=%d; not supported \n", in, maxWindowLog)
	}
}
