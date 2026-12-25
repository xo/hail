// Package lz4 holds the applets lz4, unlz4 and lz4cat, which follow the
// program lz4 of LZ4 1.12.0 (D47, D51). The package
// applets/internal/lz4 reads and writes the formats. The compressed bytes
// differ from those of lz4, which D63 allows: lz4 reads them, and the
// applets read what lz4 writes. The applets work in one thread. They leave
// out the benchmark (-b), which has a message of its own.
package lz4

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/lz4"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// The applets.
var (
	// Lz4 is the applet lz4, which compresses, or decompresses a file with
	// the suffix .lz4.
	Lz4 = &applet.Command{Name: "lz4", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{})
	}}
	// Unlz4 is the applet unlz4, which is lz4 -d.
	Unlz4 = &applet.Command{Name: "unlz4", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{mode: modeDecompress})
	}}
	// Lz4cat is the applet lz4cat, which is lz4 -dcfm.
	Lz4cat = &applet.Command{Name: "lz4cat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{mode: modeDecompress, stdout: true, force: true, multiple: true})
	}}
)

// mode is what lz4 does.
type mode int

// The modes. With modeAuto, the suffix of the first file decides.
const (
	modeAuto mode = iota
	modeCompress
	modeDecompress
	modeTest
	modeList
)

// suffix is the suffix of a compressed file.
const suffix = ".lz4"

// The names of the standard files, as the messages show them.
const (
	stdinName  = "stdin"
	stdoutName = "stdout"
	nullName   = "/dev/null"
)

// The levels of the messages. The flag -v raises the level and -q lowers
// it.
const (
	showErrors  = 1
	showNormal  = 2
	showVerbose = 3
)

// options holds the flags.
type options struct {
	mode     mode
	stdout   bool
	force    bool
	remove   bool
	multiple bool
	// many says that -t was given, which takes every operand as an input,
	// as -m does, also when -z or -d comes after it.
	many      bool
	recursive bool
	legacy    bool
	pause     bool
	dict      string
	hasDict   bool
	level     int
	threads   int
	// blockID is the ID of the largest block, and blockBytes a size that
	// has no ID, or 0.
	blockID     int
	blockBytes  int
	linked      bool
	blockSum    bool
	noFrameSum  bool
	noBlockSum  bool
	contentSize bool
}

// stop ends lz4 at once, with a status.
type stop struct {
	status int
}

func (s *stop) Error() string {
	return fmt.Sprintf("lz4 ends with the status %d", s.status)
}

// prog runs one command line.
type prog struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    options
	show int
	// input and output are the first two operands, before -m. names holds
	// each operand as the name of an input, for -m and -t.
	input, output       string
	hasInput, hasOutput bool
	names               []string
	// blockSet is true after a size in -B.
	blockSet bool
	// dict holds the dictionary.
	dict []byte
	// shown is true after the first line of progress. lz4 shows the
	// progress again only after some time.
	shown bool
	// done counts the bytes that -v reports at the end.
	done int64
	dec  lz4.Decoder
}

// spec returns the flags, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "compress or decompress INPUT into OUTPUT, or the standard input into the standard output, in the format of lz4",
		Operands: "[INPUT [OUTPUT]]",
		Flags: ox.Flags().
			Bool("compress", "compress, which is the default", ox.Short("z")).
			Bool("decompress", "decompress, which is the default for the suffix .lz4", ox.Short("d")).
			Bool("test", "test the compressed file", ox.Short("t")).
			Bool("list", "list what is in the .lz4 files").
			Bool("stdout", "write to the standard output", ox.Short("c")).
			Bool("force", "overwrite the output; with -dc, copy data of another format as it is", ox.Short("f")).
			Bool("multiple", "read each operand as an input file", ox.Short("m")).
			Bool("recursive", "work on each file in the directories; includes -m", ox.Short("r")).
			Bool("rm", "remove the input files that succeed").
			Bool("keep", "keep the input files, which is the default", ox.Short("k")).
			Bool("quiet", "write fewer messages", ox.Short("q")).
			Bool("verbose", "write more messages", ox.Short("v")).
			Bool("legacy", "compress in the legacy format", ox.Short("l")).
			String("dictionary", "use the FILE as the dictionary", ox.Short("D"), ox.Spec("FILE")).
			String("block", "use blocks of the size N: 4 to 7 for 64 KB to 4 MB, or a number of bytes; I and D make the blocks independent or linked, and X adds a checksum to each", ox.Short("B"), ox.Spec("N")).
			Bool("no-frame-crc", "leave out the checksum of the data, or do not check it").
			Bool("no-crc", "leave out every checksum, or check none").
			Bool("content-size", "write the size of the data in the header").
			Bool("best", "compress as much as possible, as -12 does; -1 to -12 give the level").
			String("fast", "compress faster by the factor N", ox.Spec("N")).
			String("threads", "take a number of threads, and use one", ox.Short("T"), ox.Spec("N")),
	}
}

