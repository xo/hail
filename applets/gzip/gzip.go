// Package gzip holds the applets gzip, gunzip, zcat and gzcat, which follow
// GNU gzip (D47, D51). gunzip and zcat of GNU are scripts that run gzip -d
// and gzip -dc, so all three name gzip in their messages. gzcat is the name
// of zcat on macOS and the BSD systems, which GNU gzip does not have. It
// does what zcat does, and names gzcat in its messages. The compressed
// bytes come from compress/flate, and differ from the bytes of GNU gzip,
// which D63 allows. The file format, the names, the messages and the
// decompressed bytes are the same, and each program reads what the other
// writes (W156). gzip -d reads the .Z files of compress too, and not the
// files of pack and of lzh, nor a zip archive, which GNU gzip also reads.
package gzip

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// The applets.
var (
	// Gzip is the applet gzip.
	Gzip = &applet.Command{Name: "gzip", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, "gzip", false, false)
	}}
	// Gunzip is the applet gunzip.
	Gunzip = &applet.Command{Name: "gunzip", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, "gzip", true, false)
	}}
	// Zcat is the applet zcat.
	Zcat = &applet.Command{Name: "zcat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, "gzip", true, true)
	}}
	// Gzcat is the applet gzcat.
	Gzcat = &applet.Command{Name: "gzcat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, "gzcat", true, true)
	}}
)

// options holds the flags of gzip.
type options struct {
	stdout     bool
	decompress bool
	force      bool
	keep       bool
	list       bool
	noName     bool
	name       bool
	quiet      bool
	recursive  bool
	suffix     string
	test       bool
	verbose    bool
	level      int
}

// gz runs one command line.
type gz struct {
	inv *applet.Invocation
	// name is the name of the program in the messages.
	name   string
	o      options
	status int
	// ended is true after an error that ends gzip.
	ended bool
	out   *bufio.Writer
	// listed counts the files that -l listed, and the sums are their
	// totals.
	listed        int
	sumIn, sumOut int64
	lastOverhead  int64
}

