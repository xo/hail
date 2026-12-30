package bzip2

import (
	"bufio"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/vfs"
)

// The errors of compress/bzip2, by their text.
const (
	errMagic        = "bzip2 data invalid: bad magic value"
	errContinuation = "bzip2 data invalid: bad magic value in continuation file"
	errChecksum     = "checksum mismatch"
)

// writeError is an error of the output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

// outName returns the name of the file that decompressing name gives, and
// false when bzip2 cannot guess it.
func outName(name string) (string, bool) {
	for _, s := range suffixes {
		if strings.HasSuffix(name, s.in) && len(name) > len(s.in) {
			return name[:len(name)-len(s.in)] + s.out, true
		}
	}
	return name + ".out", false
}

// file decompresses or tests the file name, or the standard input for "",
// as uncompress and testf of bzip2 do. It returns an error of the
// standard output, or a *bail.
func (b *bz) file(ctx context.Context, name string) error {
	test := b.o.op == opTest
	in, out := name, "(stdout)"
	cantGuess := false
	switch b.o.src {
	case srcI2O:
		in = "(stdin)"
	case srcF2F:
		var ok bool
		out, ok = outName(name)
		cantGuess = !ok
	}
	if test {
		out = "(none)"
	}
	var fi fs.FileInfo
	if b.o.src != srcI2O {
		var err error
		fi, err = b.inv.Stat(in)
		if err == nil && !fi.IsDir() {
			// bzip2 opens the file to see that it exists.
			var f vfs.File
			if f, err = b.inv.Open(in); err == nil {
				_ = f.Close()
			}
		}
		if err != nil {
			text := "Can't open input file"
			if test {
				text = "Can't open input"
			}
			fmt.Fprintf(b.inv.Stderr, "%s: %s %s: %s.\n", b.prog, text, in, errText(err))
			b.setStatus(1)
			return nil
		}
		if fi.IsDir() {
			fmt.Fprintf(b.inv.Stderr, "%s: Input file %s is a directory.\n", b.prog, in)
			b.setStatus(1)
			return nil
		}
	}
	if b.o.src == srcF2F && !test {
		if !b.o.force && !b.isRegular(in) {
			if !b.o.quiet {
				fmt.Fprintf(b.inv.Stderr, "%s: Input file %s is not a normal file.\n", b.prog, in)
			}
			b.setStatus(1)
			return nil
		}
		if cantGuess && !b.o.quiet {
			fmt.Fprintf(b.inv.Stderr, "%s: Can't guess original name for %s -- using %s\n", b.prog, in, out)
		}
		b.outExisted = b.exists(out)
		if b.outExisted {
			if !b.o.force {
				fmt.Fprintf(b.inv.Stderr, "%s: Output file %s already exists.\n", b.prog, out)
				b.setStatus(1)
				return nil
			}
			_ = b.remove(out)
		}
		if n := b.otherLinks(in); !b.o.force && n > 0 {
			fmt.Fprintf(b.inv.Stderr, "%s: Input file %s has %d other link%s.\n", b.prog, in, n, plural(n))
			b.setStatus(1)
			return nil
		}
	}
	var r io.Reader
	if b.o.src == srcI2O {
		if b.inv.IsTerminal(0) {
			fmt.Fprintf(b.inv.Stderr, "%s: I won't read compressed data from a terminal.\n%s: For help, type: `%s --help'.\n", b.prog, b.prog, b.prog)
			b.setStatus(1)
			return nil
		}
		r = b.inv.Stdin
	} else {
		f, err := b.inv.Open(in)
		if err != nil {
			fmt.Fprintf(b.inv.Stderr, "%s: Can't open input file %s:%s.\n", b.prog, in, errText(err))
			b.setStatus(1)
			return nil
		}
		defer f.Close()
		r = f
	}
	switch {
	case test:
		b.verboseName(in)
		if b.testStream(ctx, r, in) && b.o.verbose > 0 {
			fmt.Fprintf(b.inv.Stderr, "ok\n")
		}
		return nil
	case b.o.src != srcF2F:
		b.verboseName(in)
		ok, err := b.uncompressStream(ctx, b.out, r, in, out)
		if err == nil {
			err = b.flush(in, out)
		}
		if err != nil {
			return err
		}
		b.done(ok, in)
		return nil
	}
	ok, err := b.decompressFile(ctx, r, in, out, fi)
	if err != nil || !ok {
		return err
	}
	if !b.o.keep {
		// Windows refuses to remove a file that is open.
		if c, ok := r.(io.Closer); ok {
			_ = c.Close()
		}
		_ = b.remove(in)
	}
	return nil
}

