// Package bzip2 holds the applets bzip2, bunzip2 and bzcat, which follow
// bzip2 1.0.8 (D47, D51). They decompress with compress/bzip2, and compress
// with the package bzip2w, a copy of the writer of
// github.com/dsnet/compress/bzip2. The compressed bytes differ from those
// of bzip2, which D63 allows: bzip2 reads them, and the applets read what
// bzip2 writes. bzip2 reads its flags by hand, among the files and in
// any order, and so do the applets.
package bzip2

import (
	"bufio"
	"context"
	"errors"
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
	// Bzip2 is the applet bzip2, which compresses by default.
	Bzip2 = &applet.Command{Name: "bzip2", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, opCompress, false)
	}}
	// Bunzip2 is the applet bunzip2.
	Bunzip2 = &applet.Command{Name: "bunzip2", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, opDecompress, false)
	}}
	// Bzcat is the applet bzcat.
	Bzcat = &applet.Command{Name: "bzcat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, opDecompress, true)
	}}
)

// recoverText ends the report of a damaged file.
const recoverText = "You can use the `bzip2recover' program to attempt to recover\ndata from undamaged sections of corrupted files.\n\n"

// adviseText is the advice of bzip2 after a damaged file.
const adviseText = "\nIt is possible that the compressed file(s) have become corrupted.\nYou can use the -tvv option to test integrity of such files.\n\n" + recoverText

// opMode is what bzip2 does.
type opMode int

// The operations.
const (
	opCompress opMode = iota
	opDecompress
	opTest
)

// srcMode says where the data comes from and goes to.
type srcMode int

// The modes of the sources: from the standard input to the standard
// output, from a file to a file, and from a file to the standard output.
const (
	srcI2O srcMode = iota
	srcF2F
	srcF2O
)

// options holds the flags.
type options struct {
	op      opMode
	src     srcMode
	force   bool
	keep    bool
	small   bool
	quiet   bool
	verbose int
	// level is the size of a block, in units of 100k.
	level int
}

// bail ends bzip2 after the message of an error, with its status.
type bail struct {
	status int
}

func (b *bail) Error() string {
	return fmt.Sprintf("bzip2 ends with the status %d", b.status)
}

// bz runs one command line.
type bz struct {
	inv    *applet.Invocation
	o      options
	prog   string
	status int
	out    *bufio.Writer
	// failed is true when a test with -t failed.
	failed bool
	// garbage is true when the last file had trailing garbage.
	garbage bool
	// outExisted is true when the output file of the last file existed
	// before.
	outExisted bool
	// longest is the length of the longest name, at least 7, to which -v
	// pads.
	longest int
	// names counts the names of files, and processed the files started.
	names, processed int
}

// spec returns the flags, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "compress or decompress each FILE, or the standard input, in the format of bzip2",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("decompress", "decompress", ox.Short("d")).
			Bool("compress", "compress", ox.Short("z")).
			Bool("keep", "keep the input files", ox.Short("k")).
			Bool("force", "overwrite files that exist", ox.Short("f")).
			Bool("test", "test the compressed files", ox.Short("t")).
			Bool("stdout", "write to the standard output", ox.Short("c")).
			Bool("quiet", "write fewer messages", ox.Short("q")).
			Bool("verbose", "write the name of each file", ox.Short("v")).
			Bool("license", "show the version", ox.Short("L")).
			Bool("small", "compress in blocks of at most 200k", ox.Short("s")).
			Bool("fast", "compress in blocks of 100k; -2 to -8 give the sizes between", ox.Short("1")).
			Bool("best", "compress in blocks of 900k, which is the default", ox.Short("9")),
	}
}

// help writes the help to w.
func help(inv *applet.Invocation, w io.Writer) {
	c := *inv
	c.Args = []string{inv.Args[0], "--help"}
	c.Stdout = w
	c.Parse(spec())
}