// run runs gzip, and gunzip with decompress, and zcat with cat. The messages
// name the program program.
func run(ctx context.Context, inv *applet.Invocation, program string, decompress, cat bool) applet.Result {
	g := &gz{inv: inv, name: program}
	g.o = options{decompress: decompress, stdout: cat, suffix: ".gz", level: envLevel(inv, 6)}
	level := func(n int) func(*ox.Context) {
		return func(*ox.Context) { g.o.level = n }
	}
	args := inv.Args
	for _, a := range args[1:] {
		if a == "--" {
			break
		}
		if a == "-h" {
			args = []string{args[0], "--help"}
			break
		}
		if a == "-V" {
			args = []string{args[0], "--version"}
			break
		}
	}
	c := *inv
	c.Args = args
	flags := ox.Flags().
		Bool("ascii", "do nothing, as on a system of Unix", ox.Short("a")).
		Bool("stdout", "write to the standard output, and keep the files", ox.Short("c"), ox.Bind(&g.o.stdout), ox.Aliases("to-stdout")).
		Bool("decompress", "decompress", ox.Short("d"), ox.Bind(&g.o.decompress), ox.Aliases("uncompress")).
		Bool("force", "overwrite files, compress links, and pass data that is not compressed through with -dc", ox.Short("f"), ox.Bind(&g.o.force)).
		Bool("keep", "keep the input files", ox.Short("k"), ox.Bind(&g.o.keep)).
		Bool("list", "list the sizes of each compressed file", ox.Short("l"), ox.Bind(&g.o.list)).
		Bool("no-name", "do not save the name and the time of the file, or do not use them when decompressing", ox.Short("n"), ox.Bind(&g.o.noName)).
		Bool("name", "save the name and the time of the file, or use them when decompressing", ox.Short("N"), ox.Bind(&g.o.name)).
		Hook("quiet", "write no warnings", func(*ox.Context) { g.o.quiet, g.o.verbose = true, false }, ox.Short("q")).
		Bool("recursive", "compress the files in each directory, and below it", ox.Short("r"), ox.Bind(&g.o.recursive)).
		String("suffix", "use the suffix SUF in place of .gz", ox.Short("S"), ox.Spec("SUF"), ox.Bind(&g.o.suffix)).
		Bool("synchronous", "do nothing more; hail does not sync the files").
		Bool("test", "test the compressed files", ox.Short("t"), ox.Bind(&g.o.test)).
		Hook("verbose", "write the name and the ratio of each file", func(*ox.Context) { g.o.quiet, g.o.verbose = false, true }, ox.Short("v")).
		Hook("fast", "compress faster", level(1), ox.Short("1")).
		Hook("best", "compress better", level(9), ox.Short("9")).
		Bool("rsyncable", "do nothing more; hail does not make rsyncable files")
	for n := 2; n <= 8; n++ {
		d := fmt.Sprint(n)
		flags = flags.Hook("level-"+d, "compress at the level "+d+", from 1 to 9", level(n), ox.Short(d), ox.ShortOnly())
	}
	var msg bytes.Buffer
	c.Stderr = &msg
	operands, res, ok := c.Parse(applet.Spec{
		Usage:    "compress or decompress each FILE, or the standard input, in the format of gzip",
		Operands: "[FILE]...",
		Flags:    flags,
	})
	if !ok {
		// gunzip and zcat of GNU are scripts that run gzip, and gzip
		// quotes the help as `gzip --help'. gzcat names itself, as gzip
		// does when it runs under another name.
		text := msg.String()
		name := inv.Name()
		if g.name == "gzip" {
			text = strings.Replace(text, name+": ", "gzip: ", 1)
		}
		text = strings.Replace(text, "'"+name+" --help'", "`"+g.name+" --help'", 1)
		_, _ = io.WriteString(inv.Stderr, text)
		return res
	}
	if g.o.suffix == "" || strings.Contains(g.o.suffix, "/") {
		g.errorf("%s: invalid suffix", inv.QuoteAlways(g.o.suffix))
		return applet.Exit(1)
	}
	if g.o.list || g.o.test {
		g.o.decompress = true
	}
	g.out = bufio.NewWriterSize(inv.Stdout, 32*1024)
	if len(operands) == 0 {
		operands = []string{"-"}
	}
	for _, name := range operands {
		if err := ctx.Err(); err != nil {
			return applet.Canceled(ctx)
		}
		if err := g.operand(ctx, name); err != nil {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			return inv.WriteError(err)
		}
		if g.ended {
			break
		}
	}
	// GNU gzip counts the operands, and not the files that it listed. It
	// writes no totals when all files are empty.
	if g.o.list && len(operands) > 1 && !g.ended && g.sumOut > 0 && !g.o.quiet {
		if g.o.verbose {
			fmt.Fprint(g.out, strings.Repeat(" ", 28))
		}
		g.listLine(g.sumIn, g.sumOut, g.sumIn-g.lastOverhead, "(totals)")
	}
	if err := g.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(g.status)
}

// errorf writes a message of gzip and sets the status 1.
func (g *gz) errorf(format string, args ...any) {
	fmt.Fprintf(g.inv.Stderr, "%s: %s\n", g.name, fmt.Sprintf(format, args...))
	g.status = 1
}

// warnf writes a warning and sets the status 2 when there is no error.
// With -q, it does neither.
func (g *gz) warnf(format string, args ...any) {
	if g.o.quiet {
		return
	}
	fmt.Fprintf(g.inv.Stderr, "%s: %s\n", g.name, fmt.Sprintf(format, args...))
	if g.status == 0 {
		g.status = 2
	}
}

// dataError reports the error err of the compressed data of name, after a
// blank line as GNU gzip writes it. As in GNU gzip, damaged data ends the
// run, and the files after it stay as they are. A file whose header gzip
// does not take does not end it. A wrong checksum or length ends it only
// when gzip writes the data, and not with -t and -l.
func (g *gz) dataError(name string, err error) {
	_ = g.out.Flush()
	g.status = 1
	var head headerError
	if errors.As(err, &head) {
		fmt.Fprintf(g.inv.Stderr, "%s: %s%s\n", g.name, g.inv.QuoteFile(name), head)
		return
	}
	var msg string
	var bits bitsError
	switch {
	case errors.Is(err, errNotGzip):
		msg = "not in gzip format"
	case errors.As(err, &bits):
		msg = bits.Error()
	case errors.Is(err, errLength):
		msg = "invalid compressed data--length error"
		g.ended = !g.o.test && !g.o.list
	case errors.Is(err, gzip.ErrChecksum):
		msg = "invalid compressed data--crc error"
		g.ended = !g.o.test && !g.o.list
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		msg = "unexpected end of file"
		g.ended = true
	case errors.Is(err, errCorrupt):
		msg = "corrupt input."
		g.ended = true
	default:
		msg = "invalid compressed data--format violated"
		g.ended = true
	}
	fmt.Fprintf(g.inv.Stderr, "\n%s: %s: %s\n", g.name, g.inv.QuoteFile(name), msg)
}

