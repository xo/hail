// Package bzip2 holds the applets bunzip2 and bzcat, which follow bzip2
// 1.0.8 (D47, D51). They decompress with compress/bzip2. Go has no
// compressor of bzip2, so -z is refused. bzip2 reads its flags by hand,
// among the files and in any order, and so do the applets.
package bzip2

import (
	"bufio"
	"compress/bzip2"
	"context"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// The applets.
var (
	// Bunzip2 is the applet bunzip2.
	Bunzip2 = &applet.Command{Name: "bunzip2", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, false)
	}}
	// Bzcat is the applet bzcat.
	Bzcat = &applet.Command{Name: "bzcat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, true)
	}}
)

// recoverText ends the report of a damaged file.
const recoverText = "You can use the `bzip2recover' program to attempt to recover\ndata from undamaged sections of corrupted files.\n\n"

// options holds the flags.
type options struct {
	stdout  bool
	force   bool
	keep    bool
	test    bool
	quiet   bool
	verbose bool
}

// bz runs one command line.
type bz struct {
	inv    *applet.Invocation
	o      options
	prog   string
	status int
	// errors counts the calls of setStatus, to know whether a file failed.
	errors int
	out    *bufio.Writer
	// failed is true when a test with -t failed, and bad when the last
	// file was damaged.
	failed bool
	bad    bool
	// garbage is true when the last file had trailing garbage.
	garbage bool
	// pad is the length of the longest name, to which -v pads.
	pad int
}

// spec returns the flags, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "decompress each FILE, or the standard input, from the format of bzip2",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("decompress", "decompress, which is the only action of hail", ox.Short("d")).
			Bool("compress", "compress, which hail cannot do", ox.Short("z")).
			Bool("keep", "keep the input files", ox.Short("k")).
			Bool("force", "overwrite files that exist", ox.Short("f")).
			Bool("test", "test the compressed files", ox.Short("t")).
			Bool("stdout", "write to the standard output", ox.Short("c")).
			Bool("quiet", "write fewer messages", ox.Short("q")).
			Bool("verbose", "write the name of each file", ox.Short("v")).
			Bool("license", "show the version", ox.Short("L")).
			Bool("small", "do nothing more; hail does not save memory", ox.Short("s")).
			Bool("fast", "do nothing; the block size matters only for compression", ox.Short("1")).
			Bool("best", "do nothing; the block size matters only for compression", ox.Short("9")),
	}
}

// help writes the help to w.
func help(inv *applet.Invocation, w io.Writer) {
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	c.Stdout = w
	c.Parse(spec())
}

// run runs bunzip2, and bzcat with cat.
func run(ctx context.Context, inv *applet.Invocation, cat bool) applet.Result {
	b := &bz{inv: inv, prog: inv.ShortName()}
	b.o.stdout = cat
	var files []string
	flags := true
	// bzip2 reads the words of BZIP2 and then of BZIP before its command
	// line, as if they came first on it.
	args, _ := inv.EnvArgs(func(v string) ([]string, error) { return applet.Fields(v), nil }, "BZIP2", "BZIP")
	for _, a := range args[1:] {
		switch {
		case !flags || a == "-" || !strings.HasPrefix(a, "-"):
			files = append(files, a)
			continue
		case a == "--":
			flags = false
			continue
		}
		if res, ok := b.flag(a); !ok {
			return res
		}
	}
	if b.o.stdout && b.o.test {
		fmt.Fprintf(inv.Stderr, "%s: -c and -t cannot be used together.\n", b.prog)
		return applet.Exit(1)
	}
	for _, f := range files {
		b.pad = max(b.pad, len(f))
	}
	b.out = bufio.NewWriterSize(inv.Stdout, 32*1024)
	if len(files) == 0 {
		files = []string{"-"}
	}
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if err := b.file(ctx, name); err != nil {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			return inv.WriteError(err)
		}
	}
	if err := b.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if b.failed && !b.o.quiet {
		fmt.Fprintf(inv.Stderr, "\n%s", recoverText)
	}
	return applet.Exit(b.status)
}