// help writes the help to w.
func (p *prog) help(w io.Writer) {
	c := *p.inv
	c.Args = []string{p.inv.Args[0], "--help"}
	c.Stdout = w
	c.Parse(spec())
}

// log writes a message to the standard error, when the level of the
// messages is at least level.
func (p *prog) log(level int, format string, args ...any) {
	if p.show >= level {
		fmt.Fprintf(p.inv.Stderr, format, args...)
	}
}

// fail reports the error of lz4 with the number n, which is also the
// status, and ends the run.
func (p *prog) fail(n int, format string, args ...any) error {
	p.log(showErrors, "Error %d : %s \n", n, fmt.Sprintf(format, args...))
	return &stop{n}
}

// badUsage reports a bad command line.
func (p *prog) badUsage() error {
	fmt.Fprintln(p.inv.Stderr, "Incorrect parameters")
	p.help(p.inv.Stderr)
	return &stop{1}
}

// banner is the line that names lz4 and its version.
func banner() string {
	return applet.Known("lz4").Line
}

// run runs the applets, with the flags o that the name gives.
func run(ctx context.Context, inv *applet.Invocation, o options) applet.Result {
	o.blockID, o.linked = 5, true
	o.level = 1
	p := &prog{ctx: ctx, inv: inv, o: o, show: showNormal}
	err := p.main()
	var s *stop
	switch {
	case err == nil:
		return applet.Exit(0)
	case errors.As(err, &s):
		return applet.Exit(s.status)
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	}
	return inv.WriteError(err)
}

// main reads the command line and does what it asks. An error that is not
// a *stop is an error of the standard output, or the end of the context.
func (p *prog) main() error {
	p.environment()
	if err := p.parse(p.inv.Args[1:]); err != nil {
		return err
	}
	start := p.inv.Now()
	p.log(showVerbose, "%s\n", banner())
	if p.blockSet {
		p.showBlockSize()
	}
	var files []string
	if p.o.multiple || p.o.many {
		files = p.names
	}
	if p.o.recursive && len(files) > 0 {
		if files = p.expand(files); len(files) == 0 {
			return nil
		}
	}
	switch {
	case len(files) > 0:
		p.input = files[0]
	case !p.hasInput:
		p.input = stdinName
	}
	if p.o.mode == modeList {
		if len(files) == 0 {
			files = []string{p.input}
		}
		return p.list(files)
	}
	if p.input == stdinName && p.inv.IsTerminal(0) {
		p.log(showErrors, "refusing to read from a console\n")
		p.log(showErrors, "For help, type: lz4 -h\n")
		return &stop{1}
	}
	if p.o.mode == modeAuto {
		p.o.mode = modeCompress
		if strings.HasSuffix(p.input, suffix) {
			p.o.mode = modeDecompress
		}
	}
	many := len(files) > 0
	switch {
	case p.o.mode == modeTest:
		p.output, p.hasOutput, p.o.remove = nullName, true, false
	case p.o.stdout:
		p.output, p.hasOutput = stdoutName, true
	case p.hasOutput && p.output == stdoutName:
	case many && !p.hasOutput && p.input == stdinName:
		p.output, p.hasOutput = stdoutName, true
	case many:
		p.hasOutput = false
	case p.hasOutput:
	case p.input == stdinName:
		p.output = stdoutName
	default:
		if err := p.deriveOutput(); err != nil {
			return err
		}
	}
	if p.output == stdoutName && (p.hasOutput || !many) {
		if p.inv.IsTerminal(1) && !p.o.stdout {
			p.log(showErrors, "refusing to write to console without -c \n")
			return &stop{1}
		}
		if p.show == showNormal {
			p.show = showErrors
		}
	}
	if len(files) > 0 && p.o.mode != modeTest && p.show == showNormal {
		p.show = showErrors
	}
	failed, err := p.work(files)
	if err != nil {
		return err
	}
	if s := p.inv.Now().Sub(start).Seconds(); p.show >= showVerbose {
		p.log(showVerbose, "Done in %.2f s ==> %.2f MiB/s\n", s, float64(p.done)/math.Max(s, 1e-9)/(1<<20))
	}
	if p.o.pause {
		fmt.Fprintln(p.inv.Stderr, "Press enter to continue...")
		_, _ = p.inv.Stdin.Read(make([]byte, 1))
	}
	if failed > 0 {
		return &stop{1}
	}
	return nil
}