// knownSuffixes holds the suffixes that gunzip knows, after -S, and the suffix
// of the file that each gives.
var knownSuffixes = []struct{ in, out string }{
	{".gz", ""}, {"-gz", ""}, {".z", ""}, {"-z", ""}, {"_z", ""}, {".tgz", ".tar"}, {".taz", ".tar"},
}

// strip returns name without its compressed suffix, and false when it has
// none. The suffixes compare without case, as GNU gzip compares them.
func (g *gz) strip(name string) (string, bool) {
	lower := strings.ToLower(name)
	if s := strings.ToLower(g.o.suffix); strings.HasSuffix(lower, s) && len(name) > len(s) {
		return name[:len(name)-len(s)], true
	}
	for _, k := range knownSuffixes {
		if strings.HasSuffix(lower, k.in) && len(name) > len(k.in) {
			return name[:len(name)-len(k.in)] + k.out, true
		}
	}
	return name, false
}

// operand compresses or decompresses one operand. It returns only an
// error of the standard output.
func (g *gz) operand(ctx context.Context, name string) error {
	if name == "-" {
		return g.stream(ctx)
	}
	fi, err := g.inv.Lstat(name)
	if err != nil && g.o.decompress {
		if _, ok := g.strip(name); !ok {
			if fi2, err2 := g.inv.Lstat(name + g.o.suffix); err2 == nil {
				name, fi, err = name+g.o.suffix, fi2, nil
			} else {
				name, err = name+g.o.suffix, err2
			}
		}
	}
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		return nil
	}
	if fi.Mode()&fs.ModeSymlink != 0 && !g.o.stdout && !g.o.force {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(syscall.ELOOP))
		return nil
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		if fi, err = g.inv.Stat(name); err != nil {
			g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
			return nil
		}
	}
	if fi.IsDir() {
		if g.o.recursive {
			return g.directory(ctx, name)
		}
		g.warnf("%s is a directory -- ignored", g.inv.QuoteFile(name))
		return nil
	}
	if !fi.Mode().IsRegular() {
		g.warnf("%s is not a directory or a regular file - ignored", g.inv.QuoteFile(name))
		return nil
	}
	if g.o.decompress {
		return g.decompressFile(ctx, name, fi)
	}
	return g.compressFile(ctx, name, fi)
}

// directory runs gzip on each entry of the directory name, for -r.
func (g *gz) directory(ctx context.Context, name string) error {
	fsys, rel, err := g.inv.Resolve(name)
	if err == nil {
		var entries []fs.DirEntry
		entries, err = fs.ReadDir(fsys, rel)
		for _, e := range entries {
			if err := g.operand(ctx, path.Join(name, e.Name())); err != nil || g.ended {
				return err
			}
		}
	}
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
	}
	return nil
}