// flag reads the flag word a. It returns false with the result of a
// flag that ends the run.
func (b *bz) flag(a string) (applet.Result, bool) {
	if strings.HasPrefix(a, "--") {
		switch a {
		case "--stdout":
			b.o.stdout = true
		case "--decompress", "--small", "--fast", "--best", "--repetitive-fast", "--repetitive-best", "--exponential":
		case "--force":
			b.o.force = true
		case "--keep":
			b.o.keep = true
		case "--test":
			b.o.test = true
		case "--quiet":
			b.o.quiet = true
		case "--verbose":
			b.o.verbose = true
		case "--help":
			help(b.inv, b.inv.Stdout)
			return applet.Exit(0), false
		case "--version", "--license":
			b.inv.WriteVersion()
			return applet.Exit(0), false
		case "--compress":
			return b.noCompress(), false
		default:
			return b.badFlag(a), false
		}
		return applet.Result{}, true
	}
	for _, c := range a[1:] {
		switch c {
		case 'c':
			b.o.stdout = true
		case 'd', 's':
		case 'f':
			b.o.force = true
		case 'k':
			b.o.keep = true
		case 't':
			b.o.test = true
		case 'q':
			b.o.quiet = true
		case 'v':
			b.o.verbose = true
		case 'h':
			help(b.inv, b.inv.Stdout)
			return applet.Exit(0), false
		case 'L', 'V':
			b.inv.WriteVersion()
			return applet.Exit(0), false
		case 'z':
			return b.noCompress(), false
		default:
			if c >= '1' && c <= '9' {
				continue
			}
			return b.badFlag(a), false
		}
	}
	return applet.Result{}, true
}

// badFlag reports the bad flag a, and writes the help.
func (b *bz) badFlag(a string) applet.Result {
	fmt.Fprintf(b.inv.Stderr, "%s: Bad flag `%s'\n", b.prog, a)
	help(b.inv, b.inv.Stderr)
	return applet.Exit(1)
}

// noCompress refuses -z.
func (b *bz) noCompress() applet.Result {
	fmt.Fprintf(b.inv.Stderr, "%s: hail cannot compress in the format of bzip2\n", b.prog)
	return applet.Exit(1)
}

// setStatus raises the status to s.
func (b *bz) setStatus(s int) {
	b.errors++
	if s == 2 {
		b.bad = true
	}
	b.status = max(b.status, s)
}

// suffixes holds the suffixes of bzip2 and the suffix of the file that
// each gives.
var suffixes = []struct{ in, out string }{
	{".bz2", ""}, {".bz", ""}, {".tbz2", ".tar"}, {".tbz", ".tar"},
}

// outName returns the name of the file that decompressing name gives.
func outName(name string) (string, bool) {
	for _, s := range suffixes {
		if strings.HasSuffix(name, s.in) && len(name) > len(s.in) {
			return name[:len(name)-len(s.in)] + s.out, true
		}
	}
	return name + ".out", false
}