// work does the files, or the input alone, and returns how many failed.
func (p *prog) work(files []string) (int, error) {
	if p.o.mode == modeCompress {
		if p.o.legacy {
			p.log(showVerbose, "! Generating LZ4 Legacy format (deprecated) ! \n")
		} else {
			p.log(showVerbose, "Using up to 1 threads for compression \n")
			if p.o.contentSize && p.input == stdinName {
				p.log(showNormal-1, "warning : --content-size cannot determine size when used with stdin\n")
			}
		}
	}
	if p.o.hasDict && !(p.o.legacy && p.o.mode == modeCompress) {
		if err := p.loadDict(); err != nil {
			return 0, err
		}
	}
	p.dec.SkipContent, p.dec.SkipBlocks = p.o.noFrameSum, p.o.noBlockSum
	one := p.decompress
	if p.o.mode == modeCompress {
		one = p.compress
	}
	if len(files) == 0 {
		ok, err := one(p.input, p.output)
		if err != nil || ok {
			return 0, err
		}
		return 1, nil
	}
	failed := 0
	for _, name := range files {
		if err := p.ctx.Err(); err != nil {
			return failed, err
		}
		out := p.output
		switch {
		case p.hasOutput:
		case p.o.mode == modeCompress:
			out = name + suffix
		default:
			base, ok := strings.CutSuffix(name, suffix)
			if !ok || base == "" {
				p.log(showErrors, "File extension doesn't match expected LZ4_EXTENSION (%s); will not process file: %s\n", suffix, name)
				failed++
				continue
			}
			out = base
		}
		ok, err := one(name, out)
		if err != nil {
			return failed, err
		}
		if !ok {
			failed++
		}
	}
	return failed, nil
}

// deriveOutput sets the name of the output from the name of the input.
func (p *prog) deriveOutput() error {
	if p.o.mode == modeCompress {
		p.output = p.input + suffix
		p.log(showNormal, "Compressed filename will be : %s \n", p.output)
		return nil
	}
	name, ok := strings.CutSuffix(p.input, suffix)
	if !ok || name == "" {
		p.log(showErrors, "Cannot determine an output filename \n")
		return p.badUsage()
	}
	p.output = name
	p.log(showNormal, "Decoding file %s \n", name)
	return nil
}

// loadDict reads the last 64 KiB of the dictionary, which is all that a
// match can reach.
func (p *prog) loadDict() error {
	const keep = 64 << 10
	bad := func() error {
		return p.fail(27, "Dictionary error : could not open dictionary file")
	}
	if p.o.dict == "" {
		return p.fail(25, "Dictionary error : no filename provided")
	}
	src, _, ok := p.openInput(p.o.dict)
	if !ok {
		return bad()
	}
	defer src.Close()
	buf := make([]byte, 0, 2*keep)
	for {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if len(buf) == cap(buf) {
			buf = buf[:copy(buf, buf[keep:])]
		}
		n, err := src.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return bad()
		}
	}
	p.dict = buf[max(len(buf)-keep, 0):]
	p.dec.Dict = p.dict
	return nil
}

// openSource opens the file in, whose data goes to the file out. It refuses
// a symbolic link without -f, unless out is not a file of its own: the
// standard output or /dev/null.
func (p *prog) openSource(in, out string) (f io.ReadCloser, info fs.FileInfo, ok bool) {
	if !p.o.force && in != stdinName && out != stdoutName && out != nullName {
		if info, err := p.inv.Lstat(in); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			p.log(showErrors, "lz4: %s is a symbolic link -- ignored (-f to follow it) \n", in)
			return nil, nil, false
		}
	}
	return p.openInput(in)
}

// openInput opens the file name to read. The information is nil for the
// standard input. ok is false after a message.
func (p *prog) openInput(name string) (f io.ReadCloser, info fs.FileInfo, ok bool) {
	if name == stdinName {
		return io.NopCloser(p.inv.Stdin), nil, true
	}
	info, err := p.inv.Stat(name)
	if err == nil && info.IsDir() {
		p.log(showErrors, "lz4: %s is a directory -- ignored \n", name)
		return nil, nil, false
	}
	if err == nil {
		f, err = p.inv.Open(name)
	}
	if err != nil {
		p.log(showErrors, "%s: %s \n", name, applet.ErrorText(err))
		return nil, nil, false
	}
	return f, info, true
}

// nopCloser gives a writer a Close that does nothing.
type nopCloser struct {
	io.Writer
}

func (nopCloser) Close() error { return nil }