// stream compresses or decompresses the standard input to the standard
// output.
func (g *gz) stream(ctx context.Context) error {
	switch {
	case g.o.decompress && !g.o.force && g.inv.IsTerminal(0):
		g.errorf("compressed data not read from a terminal. Use -f to force decompression.\nFor help, type: %s -h", g.name)
		return nil
	case !g.o.decompress && !g.o.force && !g.o.test && g.inv.IsTerminal(1):
		g.errorf("compressed data not written to a terminal. Use -f to force compression.\nFor help, type: %s -h", g.name)
		return nil
	}
	in := bufio.NewReader(g.inv.Stdin)
	if !g.o.decompress {
		if _, err := compress(ctx, g.out, in, gzip.Header{OS: 3}, g.o.level); err != nil {
			return outError(err)
		}
		return nil
	}
	var w io.Writer = g.out
	if g.o.test || g.o.list {
		w = io.Discard
	}
	r, err := g.decompress(ctx, w, in, true, nil)
	if r.members == 0 && isHeaderError(err) {
		// GNU gzip goes on after such a file, but not after such a
		// standard input.
		g.ended = true
	}
	switch {
	case err != nil:
		return g.decompressed("stdin", err)
	case g.o.list:
		var mtime time.Time
		if st, ok := g.inv.Stdin.(interface{ Stat() (fs.FileInfo, error) }); ok {
			if fi, err := st.Stat(); err == nil {
				mtime = fi.ModTime()
			}
		}
		g.listOne(r, "stdout", mtime)
	case g.o.test && g.o.verbose:
		fmt.Fprintf(g.inv.Stderr, " OK\n")
	}
	return nil
}

// decompressed reports the error err of the decompression of name. It
// returns an error of the output.
func (g *gz) decompressed(name string, err error) error {
	var oe *outputError
	switch {
	case err == nil:
	case errors.As(err, &oe):
		return oe.err
	case errors.Is(err, errZeros) && !g.o.verbose:
		// Zero bytes fill the last block of a tape.
	case isTrailing(err):
		_ = g.out.Flush()
		if !g.o.quiet {
			fmt.Fprintf(g.inv.Stderr, "\n%s: %s: decompression OK, %s ignored\n", g.name, g.inv.QuoteFile(name), err)
		}
		if g.status == 0 {
			g.status = 2
		}
	default:
		g.dataError(name, err)
	}
	return nil
}

// ratio returns the part of out that compression saved, in percent, as
// GNU gzip writes it in "%5.1f%%".
func (g *gz) ratio(in, out int64) string {
	r := float64(out-in) / float64(out) * 100
	if out == 0 {
		r = float64(-in) / 0
		if in == 0 {
			r = 0
		}
	}
	return g.inv.Numbers().Swap(fmt.Sprintf("%5.1f%%", r))
}

// listOne writes the line of -l for the result r of the file name, whose
// time is mtime. With -v, the line starts with the method, the check and
// the time, which GNU gzip takes from the header only with -N.
func (g *gz) listOne(r result, name string, mtime time.Time) {
	if g.listed == 0 && !g.o.quiet {
		if g.o.verbose {
			fmt.Fprint(g.out, "method  crc     date  time  ")
		}
		fmt.Fprintf(g.out, "         compressed        uncompressed  ratio uncompressed_name\n")
	}
	if g.o.verbose {
		if g.o.name && !r.mtime.IsZero() && r.mtime.Unix() != 0 {
			mtime = r.mtime
		}
		t := mtime.In(g.inv.Zone())
		method, crc := "defla", uint64(r.crc)
		if r.lzw {
			// The format of compress has no CRC, and gzip writes -1.
			method, crc = "compr", math.MaxUint64
		}
		fmt.Fprintf(g.out, "%s %08x %s%3d %02d:%02d ", method, crc, t.Format("Jan"), t.Day(), t.Hour(), t.Minute())
	}
	data := r.data()
	g.listLine(r.in, r.out, data, name)
	g.listed++
	g.sumIn += r.in
	g.sumOut += r.out
	// The ratio of the totals of GNU gzip leaves out the header and the
	// trailer of the last file only.
	g.lastOverhead = r.in - data
}

// listLine writes a line of -l.
func (g *gz) listLine(in, out, data int64, name string) {
	fmt.Fprintf(g.out, "%19d %19d %s %s\n", in, out, g.ratio(data, out), name)
}