// plural returns "s" when n is not 1.
func plural(n uint64) string {
	if n > 1 {
		return "s"
	}
	return ""
}

// done writes the end of the report of the input in, and reports a file
// that is not bzip2.
func (b *bz) done(ok bool, in string) {
	switch {
	case ok && b.o.verbose > 0:
		fmt.Fprintf(b.inv.Stderr, "done\n")
	case ok:
	case b.o.verbose > 0:
		b.setStatus(2)
		fmt.Fprintf(b.inv.Stderr, "not a bzip2 file.\n")
	default:
		b.setStatus(2)
		fmt.Fprintf(b.inv.Stderr, "%s: %s is not a bzip2 file.\n", b.prog, in)
	}
}

// decompressFile decompresses in into the new file out, a piece at a
// time, and gives it the mode and the times of fi. Like bzip2, it creates
// out with the mode 600 before it reads, keeps that mode after trailing
// garbage, and deletes out when in is not bzip2. It reports false when
// in is not bzip2 or out cannot be created.
func (b *bz) decompressFile(ctx context.Context, r io.Reader, in, out string, fi fs.FileInfo) (bool, error) {
	f, done, err := b.inv.OpenUnfinished(out, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		fmt.Fprintf(b.inv.Stderr, "%s: Can't create output file %s: %s.\n", b.prog, out, errText(err))
		b.setStatus(1)
		return false, nil
	}
	defer done()
	b.verboseName(in)
	w := bufio.NewWriterSize(f, 64*1024)
	ok, err := b.uncompressStream(ctx, w, r, in, out)
	if err == nil && ok {
		if err = w.Flush(); err != nil {
			err = b.ioError(err, true, in, out)
		}
	}
	if err == nil && ok && !b.garbage {
		if merr := b.setMode(out, fi); merr != nil {
			err = b.ioError(merr, true, in, out)
		}
	}
	_ = f.Close()
	if err != nil {
		var e *bail
		if !errors.As(err, &e) {
			_ = b.remove(out)
		}
		return false, err
	}
	if !ok {
		_ = b.remove(out)
		b.done(false, in)
		return false, nil
	}
	b.setTimes(out, fi)
	b.done(true, in)
	return true, nil
}

// stream decompresses r into w. bzip2 reads the data in pieces of 5000
// bytes, and writes each piece that it reads whole. It checks a block, and
// the end of the stream, in the read that gives the last byte of the
// block, and after an error it writes nothing of that read. So the data
// streams to w a piece at a time, one piece behind the reader. After an
// error, the piece that the error cut is left out, and so is the piece
// before it when the error came before any byte of the next piece. The
// garbage after the end of the stream is not an error of the data. It
// returns the error of compress/bzip2, or a *writeError.
func stream(ctx context.Context, w io.Writer, r io.Reader) error {
	zr := bzip2.NewReader(&ctxReader{ctx, r})
	piece, held := make([]byte, 5000), make([]byte, 0, 5000)
	var err error
	for {
		var n int
		n, err = fill(zr, piece)
		if err == io.EOF {
			err = nil
		}
		whole := err == nil && n == len(piece)
		if whole || err == nil || err.Error() == errContinuation || n > 0 {
			if _, werr := w.Write(held); werr != nil {
				return &writeError{werr}
			}
		}
		if whole {
			piece, held = held[:cap(held)], piece
			continue
		}
		if err == nil || err.Error() == errContinuation {
			if _, werr := w.Write(piece[:n]); werr != nil {
				return &writeError{werr}
			}
		}
		return err
	}
}

