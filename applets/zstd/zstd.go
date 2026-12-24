// Package zstd holds the applets zstd, unzstd and zstdcat, which follow the
// program zstd of Zstandard 1.6.0 (D47, D51). The module
// github.com/klauspost/compress codes the blocks of Zstandard. The applets
// read and write the formats of gzip, xz, lzma and lz4 too, as zstd does.
// The compressed bytes differ from those of zstd, which D63 allows: zstd
// reads them, and the applets read what zstd writes. The applets work in one
// thread. They leave out the benchmark (-b), the training of a dictionary
// (--train), --trace and --show-default-cparams, and each has a message of
// its own.
package zstd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// The applets.
var (
	// Zstd is the applet zstd, which compresses.
	Zstd = &applet.Command{Name: "zstd", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{}, showNormal)
	}}
	// Unzstd is the applet unzstd, which is zstd -d.
	Unzstd = &applet.Command{Name: "unzstd", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{op: opDecompress}, showNormal)
	}}
	// Zstdcat is the applet zstdcat, which is zstd -dcfq.
	Zstdcat = &applet.Command{Name: "zstdcat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{
			op: opDecompress, force: true, forceStdout: true, followLinks: true,
			pass: true, passSet: true, out: stdoutName, hasOut: true,
		}, showErrors)
	}}
)

