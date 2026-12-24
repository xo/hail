package lz4

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lz4"
)

// This file compresses and decompresses one file.

// blank is the line that hides the progress.
var blank = "\r" + strings.Repeat(" ", 79) + "\r"

// blockID returns the ID of the smallest block size that holds n bytes.
func blockID(n int) int {
	return lz4.BlockID(n)
}

// errorText returns the text of the error err.
func errorText(err error) string {
	return applet.ErrorText(err)
}

// percent returns out as a percentage of in.
func percent(out, in int64) float64 {
	return float64(out) / float64(max(in, 1)) * 100
}

// broken returns the error err of a write when the applet must end by it,
// as SIGPIPE and the end of the context do, or nil.
func (p *prog) broken(err error) error {
	if cerr := p.ctx.Err(); cerr != nil {
		return cerr
	}
	if applet.IsPipe(err) && !p.inv.PipeIgnored {
		return err
	}
	return nil
}

// compress compresses the file in into the file out. ok is false after a
// message about one of the files.
func (p *prog) compress(in, out string) (ok bool, err error) {
	if p.same(in, out) {
		return false, nil
	}
	f, info, ok := p.openInput(in)
	if !ok {
		return false, nil
	}
	defer f.Close()
	w, ok := p.openOutput(out, info)
	if !ok {
		return false, nil
	}
	o := lz4.Options{
		Header: lz4.Header{
			Linked: p.o.linked, BlockChecksum: p.o.blockSum, ContentChecksum: !p.o.noFrameSum, BlockID: p.o.blockID,
		},
		Level: p.o.level, BlockBytes: p.o.blockBytes, Fit: true, Dict: p.dict, Legacy: p.o.legacy,
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	size := int64(-1)
	from := info
	if in == stdinName {
		from = p.stdinInfo()
	}
	if from != nil && from.Mode().IsRegular() {
		size = from.Size()
	}
	read, written, err := p.encode(f, bw, o, size)
	if err == nil {
		if err = bw.Flush(); err != nil {
			err = p.closeError(err, out)
		}
	}
	if cerr := w.Close(); err == nil && cerr != nil {
		err = p.closeError(cerr, out)
	}
	if err != nil {
		return false, err
	}
	p.done += read
	p.log(showNormal, "%s", blank)
	p.log(showNormal, "Compressed %d bytes into %d bytes ==> %.2f%%\n", read, written, percent(written, read))
	return true, p.finish(in, out, info)
}

// closeError reports the error err of the last write to the file out.
func (p *prog) closeError(err error, out string) error {
	if berr := p.broken(err); berr != nil {
		return berr
	}
	if out == stdoutName {
		return p.fail(49, "Write error : cannot write stdout")
	}
	return p.fail(48, "Write error : cannot close %s", out)
}

// encode compresses r into w. It returns the numbers of bytes that it read
// and wrote. size is the size of a regular file, or -1.
func (p *prog) encode(r io.Reader, w io.Writer, o lz4.Options, size int64) (read, written int64, err error) {
	block := o.BlockSize()
	switch {
	case o.Legacy:
		block = lz4.LegacyBlockSize
	case o.BlockBytes > 0:
		block = min(block, o.BlockBytes)
	}
	src := &input{ctx: p.ctx, r: r}
	buf := make([]byte, min(block, 256<<10))
	first, more, err := p.readBlock(src, nil, buf, block)
	if err != nil {
		return 0, 0, err
	}
	if p.o.contentSize && !o.Legacy {
		if !more && size >= 0 {
			size = int64(len(first))
		}
		o.HasSize, o.Size = size > 0, uint64(max(size, 0))
	}
	z := lz4.NewWriter(w, o)
	put := func(b []byte) error {
		_, err := z.Write(b)
		return err
	}
	if err := put(first); err != nil {
		return 0, 0, p.encodeError(err, o.Legacy, false)
	}
	if !more {
		if err := z.Close(); err != nil {
			return 0, 0, p.encodeError(err, o.Legacy, !o.Legacy)
		}
		p.showRead(o.Legacy, int64(len(first)), z.Written())
		return src.n, z.Written(), nil
	}
	done := int64(len(first))
	first = nil
	for more {
		n, err := src.Read(buf)
		if werr := put(buf[:n]); werr != nil {
			return 0, 0, p.encodeError(werr, o.Legacy, false)
		}
		if n > 0 {
			p.showRead(o.Legacy, done, z.Written())
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, 0, p.readError(err)
		}
	}
	if err := z.Close(); err != nil {
		return 0, 0, p.encodeError(err, o.Legacy, false)
	}
	return src.n, z.Written(), nil
}

// readBlock appends data of r to first until it has size bytes. more is
// false when r ended. buf is a buffer for the reads. The slice grows with
// the data, so that a small file takes little memory.
func (p *prog) readBlock(r io.Reader, first, buf []byte, size int) (data []byte, more bool, err error) {
	for len(first) < size {
		n, err := r.Read(buf[:min(len(buf), size-len(first))])
		first = append(first, buf[:n]...)
		if errors.Is(err, io.EOF) {
			return first, false, nil
		}
		if err != nil {
			return nil, false, p.readError(err)
		}
	}
	return first, true, nil
}

// showRead writes the progress of compress once: read bytes of the input
// gave written bytes. lz4 counts the input of the legacy format late.
func (p *prog) showRead(legacy bool, read, written int64) {
	if p.shown || legacy && read == 0 {
		return
	}
	p.shown = true
	if legacy {
		p.log(showNormal, "\rRead : 0 MiB   ==> inf%%   ")
		return
	}
	p.log(showNormal, "\rRead : %d MiB   ==> %.2f%%   ", read>>20, percent(written, read))
}

// encodeError reports the error err of the writer.
func (p *prog) encodeError(err error, legacy, single bool) error {
	if berr := p.broken(err); berr != nil {
		return berr
	}
	switch {
	case legacy:
		return p.fail(38, "Write error : cannot write compressed block")
	case single:
		return p.fail(42, "Write error : failed writing single-block compressed frame")
	}
	return p.fail(46, "Write error : cannot write compressed block")
}

// readError reports the error err of a read of the input.
func (p *prog) readError(err error) error {
	if cerr := p.ctx.Err(); cerr != nil {
		return cerr
	}
	return p.fail(37, "Read error : %s", errorText(err))
}

// output counts the data that decompress writes, and shows the progress
// after the first write.
type output struct {
	p *prog
	w io.Writer
	n int64
}

func (o *output) Write(b []byte) (int, error) {
	n, err := o.w.Write(b)
	o.n += int64(n)
	if err == nil && n > 0 {
		o.p.showWritten(o.n)
	}
	return n, err
}

// showWritten writes the progress of decompress once: n bytes of data went
// out.
func (p *prog) showWritten(n int64) {
	if !p.shown {
		p.shown = true
		p.log(showNormal, "\rDecompressed : %d MiB  ", n>>20)
	}
}

// decompress decompresses the file in into the file out. ok is false after
// a message about one of the files. lz4 makes the output before it looks at
// the input, and leaves it after a failure, and so does the applet.
func (p *prog) decompress(in, out string) (ok bool, err error) {
	if p.same(in, out) {
		return false, nil
	}
	info, _ := p.inv.Stat(in)
	if in == stdinName {
		info = nil
	}
	w, ok := p.openOutput(out, info)
	if !ok {
		return false, nil
	}
	f, info, ok := p.openInput(in)
	if !ok {
		_ = w.Close()
		return false, nil
	}
	defer f.Close()
	bw := bufio.NewWriterSize(w, 64<<10)
	dst := &output{p: p, w: bw}
	pass := p.o.force && out == stdoutName && p.o.mode == modeDecompress
	ok, err = p.decode(&input{ctx: p.ctx, r: f}, dst, pass)
	// The data before a fault goes to the output too.
	if ferr := bw.Flush(); err == nil && ferr != nil {
		err = p.closeError(ferr, out)
	}
	if cerr := w.Close(); err == nil && cerr != nil {
		err = p.closeError(cerr, out)
	}
	if err != nil {
		return false, err
	}
	p.done += dst.n
	p.log(showNormal, "%s", blank)
	p.log(showNormal, "%-30.30s : decoded %d bytes \n", in, dst.n)
	if !ok {
		return false, nil
	}
	return true, p.finish(in, out, info)
}

// decode decodes each frame of in into dst. With pass, it copies an input
// of another format as it is. ok is false when other data follows the
// frames.
func (p *prog) decode(in *input, dst *output, pass bool) (ok bool, err error) {
	r := bufio.NewReaderSize(in, 64<<10)
	var next uint32
	for first := true; ; first = false {
		magic := next
		next = 0
		if magic == 0 {
			var word [4]byte
			switch _, err := io.ReadFull(r, word[:]); {
			case errors.Is(err, io.EOF):
				return true, nil
			case errors.Is(err, io.ErrUnexpectedEOF):
				return false, p.fail(40, "Unrecognized header : Magic Number unreadable")
			case err != nil:
				return false, p.readError(err)
			}
			magic = binary.LittleEndian.Uint32(word[:])
		}
		switch {
		case magic == lz4.Magic:
			return true, p.frames(r, dst)
		case magic == lz4.LegacyMagic:
			if _, next, err = p.dec.Legacy(dst, r); err != nil {
				return false, p.decodeError(err)
			}
		case lz4.IsSkippable(magic):
			if err := p.skip(r); err != nil {
				return false, err
			}
		case first && pass:
			head := binary.LittleEndian.AppendUint32(nil, magic)
			return true, p.pass(io.MultiReader(strings.NewReader(string(head)), r), dst)
		case first:
			return false, p.fail(44, "Unrecognized header : file cannot be decoded")
		default:
			p.log(showNormal, "Stream followed by undecodable data at position %d \n", in.n-int64(r.Buffered()))
			return false, nil
		}
	}
}

// pass copies r to dst.
func (p *prog) pass(r io.Reader, dst *output) error {
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Read(buf)
		if _, werr := dst.w.Write(buf[:n]); werr != nil {
			return p.decodeError(&lz4.WriteError{Err: werr})
		}
		dst.n += int64(n)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return p.readError(err)
		}
	}
}