// decompressFile decompresses the file name.
func (g *gz) decompressFile(ctx context.Context, name string, fi fs.FileInfo) error {
	base, ok := g.strip(name)
	if !ok && !g.o.stdout && !g.o.test && !g.o.list {
		g.warnf("%s: unknown suffix -- ignored", g.inv.QuoteFile(name))
		return nil
	}
	f, err := g.inv.Open(name)
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		return nil
	}
	defer f.Close()
	in := bufio.NewReader(f)
	// begin starts the line of -v.
	begin := func(result) error {
		if g.o.verbose {
			fmt.Fprintf(g.inv.Stderr, "%s:\t", g.inv.QuoteFile(name))
		}
		return nil
	}
	switch {
	case g.o.list:
		r, err := g.decompress(ctx, io.Discard, in, false, nil)
		if err != nil {
			return g.decompressed(name, err)
		}
		if g.o.name && r.name != "" {
			// The name comes from the file, so it can hold a path or a
			// sequence for the terminal.
			base = storedName(r.name)
		}
		g.listOne(r, g.inv.QuoteFile(base), fi.ModTime())
		return nil
	case g.o.test:
		_, err := g.decompress(ctx, io.Discard, in, false, begin)
		if err := g.decompressed(name, err); err != nil {
			return err
		}
		if g.o.verbose && (err == nil || isTrailing(err)) {
			fmt.Fprintf(g.inv.Stderr, " OK\n")
		}
		return nil
	case g.o.stdout:
		r, err := g.decompress(ctx, g.out, in, false, begin)
		if err := g.decompressed(name, err); err != nil {
			return err
		}
		if g.o.verbose && (err == nil || isTrailing(err)) {
			_ = g.out.Flush()
			fmt.Fprintf(g.inv.Stderr, "%s -- replaced with stdout\n", g.ratio(r.data(), r.out))
		}
		return nil
	}
	outName := base
	var buf bytes.Buffer
	r, err := g.decompress(ctx, &buf, in, false, func(r result) error {
		// GNU gzip makes the file before it reads the data, so that a file
		// that is there hides damaged data.
		if g.o.name && r.name != "" {
			stored := storedName(r.name)
			var err error
			switch {
			case stored == "":
				err = syscall.ENOENT
			case strings.HasSuffix(stored, "/"):
				err = syscall.EISDIR
			}
			if err != nil {
				fmt.Fprintf(g.inv.Stderr, "\n%s: %s: %s\n", g.name, g.inv.QuoteFile(stored), applet.ErrorText(err))
				g.status = 1
				return errSkip
			}
			outName = path.Join(path.Dir(name), stored)
		}
		if _, ok := g.free(outName); !ok {
			return errSkip
		}
		return begin(r)
	})
	switch {
	case errors.Is(err, errSkip):
		return nil
	case err != nil && !isTrailing(err):
		return g.decompressed(name, err)
	}
	if err := g.decompressed(name, err); err != nil {
		return err
	}
	if !g.write(outName, buf.Bytes(), fi, g.o.name && !r.mtime.IsZero(), r.mtime) {
		return nil
	}
	// Windows refuses to remove a file that is open.
	_ = f.Close()
	g.done(name, outName, g.ratio(r.data(), r.out))
	return nil
}

// compressFile compresses the file name.
func (g *gz) compressFile(ctx context.Context, name string, fi fs.FileInfo) error {
	if strings.HasSuffix(name, g.o.suffix) && !g.o.stdout && !g.o.force {
		if !g.o.quiet {
			fmt.Fprintf(g.inv.Stderr, "%s: %s already has %s suffix -- unchanged\n", g.name, g.inv.QuoteFile(name), g.o.suffix)
		}
		return nil
	}
	f, err := g.inv.Open(name)
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		return nil
	}
	defer f.Close()
	h := gzip.Header{OS: 3}
	if !g.o.noName {
		h.Name = fromLatin1(path.Base(name))
		h.ModTime = fi.ModTime()
	}
	if g.o.stdout {
		if _, err := compress(ctx, g.out, f, h, g.o.level); err != nil {
			var oe *outputError
			if errors.As(err, &oe) {
				return oe.err
			}
			g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		}
		return nil
	}
	var buf bytes.Buffer
	n, err := compress(ctx, &buf, f, h, g.o.level)
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		return nil
	}
	outName := name + g.o.suffix
	if !g.write(outName, buf.Bytes(), fi, true, fi.ModTime()) {
		return nil
	}
	// Windows refuses to remove a file that is open.
	_ = f.Close()
	if g.o.verbose {
		fmt.Fprintf(g.inv.Stderr, "%s:\t", g.inv.QuoteFile(name))
	}
	g.done(name, outName, g.ratio(int64(buf.Len())-headerLen(h)-8, n))
	return nil
}

