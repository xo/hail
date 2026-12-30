package bzip2

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/bzip2/internal/bzip2w"
	"github.com/xo/hail/vfs"
)

// errText returns the text of strerror of glibc for err.
func errText(err error) string {
	return applet.ErrorText(err)
}

// compress compresses the file name, or the standard input for "", as
// compress of bzip2 does. It returns an error of the standard output, or
// a *bail.
func (b *bz) compress(ctx context.Context, name string) error {
	in, out := name, name+".bz2"
	switch b.o.src {
	case srcI2O:
		in, out = "(stdin)", "(stdout)"
	case srcF2O:
		out = "(stdout)"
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
			fmt.Fprintf(b.inv.Stderr, "%s: Can't open input file %s: %s.\n", b.prog, in, errText(err))
			b.setStatus(1)
			return nil
		}
	}
	for _, s := range suffixes {
		if strings.HasSuffix(in, s.in) {
			if !b.o.quiet {
				fmt.Fprintf(b.inv.Stderr, "%s: Input file %s already has %s suffix.\n", b.prog, in, s.in)
			}
			b.setStatus(1)
			return nil
		}
	}
	if b.o.src != srcI2O && fi.IsDir() {
		fmt.Fprintf(b.inv.Stderr, "%s: Input file %s is a directory.\n", b.prog, in)
		b.setStatus(1)
		return nil
	}
	if b.o.src == srcF2F {
		if !b.o.force && !b.isRegular(in) {
			if !b.o.quiet {
				fmt.Fprintf(b.inv.Stderr, "%s: Input file %s is not a normal file.\n", b.prog, in)
			}
			b.setStatus(1)
			return nil
		}
		if b.exists(out) {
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
	if b.o.src != srcF2F && b.inv.IsTerminal(1) {
		fmt.Fprintf(b.inv.Stderr, "%s: I won't write compressed data to a terminal.\n%s: For help, type: `%s --help'.\n", b.prog, b.prog, b.prog)
		b.setStatus(1)
		return nil
	}
	var r io.Reader = b.inv.Stdin
	if b.o.src != srcI2O {
		f, err := b.inv.Open(in)
		if err != nil {
			fmt.Fprintf(b.inv.Stderr, "%s: Can't open input file %s: %s.\n", b.prog, in, errText(err))
			b.setStatus(1)
			return nil
		}
		defer f.Close()
		r = f
	}
	if b.o.src != srcF2F {
		b.verboseName(in)
		if err := b.compressStream(ctx, b.out, r, in, out); err != nil {
			return err
		}
		return b.flush(in, out)
	}
	f, done, err := b.inv.OpenUnfinished(out, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		fmt.Fprintf(b.inv.Stderr, "%s: Can't create output file %s: %s.\n", b.prog, out, errText(err))
		b.setStatus(1)
		return nil
	}
	defer done()
	b.verboseName(in)
	w := bufio.NewWriterSize(f, 64*1024)
	err = b.compressStream(ctx, w, r, in, out)
	if err == nil {
		if err = w.Flush(); err != nil {
			err = b.ioError(err, true, in, out)
		}
	}
	if err == nil {
		if merr := b.setMode(out, fi); merr != nil {
			err = b.ioError(merr, true, in, out)
		}
	}
	if cerr := f.Close(); cerr != nil && err == nil {
		err = b.ioError(cerr, true, in, out)
	}
	if err != nil {
		if ctx.Err() != nil {
			_ = b.remove(out)
		}
		return err
	}
	b.setTimes(out, fi)
	done()
	if !b.o.keep {
		// Windows refuses to remove a file that is open.
		if c, ok := r.(io.Closer); ok {
			_ = c.Close()
		}
		if err := b.remove(in); err != nil {
			return b.ioError(err, false, in, out)
		}
	}
	return nil
}

// countWriter counts the bytes written to w, and keeps the error of a
// write.
type countWriter struct {
	w    io.Writer
	n    int64
	werr error
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if err != nil && c.werr == nil {
		c.werr = err
	}
	return n, err
}

// err returns the error of the write to w, which the compressor can wrap,
// or err when no write failed.
func (c *countWriter) err(err error) error {
	if c.werr != nil {
		return c.werr
	}
	return err
}

// compressStream compresses r into w, as compressStream of bzip2 does, and
// writes the sizes for -v. in and out name the input and the output in
// the messages. It returns an error of the standard output, or a *bail.
func (b *bz) compressStream(ctx context.Context, w io.Writer, r io.Reader, in, out string) error {
	cw := &countWriter{w: w}
	zw, err := bzip2w.NewWriter(cw, &bzip2w.WriterConfig{Level: b.o.level})
	if err != nil {
		return b.ioError(err, true, in, out)
	}
	writeErr := func(err error) error {
		return b.writeFailed(err, in, out)
	}
	buf := make([]byte, 5000)
	var total int64
	for {
		n, rerr := r.Read(buf)
		if ctx.Err() != nil {
			_ = b.remove(out)
			return ctx.Err()
		}
		if n > 0 {
			total += int64(n)
			if _, err := zw.Write(buf[:n]); err != nil {
				return writeErr(cw.err(err))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return b.ioError(rerr, true, in, out)
		}
	}
	if err := zw.Close(); err != nil {
		return writeErr(cw.err(err))
	}
	if b.o.verbose == 0 {
		return nil
	}
	if total == 0 {
		fmt.Fprintf(b.inv.Stderr, " no data compressed.\n")
		return nil
	}
	fin, fout := float64(total), float64(cw.n)
	fmt.Fprintf(b.inv.Stderr, "%6.3f:1, %6.3f bits/byte, %5.2f%% saved, %s in, %s out.\n",
		fin/fout, 8*fout/fin, 100*(1-fout/fin), strconv.FormatInt(total, 10), strconv.FormatInt(cw.n, 10))
	return nil
}