// file decompresses the file name, or the standard input for "-". It
// returns only an error of the standard output.
func (b *bz) file(ctx context.Context, name string) error {
	if name == "-" {
		var w io.Writer = b.out
		if b.o.test {
			w = io.Discard
		}
		return b.decompress(ctx, w, b.inv.Stdin, "(stdin)", "(stdout)", "")
	}
	fi, err := b.inv.Stat(name)
	if err != nil {
		fmt.Fprintf(b.inv.Stderr, "%s: Can't open input file %s: %s.\n", b.prog, name, applet.ErrorText(err))
		b.setStatus(1)
		return nil
	}
	if fi.IsDir() {
		fmt.Fprintf(b.inv.Stderr, "%s: Input file %s is a directory.\n", b.prog, name)
		b.setStatus(1)
		return nil
	}
	if !fi.Mode().IsRegular() {
		fmt.Fprintf(b.inv.Stderr, "%s: Input file %s is not a normal file.\n", b.prog, name)
		b.setStatus(1)
		return nil
	}
	f, err := b.inv.Open(name)
	if err != nil {
		fmt.Fprintf(b.inv.Stderr, "%s: Can't open input file %s: %s.\n", b.prog, name, applet.ErrorText(err))
		b.setStatus(1)
		return nil
	}
	defer f.Close()
	switch {
	case b.o.test:
		b.verboseName(name)
		return b.decompress(ctx, io.Discard, f, name, "", "")
	case b.o.stdout:
		b.verboseName(name)
		before := b.errors
		if err := b.decompress(ctx, b.out, f, name, "(stdout)", ""); err != nil || !b.o.verbose {
			return err
		}
		if b.errors == before {
			fmt.Fprintf(b.inv.Stderr, "  done\n")
		}
		return nil
	}
	out, ok := outName(name)
	if !ok && !b.o.quiet {
		fmt.Fprintf(b.inv.Stderr, "%s: Can't guess original name for %s -- using %s\n", b.prog, name, out)
	}
	if _, err := b.inv.Lstat(out); err == nil {
		if !b.o.force {
			fmt.Fprintf(b.inv.Stderr, "%s: Output file %s already exists.\n", b.prog, out)
			b.setStatus(1)
			return nil
		}
		if fsys, rel, err := b.inv.Resolve(out); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}
	if !b.decompressFile(ctx, f, name, out, fi) {
		return nil
	}
	if b.o.verbose {
		fmt.Fprintf(b.inv.Stderr, "  done\n")
	}
	if !b.o.keep {
		// Windows refuses to remove a file that is open.
		_ = f.Close()
		if fsys, rel, err := b.inv.Resolve(name); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}
	return nil
}

// verboseName writes the name of a file for -v, padded to the longest.
func (b *bz) verboseName(name string) {
	if b.o.verbose {
		fmt.Fprintf(b.inv.Stderr, "  %s: %s", name, strings.Repeat(" ", b.pad-len(name)))
	}
}