// The names of the standard files, as the messages show them.
const (
	stdinName  = `/*stdin*\`
	stdoutName = `/*stdout*\`
	nullName   = "/dev/null"
)

// The levels of the messages. The flag -v raises the level and -q lowers
// it.
const (
	showErrors  = 1
	showNormal  = 2
	showVerbose = 3
	showMore    = 4
)

// stop ends zstd at once, with a status.
type stop struct {
	status int
}

func (s *stop) Error() string {
	return fmt.Sprintf("zstd ends with the status %d", s.status)
}

// prog runs one command line.
type prog struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    options
	show int
	// files holds the names of the inputs.
	files []string
	// both is true after -D and --patch-from.
	both bool
	// hasStdin is true when the standard input is an input.
	hasStdin bool
	// usedStdin is true after the first input that is the standard input.
	usedStdin bool
	// dict holds the dictionary, and dictInfo is its file.
	dict     dictionary
	dictInfo fs.FileInfo
	// shared is the output of all the inputs, or nil when each has its own.
	shared *output
	// processed counts the files that succeeded. read and written count
	// their bytes.
	processed     int
	read, written int64
	dec           decoder
}

// known returns what the project knows of zstd.
func known() applet.Info {
	return applet.Known("zstd")
}

// spec returns the flags, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "compress or decompress each INPUT into a file of its own, or the standard input into the standard output, in the format of zstd",
		Operands: "[INPUT]...",
		Flags: ox.Flags().
			Bool("compress", "compress, which is the default", ox.Short("z")).
			Bool("decompress", "decompress", ox.Short("d")).
			Bool("test", "test the compressed files", ox.Short("t")).
			Bool("list", "list what is in the .zst files", ox.Short("l")).
			String("output", "write to FILE (the flag is -o alone)", ox.Short("o"), ox.Spec("FILE")).
			Bool("stdout", "write to the standard output", ox.Short("c")).
			Bool("force", "overwrite the output, read links, and copy data of another format as it is with -dc", ox.Short("f")).
			Bool("rm", "remove the input files that succeed").
			Bool("keep", "keep the input files, which is the default", ox.Short("k")).
			Bool("quiet", "write fewer messages", ox.Short("q")).
			Bool("verbose", "write more messages", ox.Short("v")).
			Bool("recursive", "work on each file in the directories (the flag is -r alone)", ox.Short("r")).
			String("filelist", "read the names of the inputs from FILE, one on each line", ox.Spec("FILE")).
			String("output-dir-flat", "write all the outputs into DIR", ox.Spec("DIR")).
			String("output-dir-mirror", "write the outputs into DIR, with the directories of the inputs", ox.Spec("DIR")).
			Bool("exclude-compressed", "leave out files with the suffix of a compressed format").
			String("dictionary", "use FILE as the dictionary (the flag is -D alone)", ox.Short("D"), ox.Spec("FILE")).
			String("patch-from", "use FILE as the old version of the input, and write a patch", ox.Spec("FILE")).
			String("patch-apply", "apply a patch to the old version FILE", ox.Spec("FILE")).
			Bool("ultra", "allow the levels -20 to -22, above the levels -1 to -19 (the default is -3)").
			String("fast", "compress faster by the factor N", ox.Spec("N")).
			String("long", "use a window of 2^N bytes, 27 without N", ox.Spec("N")).
			String("zstd", "set parameters, such as wlog=23,strat=6", ox.Spec("LIST")).
			String("format", "write the format zstd, gzip, xz, lzma or lz4", ox.Spec("FORMAT")).
			Bool("no-check", "leave out the checksum, or do not compare it").
			Bool("no-content-size", "leave out the size of the data").
			Bool("no-dictID", "leave out the ID of the dictionary").
			String("stream-size", "the size of the standard input is N bytes", ox.Spec("N")).
			String("memory", "use at most N bytes for the window of a frame", ox.Short("M"), ox.Spec("N")).
			String("threads", "take a number of threads, and use one", ox.Short("T"), ox.Spec("N")).
			Bool("pass-through", "copy data of another format as it is"),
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

// fail reports the error of zstd with the number n, which is also the
// status, and ends the run.
func (p *prog) fail(n int, format string, args ...any) error {
	p.o.pause = false
	p.log(showErrors, "zstd: error %d : %s \n", n, fmt.Sprintf(format, args...))
	return &stop{n}
}

// badUsage reports the bad flag a.
func (p *prog) badUsage(a string) error {
	p.log(showErrors, "Incorrect parameter: %s \n", a)
	if p.show >= showNormal {
		p.help(p.inv.Stderr)
	}
	return &stop{1}
}

// run runs the applets, with the flags o and the level of the messages show
// that the name gives.
func run(ctx context.Context, inv *applet.Invocation, o options, show int) applet.Result {
	p := &prog{ctx: ctx, inv: inv, show: showNormal}
	o.suffix = ".zst"
	o.level = p.levelEnv()
	o.threads = p.threadsEnv(threadsUnset)
	o.adaptMin, o.adaptMax = levelMin, levelUltra
	p.o, p.show = o, show
	err := p.main()
	if p.o.pause {
		fmt.Fprint(inv.Stderr, "Press enter to continue... \n")
		_, _ = inv.Stdin.Read(make([]byte, 1))
	}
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
	if err := p.parse(p.inv.Args[1:]); err != nil {
		p.o.pause = false
		return err
	}
	o := &p.o
	p.log(showVerbose, "%s\n", known().Line)
	if o.op == opDecompress && o.warnThreads {
		p.log(showNormal, "Warning : decompression does not support multi-threading\n")
	}
	if err := p.gather(); err != nil {
		return err
	}
	switch o.op {
	case opList:
		return p.list()
	case opBench:
		return p.message(p.inv.ShortName() + ": the benchmark (-b) is not supported\n")
	case opTrain:
		return p.message(p.inv.ShortName() + ": the training of a dictionary (--train) is not supported\n")
	}
	if o.unsupported != "" {
		return p.message(p.inv.ShortName() + ": the flag " + o.unsupported + " is not supported\n")
	}
	if err := p.check(); err != nil {
		return err
	}
	if o.op == opCompress {
		return p.compress()
	}
	return p.decompress()
}

// gather completes the names of the inputs: it leaves out the links, and
// adds the names in the lists and the files in the directories.
func (p *prog) gather() error {
	if !p.o.followLinks {
		n := len(p.files)
		p.files = slices.DeleteFunc(p.files, func(name string) bool {
			if name == stdinName || !p.link(name) {
				return false
			}
			p.log(showNormal, "Warning : %s is a symbolic link, ignoring \n", name)
			return true
		})
		if n > 0 && len(p.files) == 0 {
			return &stop{1}
		}
	}
	for _, list := range p.o.lists {
		names, ok := p.readList(list)
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if !ok {
			return p.message("zstd: error reading " + list + " \n")
		}
		p.files = append(p.files, names...)
	}
	n := len(p.files)
	if p.o.recursive {
		p.files = p.expand(p.files)
	}
	if p.o.op != opCompress && p.o.op != opDecompress && p.o.op != opTest {
		return nil
	}
	if p.o.op == opTest {
		p.o.out, p.o.hasOut, p.o.remove = nullName, true, false
	}
	if len(p.files) == 0 {
		if n > 0 {
			p.log(showErrors, "please provide correct input file(s) or non-empty directories -- ignored \n")
			return &stop{0}
		}
		p.files = []string{stdinName}
	}
	if len(p.files) == 1 && p.files[0] == stdinName && !p.o.hasOut {
		p.o.out, p.o.hasOut = stdoutName, true
	}
	p.hasStdin = slices.Contains(p.files, stdinName)
	return p.ctx.Err()
}

// check compares the flags with each other.
func (p *prog) check() error {
	o := &p.o
	if p.hasStdin && !o.forceStdin && p.inv.IsTerminal(0) {
		return p.message("stdin is a console, aborting\n")
	}
	toStdout := o.hasOut && o.out == stdoutName
	if (toStdout || !o.hasOut) && p.hasStdin && !o.forceStdout && o.op != opDecompress && p.inv.IsTerminal(1) {
		return p.message("stdout is a console, aborting\n")
	}
	high := levelMax
	if o.ultra {
		high = levelUltra
	}
	if o.level > high {
		p.log(showNormal, "Warning : compression level higher than max, reduced to %d. "+
			"Specify --ultra to raise the limit to 22 and use --long=31 for maximum compression. "+
			"Note that this requires high amounts of memory, and the resulting data might be rejected "+
			"by third-party decoders and is therefore only recommended for archival purposes. \n", high)
		o.level = high
	}
	if p.both {
		return p.message("error : can't use -D and --patch-from=# at the same time \n")
	}
	if o.patch && len(p.files) > 1 {
		return p.message("error : can't use --patch-from=# on multiple files \n")
	}
	if toStdout && p.show == showNormal {
		p.show = showErrors
	}
	if toStdout && o.remove {
		p.log(showVerbose, "Note: src files are not removed when output is stdout \n")
		o.remove = false
	}
	if o.memory == 0 {
		log := uint32(27)
		if o.window != 0 {
			log = o.window & 31
		}
		o.memory = 1 << log
	}
	return nil
}

// single reports whether zstd reads one input into the output that -o or -c
// names.
func (p *prog) single() bool {
	return len(p.files) == 1 && p.o.hasOut
}

// each runs one for each input with the name of its output. name gives the
// name of an output in the directory dir, or beside the input without dir.
func (p *prog) each(one func(in, out string) (bool, error), name func(in, dir string) (string, bool), verb, end string) (failed bool, err error) {
	o := &p.o
	if o.mirror != "" {
		p.mirrorDirs()
	}
	var names []string
	if o.flat != "" && o.mirror == "" {
		names = make([]string, len(p.files))
		var taken []string
		for i, in := range p.files {
			out, ok := name(in, o.flat)
			if !ok {
				continue
			}
			names[i] = out
			if o.op != opCompress {
				taken = append(taken, base(out))
			} else if !o.exclude || !compressed(in) {
				taken = append(taken, base(in))
			}
		}
		if p.collide(taken) {
			return true, nil
		}
	}
	for i, in := range p.files {
		if err := p.ctx.Err(); err != nil {
			return true, err
		}
		var out string
		ok := true
		switch {
		case names != nil:
			out, ok = names[i], names[i] != ""
		case o.mirror == "":
			out, ok = name(in, "")
		case hasDots(in):
			p.log(showNormal, "zstd: --output-dir-mirror cannot %s '%s' into '%s'%s", verb, in, o.mirror, end)
			ok = false
		default:
			out, ok = name(in, parent(join(o.mirror, trim(in))))
		}
		if ok {
			if ok, err = one(in, out); err != nil {
				return true, err
			}
		}
		if ok {
			p.processed++
		} else {
			failed = true
		}
	}
	return failed, nil
}

// into runs one for each input, with the one output that -o or -c names.
func (p *prog) into(one func(in, out string) (bool, error)) (failed bool, err error) {
	for _, in := range p.files {
		if err := p.ctx.Err(); err != nil {
			return true, err
		}
		ok, err := one(in, p.o.out)
		if err != nil {
			return true, err
		}
		if ok {
			p.processed++
		} else {
			failed = true
		}
	}
	return failed, nil
}

// concat warns that the inputs go into one output. ok is false when zstd
// ends here.
func (p *prog) concat() (ok bool) {
	o := &p.o
	if o.op == opTest || len(p.files) == 1 {
		return true
	}
	if o.out == stdoutName {
		p.log(showNormal, "zstd: WARNING: all input files will be processed and concatenated into stdout. \n")
	} else {
		p.log(showNormal, "zstd: WARNING: all input files will be processed and concatenated into a single output file: %s \n", o.out)
	}
	p.log(showNormal, "The concatenated output CANNOT regenerate original file names nor directory structure. \n")
	if o.remove {
		p.log(showNormal, "Since it's a destructive operation, input files will not be removed. \n")
		o.remove = false
	}
	if o.out == stdoutName || o.force {
		return true
	}
	if p.show <= showErrors {
		p.log(showErrors, "Concatenating multiple processed inputs into a single output loses file metadata. \n")
		p.log(showErrors, "Aborting. \n")
		return false
	}
	return p.confirm("Proceed? (y/n): ", "Aborting...")
}

// confirm asks a question, and reports whether the answer is yes. refused
// is the message for another answer.
func (p *prog) confirm(question, refused string) bool {
	if p.hasStdin {
		fmt.Fprint(p.inv.Stderr, "stdin is an input - not proceeding.\n")
		return false
	}
	fmt.Fprint(p.inv.Stderr, question)
	var c [1]byte
	n, err := io.ReadFull(p.inv.Stdin, c[:])
	yes := n == 1 && (c[0] == 'y' || c[0] == 'Y')
	if !yes {
		fmt.Fprintf(p.inv.Stderr, "%s \n", refused)
	}
	// Leave out the rest of the line.
	for err == nil && c[0] != '\n' {
		_, err = io.ReadFull(p.inv.Stdin, c[:])
	}
	return yes
}

// blank hides the progress on a terminal.
func (p *prog) blank() {
	if !p.o.noProgress && (p.o.progress || p.show >= showNormal && p.inv.IsTerminal(2)) {
		p.log(showErrors, "\r%79s\r", "")
	}
}

// summary writes a line about the work, which the level of the messages or
// --progress asks for.
func (p *prog) summary(format string, args ...any) {
	if p.show >= showNormal || p.o.progress {
		p.log(showErrors, format, args...)
	}
}

// showFile reports whether each file has a line of its own. It has one when it is the only file, or with -v.
func (p *prog) showFile() bool {
	return len(p.files) <= 1 || p.show >= showVerbose
}

// human returns the size n as zstd writes it: a number in a column of width
// characters, and its unit in a column of unitWidth characters.
func (p *prog) human(n uint64, width, unitWidth int) string {
	v, unit, prec := float64(n), " B", 0
	switch {
	case p.show <= showVerbose:
		units := [...]string{" B", " KiB", " MiB", " GiB", " TiB", " PiB", " EiB"}
		i := 0
		for i < len(units)-1 && n>>(10*(i+1)) != 0 {
			i++
		}
		v, unit = math.Ldexp(v, -10*i), units[i]
		switch {
		case v >= 100 || uint64(v) == n:
		case v >= 10:
			prec = 1
		case v > 1:
			prec = 2
		default:
			prec = 3
		}
	case n >= 1<<53:
		v, unit, prec = v/(1<<20), " MiB", 2
	}
	return fmt.Sprintf("%*.*f%*s", width, prec, v, unitWidth, unit)
}

// pad returns name with spaces up to 20 bytes.
func pad(name string) string {
	return name + strings.Repeat(" ", max(20-len(name), 0))
}

// input is the input of one run. It stops when the context ends, and
// remembers an error of a read. It counts the bytes that it gives.
type input struct {
	ctx context.Context
	r   io.Reader
	n   int64
	err error
}

func (r *input) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0, err
	}
	n, err := r.r.Read(b)
	r.n += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

// openInput opens the file name to read, for an operation of zstd. The
// information is nil for the standard input. ok is false after a message.
func (p *prog) openInput(name string) (f io.ReadCloser, info fs.FileInfo, ok bool) {
	if name == stdinName {
		if p.usedStdin {
			// zstd closes the standard input after the first use.
			return errReader{}, nil, true
		}
		p.usedStdin = true
		return io.NopCloser(p.inv.Stdin), nil, true
	}
	info, err := p.inv.Stat(name)
	if err != nil {
		p.log(showErrors, "zstd: can't stat %s : %s -- ignored \n", name, applet.ErrorText(err))
		return nil, nil, false
	}
	if m := info.Mode(); !m.IsRegular() && m&fs.ModeNamedPipe == 0 && !descriptorPipe(name) &&
		(!p.o.blockDevices || m&fs.ModeDevice == 0 || m&fs.ModeCharDevice != 0) {
		p.log(showErrors, "zstd: %s is not a regular file -- ignored \n", name)
		return nil, nil, false
	}
	file, err := p.inv.Open(name)
	if err != nil {
		p.log(showErrors, "zstd: %s: %s \n", name, applet.ErrorText(err))
		return nil, nil, false
	}
	if now, err := file.Stat(); err == nil {
		info = now
	}
	return file, info, true
}

// errReader is an input that is closed.
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, fs.ErrClosed }

func (errReader) Close() error { return nil }

// descriptorPipe reports whether name is a name that a shell gives to a
// pipe, as <(...) does.
func descriptorPipe(name string) bool {
	return strings.HasPrefix(name, "/dev/fd/") || strings.HasPrefix(name, "/proc/self/fd/")
}

// removeInput removes the file name after a success, for --rm.
func (p *prog) removeInput(name string) error {
	fsys, rel, err := p.inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}