// run runs the applets, with the operation op, and with cat for bzcat.
func run(ctx context.Context, inv *applet.Invocation, op opMode, cat bool) applet.Result {
	b := &bz{inv: inv, prog: inv.ShortName(), longest: 7}
	// bzip2 chooses what it does by the name that runs it.
	if strings.Contains(b.prog, "unzip") || strings.Contains(b.prog, "UNZIP") {
		op = opDecompress
	}
	for _, s := range []string{"z2cat", "Z2CAT", "zcat", "ZCAT"} {
		if strings.Contains(b.prog, s) {
			op, cat = opDecompress, true
		}
	}
	// bzip2 reads the words of BZIP2 and then of BZIP before its command
	// line, as if they came first on it.
	args, _ := inv.EnvArgs(func(v string) ([]string, error) { return applet.Fields(v), nil }, "BZIP2", "BZIP")
	args = args[1:]
	var files []string
	flags := true
	for _, a := range args {
		switch {
		case a == "--" && flags:
			flags = false
		case flags && strings.HasPrefix(a, "-"):
		default:
			files = append(files, a)
			b.longest = max(b.longest, len(a))
		}
	}
	b.names = len(files)
	b.o.op, b.o.level = op, 9
	b.o.src = srcF2F
	if cat {
		b.o.src = srcF2O
	}
	if len(files) == 0 {
		b.o.src = srcI2O
	}
	// bzip2 reads the short flags first, and then the long flags.
	for _, a := range args {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") {
			if res, ok := b.shortFlags(a); !ok {
				return res
			}
		}
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		if res, ok := b.longFlag(a); !ok {
			return res
		}
	}
	b.o.verbose = min(b.o.verbose, 4)
	if b.o.op == opCompress && b.o.small && b.o.level > 2 {
		b.o.level = 2
	}
	if b.o.op == opTest && b.o.src == srcF2O {
		fmt.Fprintf(inv.Stderr, "%s: -c and -t cannot be used together.\n", b.prog)
		return applet.Exit(1)
	}
	if b.o.src == srcF2O && len(files) == 0 {
		b.o.src = srcI2O
	}
	b.out = bufio.NewWriterSize(inv.Stdout, 32*1024)
	if b.o.src == srcI2O {
		files = []string{""}
	}
	for _, name := range files {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if name != "" {
			b.processed++
		}
		var err error
		if b.o.op == opCompress {
			err = b.compress(ctx, name)
		} else {
			err = b.file(ctx, name)
		}
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		var e *bail
		if errors.As(err, &e) {
			// bzip2 ends at once, and the standard output may be what
			// failed.
			_ = b.out.Flush()
			return applet.Exit(max(b.status, e.status))
		}
		return inv.WriteError(err)
	}
	if err := b.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if b.failed {
		if !b.o.quiet {
			fmt.Fprintf(inv.Stderr, "\n%s", recoverText)
		}
		b.setStatus(2)
	}
	return applet.Exit(b.status)
}

// shortFlags reads the word a of short flags. It returns false with the
// result of a flag that ends the run.
func (b *bz) shortFlags(a string) (applet.Result, bool) {
	for _, c := range a[1:] {
		switch c {
		case 'c':
			b.o.src = srcF2O
		case 'd':
			b.o.op = opDecompress
		case 'z':
			b.o.op = opCompress
		case 'f':
			b.o.force = true
		case 't':
			b.o.op = opTest
		case 'k':
			b.o.keep = true
		case 's':
			b.o.small = true
		case 'q':
			b.o.quiet = true
		case 'v':
			b.o.verbose++
		case 'h':
			help(b.inv, b.inv.Stdout)
			return applet.Exit(0), false
		case 'L', 'V':
			b.inv.WriteVersion()
			return applet.Exit(0), false
		default:
			if c >= '1' && c <= '9' {
				b.o.level = int(c - '0')
				continue
			}
			return b.badFlag(a), false
		}
	}
	return applet.Result{}, true
}