// free reports whether gzip can write the file name: no file has the name,
// or -f lets gzip remove it. exists is true in the second case. It reports
// why gzip cannot write it.
func (g *gz) free(name string) (exists, ok bool) {
	old, err := g.inv.Lstat(name)
	if err != nil {
		return false, true
	}
	if !g.o.force {
		fmt.Fprintf(g.inv.Stderr, "%s: %s already exists;\tnot overwritten\n", g.name, g.inv.QuoteFile(name))
		if g.status == 0 {
			g.status = 2
		}
		return true, false
	}
	if old.IsDir() {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(syscall.EISDIR))
		return true, false
	}
	return true, true
}

// write writes data to the new file name, with the mode of fi, and the
// time mtime when setTime is true. It reports an error and returns false
// when it cannot.
func (g *gz) write(name string, data []byte, fi fs.FileInfo, setTime bool, mtime time.Time) bool {
	exists, ok := g.free(name)
	if !ok {
		return false
	}
	if exists {
		if fsys, rel, err := g.inv.Resolve(name); err == nil {
			_ = vfs.Remove(fsys, rel)
		}
	}
	f, done, err := g.inv.OpenUnfinished(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		return false
	}
	defer done()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	fsys, rel, rerr := g.inv.Resolve(name)
	if err == nil && rerr == nil {
		err = vfs.Chmod(fsys, rel, fi.Mode().Perm())
		if setTime {
			_ = vfs.Chtimes(fsys, rel, mtime, mtime, true)
		}
	}
	if err != nil {
		g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
		if rerr == nil {
			_ = vfs.Remove(fsys, rel)
		}
		return false
	}
	return true
}

// storedName returns the last part of the name s in the header of a file,
// with the slashes after it. It is empty for a name of slashes only.
func storedName(s string) string {
	t := strings.TrimRight(s, "/")
	if t == "" {
		return ""
	}
	return s[strings.LastIndexByte(t, '/')+1:]
}

// done removes the input name unless -k, and writes the end of the line of
// -v.
func (g *gz) done(name, outName, ratio string) {
	verb := "created"
	if !g.o.keep {
		verb = "replaced with"
		if fsys, rel, err := g.inv.Resolve(name); err == nil {
			if err := vfs.Remove(fsys, rel); err != nil {
				g.errorf("%s: %s", g.inv.QuoteFile(name), applet.ErrorText(err))
			}
		}
	}
	if g.o.verbose {
		fmt.Fprintf(g.inv.Stderr, "%s -- %s %s\n", ratio, verb, g.inv.QuoteFile(outName))
	}
}

// headerLen returns the length of the header that gzip writes for h.
func headerLen(h gzip.Header) int64 {
	n := int64(10)
	if h.Name != "" {
		n += int64(len(latin1(h.Name))) + 1
	}
	return n
}

// outputError is an error of a write of the output.
type outputError struct {
	err error
}

func (e *outputError) Error() string {
	return e.err.Error()
}

// outError returns the error of the output in err.
func outError(err error) error {
	var oe *outputError
	if errors.As(err, &oe) {
		return oe.err
	}
	return err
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

// outWriter marks the errors of w as errors of the output.
type outWriter struct {
	w io.Writer
}

func (o *outWriter) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	if err != nil {
		return n, &outputError{err}
	}
	return n, nil
}

// compress writes the gzip file of in to w, at the level. It returns the
// number of bytes of in.
func compress(ctx context.Context, w io.Writer, in io.Reader, h gzip.Header, level int) (int64, error) {
	zw, err := gzip.NewWriterLevel(&outWriter{w}, level)
	if err != nil {
		return 0, err
	}
	zw.Header = h
	n, err := io.Copy(zw, &ctxReader{ctx, in})
	if err != nil {
		return n, err
	}
	return n, zw.Close()
}

// The errors of decompress.
var (
	errNotGzip = errors.New("not in gzip format")
	errGarbage = errors.New("trailing garbage")
	errZeros   = errors.New("trailing zero bytes")
	errLength  = errors.New("length error")
	// errSkip is the error of a file that gzip leaves as it is, after a
	// message about it.
	errSkip = errors.New("file skipped")
)