// decompressFile decompresses in into the new file out, a piece at a
// time, and gives it the mode and the times of fi. Like bzip2, it creates
// out with the mode 600 before it reads, keeps that mode after trailing
// garbage, and deletes out after an error. It reports false after an
// error.
func (b *bz) decompressFile(ctx context.Context, in io.Reader, name, out string, fi fs.FileInfo) bool {
	f, err := b.inv.OpenFile(out, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		b.createError(out, err)
		return false
	}
	b.verboseName(name)
	b.bad = false
	w := bufio.NewWriterSize(f, 64*1024)
	err = b.decompress(ctx, w, in, name, out, out)
	if err == nil {
		err = w.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || b.bad || ctx.Err() != nil {
		if fsys, rel, rerr := b.inv.Resolve(out); rerr == nil {
			_ = vfs.Remove(fsys, rel)
		}
		if err != nil && ctx.Err() == nil {
			b.createError(out, err)
		}
		return false
	}
	if !b.garbage {
		if fsys, rel, rerr := b.inv.Resolve(out); rerr == nil {
			err = vfs.Chmod(fsys, rel, fi.Mode().Perm())
			_ = vfs.Chtimes(fsys, rel, fi.ModTime(), fi.ModTime(), true)
		}
	}
	if err != nil {
		b.createError(out, err)
		return false
	}
	return true
}

// createError reports that the output file name cannot be created or
// written.
func (b *bz) createError(name string, err error) {
	fmt.Fprintf(b.inv.Stderr, "%s: Can't create output file %s: %s.\n", b.prog, name, applet.ErrorText(err))
	b.setStatus(1)
}

// The errors of compress/bzip2, by their text.
const (
	errMagic        = "bzip2 data invalid: bad magic value"
	errContinuation = "bzip2 data invalid: bad magic value in continuation file"
	errChecksum     = "checksum mismatch"
)

// ctxReader stops a read when the context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// decompress writes the data of in to w. name names the input and out the
// output in the messages, and remove names the file to delete after an
// error, or "". It returns only an error of the output.
func (b *bz) decompress(ctx context.Context, w io.Writer, in io.Reader, name, out, remove string) error {
	// bzip2 reads the data in pieces of 5000 bytes, and writes each piece
	// that it reads whole. It checks a block, and the end of the stream,
	// in the read that gives the last byte of the block, and after an
	// error it writes nothing of that read. So the data streams to w a
	// piece at a time, one piece behind the reader. After an error, the
	// piece that the error cut is left out, and so is the piece before
	// it when the error came before any byte of the next piece. The
	// garbage after the end of the stream is not an error of the data.
	b.garbage = false
	r := bzip2.NewReader(&ctxReader{ctx, in})
	piece, held := make([]byte, 5000), make([]byte, 0, 5000)
	var err error
	for {
		var n int
		n, err = io.ReadFull(r, piece)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			err = nil
		}
		whole := err == nil && n == len(piece)
		if whole || err == nil || err.Error() == errContinuation || n > 0 {
			if _, werr := w.Write(held); werr != nil {
				return werr
			}
		}
		if whole {
			piece, held = held[:cap(held)], piece
			continue
		}
		if err == nil || err.Error() == errContinuation {
			if _, werr := w.Write(piece[:n]); werr != nil {
				return werr
			}
		}
		break
	}
	switch {
	case err == nil:
		if b.o.test && b.o.verbose {
			fmt.Fprintf(b.inv.Stderr, "  ok\n")
		}
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	}
	text := err.Error()
	switch {
	case text == errContinuation:
		if !b.o.quiet {
			if b.o.test && b.o.verbose {
				fmt.Fprintf(b.inv.Stderr, "\n")
			}
			fmt.Fprintf(b.inv.Stderr, "\n%s: %s: trailing garbage after EOF ignored\n", b.prog, name)
		}
		if b.o.test && b.o.verbose {
			fmt.Fprintf(b.inv.Stderr, "  ok\n")
		}
		b.garbage = true
		return nil
	case text == errMagic && b.o.test:
		b.failed = true
		if b.o.verbose {
			fmt.Fprintf(b.inv.Stderr, "  bad magic number (file not created by bzip2)\n")
		} else {
			fmt.Fprintf(b.inv.Stderr, "%s: %s: bad magic number (file not created by bzip2)\n", b.prog, name)
		}
		b.setStatus(2)
		return nil
	case text == errMagic:
		fmt.Fprintf(b.inv.Stderr, "%s: %s is not a bzip2 file.\n", b.prog, name)
		b.setStatus(2)
		return nil
	}
	if b.o.test && strings.HasSuffix(text, errChecksum) {
		b.failed = true
		if b.o.verbose {
			fmt.Fprintf(b.inv.Stderr, "  data integrity (CRC) error in data\n")
		} else {
			fmt.Fprintf(b.inv.Stderr, "%s: %s: data integrity (CRC) error in data\n", b.prog, name)
		}
		b.setStatus(2)
		return nil
	}
	if b.o.test {
		b.failed = true
		if b.o.verbose {
			fmt.Fprintf(b.inv.Stderr, "\n")
		}
	}
	if strings.HasSuffix(text, errChecksum) {
		fmt.Fprintf(b.inv.Stderr, "\n%s: Data integrity error when decompressing.\n", b.prog)
	} else {
		fmt.Fprintf(b.inv.Stderr, "\n%s: Compressed file ends unexpectedly;\n\tperhaps it is corrupted?  *Possible* reason follows.\n%s: Success\n", b.prog, b.prog)
	}
	if out == "" {
		out = "(none)"
	}
	fmt.Fprintf(b.inv.Stderr, "\tInput file = %s, output file = %s\n\nIt is possible that the compressed file(s) have become corrupted.\nYou can use the -tvv option to test integrity of such files.\n\n%s", name, out, recoverText)
	if remove != "" {
		fmt.Fprintf(b.inv.Stderr, "%s: Deleting output file %s, if it exists.\n", b.prog, remove)
	}
	b.setStatus(2)
	return nil
}