// openOutput opens the file name to write, for the data of the file in. It
// asks before it overwrites a file, unless the flags say what to do. It
// makes a new file in the place of a regular file or a symbolic link, so
// that the target of a link and the other names of the file keep their
// data. ok is false after a message.
func (p *prog) openOutput(in, name string, info fs.FileInfo) (f io.WriteCloser, ok bool) {
	switch name {
	case stdoutName:
		return nopCloser{p.inv.Stdout}, true
	case nullName:
		return nopCloser{io.Discard}, true
	}
	if !p.o.force {
		if _, err := p.inv.Stat(name); err == nil && !p.overwrite(in, name) {
			return nil, false
		}
	}
	replace, err := p.unlink(name)
	if err != nil {
		p.log(showErrors, "%s: %s\n", name, applet.ErrorText(err))
		return nil, false
	}
	flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
	if replace {
		// A file that comes between the check and the open stays.
		flag |= vfs.O_EXCL
	}
	// Nobody else reads the output before it has the mode of the input.
	perm := fs.FileMode(0o600)
	if info == nil || !info.Mode().IsRegular() {
		perm = 0o666
	}
	out, err := p.inv.OpenFile(name, flag, perm)
	if err != nil {
		p.log(showErrors, "%s: %s\n", name, applet.ErrorText(err))
		return nil, false
	}
	return out, true
}

// unlink removes the regular file or the symbolic link name. A dangling
// link stays without -f. replace is false when name is another file, such as
// a device or a directory, which lz4 opens as it is.
func (p *prog) unlink(name string) (replace bool, err error) {
	info, err := p.inv.Lstat(name)
	if err != nil {
		return true, nil
	}
	if !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0 {
		return false, nil
	}
	if !p.o.force {
		if _, err := p.inv.Stat(name); err != nil {
			return true, nil
		}
	}
	fsys, rel, err := p.inv.Resolve(name)
	if err != nil {
		return false, err
	}
	return true, vfs.Remove(fsys, rel)
}

// overwrite asks whether to overwrite the file name with the data of the
// file in. With fewer messages, or when in is the standard input, which
// holds no answer, it answers no.
func (p *prog) overwrite(in, name string) bool {
	if p.show <= showErrors || in == stdinName {
		p.log(showErrors, "%s already exists; not overwritten  \n", name)
		return false
	}
	p.log(showNormal, "%s already exists; do you want to overwrite (y/N) ? ", name)
	var c [1]byte
	if n, _ := io.ReadFull(p.inv.Stdin, c[:]); n == 1 && (c[0] == 'y' || c[0] == 'Y') {
		// Leave out the rest of the line.
		for {
			n, err := p.inv.Stdin.Read(c[:])
			if n == 1 && c[0] == '\n' || err != nil {
				return true
			}
		}
	}
	p.log(showNormal, "    not overwritten  \n")
	return false
}

// same reports, with a message, that the input and the output are one
// file.
func (p *prog) same(in, out string) bool {
	if in == stdinName || out == stdoutName || out == nullName {
		return false
	}
	a, err := p.inv.Stat(in)
	if err != nil {
		return false
	}
	b, err := p.inv.Stat(out)
	if err != nil || !vfs.SameFile(a, b) {
		return false
	}
	p.log(showErrors, "%s: input and output are the same file; not overwritten \n", out)
	return true
}

// finish gives the output the mode, the owner and the times of the input,
// and removes the input when the flags ask for it.
func (p *prog) finish(in, out string, info fs.FileInfo) error {
	if info != nil && info.Mode().IsRegular() && out != stdoutName && out != nullName {
		p.setMeta(out, info)
	}
	if !p.o.remove || in == stdinName {
		return nil
	}
	fsys, rel, err := p.inv.Resolve(in)
	if err == nil {
		err = vfs.Remove(fsys, rel)
	}
	if err != nil {
		return p.fail(45, "Remove error : %s: %s", in, applet.ErrorText(err))
	}
	return nil
}

// setMeta copies the owner, the mode and the times of info to the file
// name. lz4 does not report a failure.
func (p *prog) setMeta(name string, info fs.FileInfo) {
	if out, err := p.inv.Stat(name); err != nil || !out.Mode().IsRegular() {
		return
	}
	fsys, rel, err := p.inv.Resolve(name)
	if err != nil {
		return
	}
	atime := info.ModTime()
	if st, ok := vfs.StatOf(info); ok {
		if !st.Atime.IsZero() {
			atime = st.Atime
		}
		_ = vfs.Chown(fsys, rel, st.UID, st.GID)
	}
	_ = vfs.Chmod(fsys, rel, info.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky))
	_ = vfs.Chtimes(fsys, rel, atime, info.ModTime(), true)
}

// input is the input of one run. It stops when the context ends, and counts
// the bytes that it gives.
type input struct {
	ctx context.Context
	r   io.Reader
	n   int64
	// regular is true for a regular file.
	regular bool
}

func (r *input) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.r.Read(b)
	r.n += int64(n)
	return n, err
}