// longFlag reads the word a, when it is a long flag. It returns false
// with the result of a flag that ends the run.
func (b *bz) longFlag(a string) (applet.Result, bool) {
	switch a {
	case "--stdout":
		b.o.src = srcF2O
	case "--decompress":
		b.o.op = opDecompress
	case "--compress":
		b.o.op = opCompress
	case "--force":
		b.o.force = true
	case "--test":
		b.o.op = opTest
	case "--keep":
		b.o.keep = true
	case "--small":
		b.o.small = true
	case "--quiet":
		b.o.quiet = true
	case "--version", "--license":
		b.inv.WriteVersion()
		return applet.Exit(0), false
	case "--exponential":
	case "--repetitive-best", "--repetitive-fast":
		fmt.Fprintf(b.inv.Stderr, "%s: %s is redundant in versions 0.9.5 and above\n", b.prog, a)
	case "--fast":
		b.o.level = 1
	case "--best":
		b.o.level = 9
	case "--verbose":
		b.o.verbose++
	case "--help":
		help(b.inv, b.inv.Stdout)
		return applet.Exit(0), false
	default:
		if strings.HasPrefix(a, "--") {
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

// setStatus raises the status to s.
func (b *bz) setStatus(s int) {
	b.status = max(b.status, s)
}

// suffixes holds the suffixes of bzip2 and the suffix of the file that
// each gives.
var suffixes = []struct{ in, out string }{
	{".bz2", ""}, {".bz", ""}, {".tbz2", ".tar"}, {".tbz", ".tar"},
}

// verboseName writes the name of a file for -v, padded to the longest.
func (b *bz) verboseName(name string) {
	if b.o.verbose > 0 {
		fmt.Fprintf(b.inv.Stderr, "  %s: %s", name, strings.Repeat(" ", max(b.longest-len(name), 0)))
	}
}

// fail ends bzip2 with the status ec, as cleanUpAndFail of bzip2 does.
// When remove is true, it deletes the output file out of the input file
// in, if in still exists.
func (b *bz) fail(ec int, remove bool, in, out string) error {
	if remove && b.o.src == srcF2F && b.o.op != opTest {
		if _, err := b.inv.Stat(in); err == nil {
			if !b.o.quiet {
				fmt.Fprintf(b.inv.Stderr, "%s: Deleting output file %s, if it exists.\n", b.prog, out)
			}
			fsys, rel, err := b.inv.Resolve(out)
			if err == nil {
				err = vfs.Remove(fsys, rel)
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(b.inv.Stderr, "%s: WARNING: deletion of output file (apparently) failed.\n", b.prog)
			}
		} else {
			fmt.Fprintf(b.inv.Stderr, "%s: WARNING: deletion of output file suppressed\n", b.prog)
			fmt.Fprintf(b.inv.Stderr, "%s:    since input file no longer exists.  Output file\n", b.prog)
			fmt.Fprintf(b.inv.Stderr, "%s:    `%s' may be incomplete.\n", b.prog, out)
			fmt.Fprintf(b.inv.Stderr, "%s:    I suggest doing an integrity test (bzip2 -tv) of it.\n", b.prog)
		}
	}
	if !b.o.quiet && b.names > 0 && b.processed < b.names {
		fmt.Fprintf(b.inv.Stderr, "%s: WARNING: some files have not been processed:\n%s:    %d specified on command line, %d not processed yet.\n\n",
			b.prog, b.prog, b.names, b.names-b.processed)
	}
	return &bail{ec}
}

// ioError reports the error err of a read or a write, and ends bzip2, as
// ioError of bzip2 does.
func (b *bz) ioError(err error, remove bool, in, out string) error {
	fmt.Fprintf(b.inv.Stderr, "\n%s: I/O or other error, bailing out.  Possible reason follows.\n%s: %s\n", b.prog, b.prog, applet.ErrorText(err))
	b.showNames(in, out)
	return b.fail(1, remove, in, out)
}

// writeFailed reports the error err of a write to the output out. A pipe
// without a reader ends bzip2 as SIGPIPE does, so its error goes back to
// run as it is.
func (b *bz) writeFailed(err error, in, out string) error {
	if out == "(stdout)" && applet.IsPipe(err) {
		return err
	}
	return b.ioError(err, true, in, out)
}

// flush writes what the standard output holds, as bzip2 does after each
// file.
func (b *bz) flush(in, out string) error {
	if err := b.out.Flush(); err != nil {
		return b.writeFailed(err, in, out)
	}
	return nil
}

// showNames writes the names of the input and the output after an error.
func (b *bz) showNames(in, out string) {
	if !b.o.quiet {
		fmt.Fprintf(b.inv.Stderr, "\tInput file = %s, output file = %s\n", in, out)
	}
}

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

// otherLinks returns the number of other hard links to the file name, as
// countHardLinks of bzip2 does with lstat.
func (b *bz) otherLinks(name string) uint64 {
	fi, err := b.inv.Lstat(name)
	if err != nil {
		return 0
	}
	if st, ok := vfs.StatOf(fi); ok && st.Nlink > 1 {
		return st.Nlink - 1
	}
	return 0
}

// isRegular reports whether name is a regular file, by lstat, as
// notAStandardFile of bzip2 does.
func (b *bz) isRegular(name string) bool {
	fi, err := b.inv.Lstat(name)
	return err == nil && fi.Mode().IsRegular()
}

// exists reports whether the file name opens, as fileExists of bzip2
// does with fopen.
func (b *bz) exists(name string) bool {
	f, err := b.inv.Open(name)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// remove deletes the file name, and returns the error.
func (b *bz) remove(name string) error {
	fsys, rel, err := b.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// setTimes gives the file name the times of the input file fi, as
// applySavedTimeInfoToOutputFile of bzip2 does.
func (b *bz) setTimes(name string, fi fs.FileInfo) {
	atime := fi.ModTime()
	if st, ok := vfs.StatOf(fi); ok && !st.Atime.IsZero() {
		atime = st.Atime
	}
	if fsys, rel, err := b.inv.Resolve(name); err == nil {
		_ = vfs.Chtimes(fsys, rel, atime, fi.ModTime(), true)
	}
}

// setMode gives the file name the mode and the owner of the input file fi,
// as applySavedFileAttrToOutputFile of bzip2 does. It returns an error of
// the mode. A failure to set the owner is not an error.
func (b *bz) setMode(name string, fi fs.FileInfo) error {
	fsys, rel, err := b.inv.Resolve(name)
	if err != nil {
		return err
	}
	if err := vfs.Chmod(fsys, rel, fi.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		return err
	}
	if st, ok := vfs.StatOf(fi); ok {
		_ = vfs.Chown(fsys, rel, st.UID, st.GID)
	}
	return nil
}