// headerError is the error of a header that gzip does not take. Its text
// comes after the name of the file.
type headerError string

// Error satisfies the error interface.
func (e headerError) Error() string {
	return string(e)
}

// isHeaderError reports whether err is about the header of a member, and not
// about its data.
func isHeaderError(err error) bool {
	var head headerError
	return errors.Is(err, errNotGzip) || errors.As(err, &head)
}

// isTrailing reports whether err is about the bytes after the last member,
// which gzip ignores.
func isTrailing(err error) bool {
	return errors.Is(err, errGarbage) || errors.Is(err, errZeros)
}

// result is what decompress found.
type result struct {
	// in and out count the bytes read and written.
	in, out int64
	// members counts the members, and overhead holds the bytes of the
	// header and the trailer of the first.
	members  int
	overhead int64
	name     string
	mtime    time.Time
	// crc holds the check in the last trailer, which -lv shows.
	crc uint32
	// lzw is true for a file of compress, which has no crc.
	lzw bool
	// trailing is true when bytes that are no member come after the last.
	trailing bool
}

// data returns the bytes that the ratio of GNU gzip counts: it leaves out the
// header and the trailer only for a file of one member and nothing after it.
func (r *result) data() int64 {
	if r.members == 1 && !r.trailing {
		return r.in - r.overhead
	}
	return r.in
}

// countReader counts the bytes that a reader gives, and keeps the last 8
// of them, which are the trailer of a member at its end.
type countReader struct {
	r    *bufio.Reader
	n    int64
	tail [8]byte
	// head holds the bytes of a header while record is true.
	head   []byte
	record bool
}

func (c *countReader) keep(p []byte) {
	if c.record {
		c.head = append(c.head, p...)
	}
	if len(p) >= 8 {
		copy(c.tail[:], p[len(p)-8:])
		return
	}
	copy(c.tail[:], c.tail[len(p):])
	copy(c.tail[8-len(p):], p)
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	c.keep(p[:n])
	return n, err
}

func (c *countReader) ReadByte() (byte, error) {
	b, err := c.r.ReadByte()
	if err == nil {
		c.n++
		c.keep([]byte{b})
	}
	return b, err
}

// readHeader reads the header of the member that starts at c, into zr.
func readHeader(zr *gzip.Reader, c *countReader) error {
	// The bytes are the magic number, the method and the flags.
	const crcFlag, encrypted, reserved = 0x02, 0x20, 0xc0
	b, _ := c.r.Peek(4)
	if len(b) > 2 && b[2] != 8 {
		return headerError(fmt.Sprintf(": unknown method %d -- not supported", b[2]))
	}
	var flags byte
	if len(b) > 3 {
		flags = b[3]
	}
	switch {
	case flags&encrypted != 0:
		return headerError(" is encrypted -- not supported")
	case flags&reserved != 0:
		return headerError(fmt.Sprintf(" has flags 0x%x -- not supported", flags))
	}
	// compress/gzip limits each part of a header, so head stays small.
	c.head, c.record = c.head[:0], flags&crcFlag != 0
	err := zr.Reset(c)
	c.record = false
	if n := len(c.head) - 2; n > 0 && errors.Is(err, gzip.ErrHeader) {
		want, sum := binary.LittleEndian.Uint16(c.head[n:]), uint16(crc32.ChecksumIEEE(c.head[:n]))
		if want != sum {
			return headerError(fmt.Sprintf(": header checksum 0x%04x != computed checksum 0x%04x", want, sum))
		}
	}
	return err
}