// skip skips a skippable frame, after its magic number.
func (p *prog) skip(r io.Reader) error {
	var word [4]byte
	if _, err := io.ReadFull(r, word[:]); err != nil {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		return p.fail(42, "Stream error : skippable size unreadable")
	}
	if _, err := io.CopyN(io.Discard, r, int64(binary.LittleEndian.Uint32(word[:]))); err != nil {
		if p.ctx.Err() != nil {
			return p.ctx.Err()
		}
		return p.fail(43, "Stream error : cannot skip skippable area")
	}
	return nil
}

// frames decodes a frame, after its magic number, and each frame after it.
// The library LZ4F reads those, and it does not know the legacy format.
func (p *prog) frames(r *bufio.Reader, dst *output) error {
	const headSize = 7
	for {
		if _, err := p.dec.Frame(dst, r); err != nil {
			return p.decodeError(err)
		}
		for {
			head, err := r.Peek(headSize)
			if len(head) < headSize {
				switch {
				case !errors.Is(err, io.EOF):
					return p.readError(err)
				case len(head) == 0:
					return nil
				}
				return p.decodeError(io.ErrUnexpectedEOF)
			}
			magic := binary.LittleEndian.Uint32(head)
			if magic != lz4.Magic && !lz4.IsSkippable(magic) {
				return p.decodeError(lz4.ErrFrameType)
			}
			if _, err := r.Discard(4); err != nil {
				return p.readError(err)
			}
			if magic == lz4.Magic {
				break
			}
			var word [4]byte
			_, err = io.ReadFull(r, word[:])
			if err == nil {
				_, err = io.CopyN(io.Discard, r, int64(binary.LittleEndian.Uint32(word[:])))
			}
			if err != nil {
				return p.decodeError(io.ErrUnexpectedEOF)
			}
		}
	}
}

// decodeError reports the error err of the decoder.
func (p *prog) decodeError(err error) error {
	var we *lz4.WriteError
	var fault lz4.Error
	switch {
	case p.ctx.Err() != nil:
		return p.ctx.Err()
	case errors.As(err, &we):
		if berr := p.broken(err); berr != nil {
			return berr
		}
		return p.fail(70, "Write error : cannot write decoded block")
	case errors.As(err, &fault):
		return p.fail(34, "Decompression error : %s", fault)
	case errors.Is(err, io.ErrUnexpectedEOF):
		p.showWritten(0)
		return p.fail(26, "LZ4F frame decoding could not complete: invalid frame")
	case errors.Is(err, lz4.ErrLegacySize):
		return p.fail(61, "Error: cannot read block size in Legacy format")
	case errors.Is(err, lz4.ErrLegacyData):
		return p.fail(63, "Read error : cannot access compressed block !")
	case errors.Is(err, lz4.ErrLegacyBlock):
		return p.fail(64, "Decoding Failed ! Corrupted input detected !")
	}
	return p.readError(err)
}