// fill reads r into p until p is full, and returns the error of the read
// that stopped it, unlike io.ReadFull, which hides io.ErrUnexpectedEOF of
// a cut stream.
func fill(r io.Reader, p []byte) (int, error) {
	n := 0
	for n < len(p) {
		k, err := r.Read(p[n:])
		n += k
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// uncompressStream decompresses r into w, as uncompressStream of bzip2
// does. in and out name the input and the output in the messages. It
// reports false when r is not bzip2, and returns a *bail after an error of
// the data, or an error of the standard output.
func (b *bz) uncompressStream(ctx context.Context, w io.Writer, r io.Reader, in, out string) (bool, error) {
	b.garbage = false
	err := stream(ctx, w, r)
	var we *writeError
	switch {
	case err == nil:
		return true, nil
	case ctx.Err() != nil:
		return false, ctx.Err()
	case errors.As(err, &we):
		return false, b.writeFailed(we.err, in, out)
	}
	text := err.Error()
	if (text == errContinuation || text == errMagic) && b.o.force {
		return true, b.copyRaw(w, r, in, out)
	}
	switch {
	case text == errContinuation:
		if !b.o.quiet {
			fmt.Fprintf(b.inv.Stderr, "\n%s: %s: trailing garbage after EOF ignored\n", b.prog, in)
		}
		b.garbage = true
		return true, nil
	case text == errMagic:
		return false, nil
	case strings.HasSuffix(text, errChecksum):
		fmt.Fprintf(b.inv.Stderr, "\n%s: Data integrity error when decompressing.\n", b.prog)
		b.showNames(in, out)
		if !b.o.quiet {
			fmt.Fprint(b.inv.Stderr, adviseText)
		}
	case !b.o.quiet:
		// bzip2 writes the text of errno, which is left from the test
		// that the output file does not exist.
		reason := "Success"
		if b.o.src == srcF2F && !b.outExisted {
			reason = "No such file or directory"
		}
		fmt.Fprintf(b.inv.Stderr, "\n%s: Compressed file ends unexpectedly;\n\tperhaps it is corrupted?  *Possible* reason follows.\n%s: %s\n", b.prog, b.prog, reason)
		b.showNames(in, out)
		fmt.Fprint(b.inv.Stderr, adviseText)
	}
	return false, b.fail(2, true, in, out)
}

// copyRaw copies the input r to w as it is, for -f when r is not bzip2
// data, as bzip2 does. bzip2 rewinds the input and copies all of it, after
// what it decompressed. The standard input is not rewound, as a pipe is
// not, so the rest of it is copied.
func (b *bz) copyRaw(w io.Writer, r io.Reader, in, out string) error {
	if s, ok := r.(io.Seeker); ok && in != "(stdin)" {
		if _, err := s.Seek(0, io.SeekStart); err != nil {
			return b.ioError(err, true, in, out)
		}
	}
	buf := make([]byte, 5000)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return b.writeFailed(werr, in, out)
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return b.ioError(err, true, in, out)
		}
	}
}

// testStream tests the data of r, as testStream of bzip2 does, and
// reports whether it is good. in names the input in the messages.
func (b *bz) testStream(ctx context.Context, r io.Reader, in string) bool {
	err := stream(ctx, io.Discard, r)
	if err == nil || ctx.Err() != nil {
		return err == nil
	}
	if b.o.verbose == 0 {
		fmt.Fprintf(b.inv.Stderr, "%s: %s: ", b.prog, in)
	}
	switch text := err.Error(); {
	case text == errContinuation:
		if !b.o.quiet {
			fmt.Fprintf(b.inv.Stderr, "trailing garbage after EOF ignored\n")
		}
		return true
	case text == errMagic:
		fmt.Fprintf(b.inv.Stderr, "bad magic number (file not created by bzip2)\n")
	case strings.HasSuffix(text, errChecksum):
		fmt.Fprintf(b.inv.Stderr, "data integrity (CRC) error in data\n")
	default:
		fmt.Fprintf(b.inv.Stderr, "file ends unexpectedly\n")
	}
	b.failed = true
	return false
}