// decompress writes the data of each member of the gzip file in to w. stdin
// says that in is the standard input. begin runs after the first header,
// unless it is nil, and its error ends the file.
//
// With -f, and an output that is not a file, data that is not in the format
// of gzip passes through as it is, also after a member. With -l, there is no
// data to pass, and gzip reports it.
func (g *gz) decompress(ctx context.Context, w io.Writer, in *bufio.Reader, stdin bool, begin func(result) error) (result, error) {
	var r result
	c := &countReader{r: in}
	cr := &ctxReader{ctx, c}
	lax := g.o.force && (stdin || g.o.stdout || g.o.test || g.o.list)
	pass := lax && !g.o.list
	start := func() error {
		if begin == nil || r.members > 0 {
			return nil
		}
		return begin(r)
	}
	zr := new(gzip.Reader)
	for {
		magic, _ := in.Peek(2)
		if r.members > 0 && len(magic) == 0 {
			break
		}
		if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x9d {
			if err := start(); err != nil {
				return r, err
			}
			n, err := unlzw(&outWriter{w}, cr)
			r.in, r.out, r.lzw = c.n, r.out+n, true
			r.members++
			return r, err
		}
		if len(magic) < 2 || magic[0] != 0x1f || magic[1] != 0x8b {
			switch {
			case pass:
				if err := start(); err != nil {
					return r, err
				}
				n, err := io.Copy(&outWriter{w}, cr)
				r.in, r.out, r.trailing = c.n, r.out+n, r.members > 0
				return r, err
			case r.members > 0:
				err := trailing(cr, lax)
				r.in, r.trailing = c.n, true
				return r, err
			case len(magic) < 2 && !lax:
				return r, io.ErrUnexpectedEOF
			}
			return r, errNotGzip
		}
		if err := readHeader(zr, c); err != nil {
			return r, err
		}
		zr.Multistream(false)
		if r.members == 0 {
			r.name, r.mtime = string(latin1(zr.Name)), zr.ModTime
		}
		if err := start(); err != nil {
			return r, err
		}
		sum := crc32.NewIEEE()
		n, err := io.Copy(io.MultiWriter(&outWriter{w}, sum), zr)
		r.out += n
		if errors.Is(err, gzip.ErrChecksum) && binary.LittleEndian.Uint32(c.tail[:4]) == sum.Sum32() {
			return r, errLength
		}
		if err != nil {
			return r, err
		}
		if r.members == 0 {
			r.overhead = memberOverhead(zr.Header)
		}
		r.members++
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
	}
	r.in, r.crc = c.n, binary.LittleEndian.Uint32(c.tail[:4])
	return r, nil
}

// trailing reads the bytes of r after the last member, which start no other
// one, and returns the error for them. One byte alone is a cut member, unless
// lax is true.
func trailing(r io.Reader, lax bool) error {
	size, zeros := 0, true
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		size += n
		zeros = zeros && len(bytes.TrimLeft(buf[:n], "\x00")) == 0
		switch {
		case err == nil:
			continue
		case !errors.Is(err, io.EOF):
			return err
		case zeros:
			return errZeros
		case size == 1 && !lax:
			return io.ErrUnexpectedEOF
		}
		return errGarbage
	}
}

// memberOverhead returns the bytes of the header and the trailer of a
// member with the header h.
func memberOverhead(h gzip.Header) int64 {
	n := int64(10 + 8)
	if h.Extra != nil {
		n += 2 + int64(len(h.Extra))
	}
	if h.Name != "" {
		n += int64(len(latin1(h.Name))) + 1
	}
	if h.Comment != "" {
		n += int64(len(latin1(h.Comment))) + 1
	}
	return n
}

// latin1 turns s, which compress/gzip read as Latin-1, back into its
// bytes.
func latin1(s string) []byte {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		b = append(b, byte(r))
	}
	return b
}

// fromLatin1 turns the bytes of s into characters of Latin-1, which
// compress/gzip writes as the same bytes. The name of a file is in UTF-8 or
// holds any other bytes, and gzip stores them as they are.
func fromLatin1(s string) string {
	r := make([]rune, len(s))
	for i := range len(s) {
		r[i] = rune(s[i])
	}
	return string(r)
}

// envLevel returns the level of compression of the variable GZIP, or def.
// gzip takes only the levels from GZIP: a word that starts with - sets the
// level of each digit in it, --fast sets 1 and --best sets 9. It ignores
// every other word without a message, and the command line comes after.
func envLevel(inv *applet.Invocation, def int) int {
	level := def
	for _, w := range applet.Fields(inv.Env.Get("GZIP")) {
		switch {
		case w == "--fast":
			level = 1
		case w == "--best":
			level = 9
		case strings.HasPrefix(w, "--"):
		case strings.HasPrefix(w, "-"):
			for _, c := range w[1:] {
				if c >= '1' && c <= '9' {
					level = int(c - '0')
				}
			}
		}
	}
	return level
}
