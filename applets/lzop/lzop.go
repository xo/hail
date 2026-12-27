// Package lzop holds the applets lzop, unlzop and lzopcat, which follow
// lzop 1.04 (D47, D51). The package applets/internal/lzo reads and writes
// the format, and holds no code of lzop. The compressed bytes differ from
// those of lzop, which D63 allows: lzop reads them, and the applets read
// what lzop writes.
//
// The applets work in one thread, and take -T and change nothing. They read
// a block of up to 64 MiB, which the format allows, where lzop stops at
// 256 KiB. They leave out -I, which shows how lzop was built.
package lzop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// The applets.
var (
	// Lzop is the applet lzop.
	Lzop = &applet.Command{Name: "lzop", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{})
	}}
	// Unlzop is the applet unlzop, which is lzop -d.
	Unlzop = &applet.Command{Name: "unlzop", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{decompress: true})
	}}
	// Lzopcat is the applet lzopcat, which is lzop -dc.
	Lzopcat = &applet.Command{Name: "lzopcat", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		return run(ctx, inv, options{decompress: true, stdout: true})
	}}
)

// mode is what lzop does.
type mode int

// The modes. Of several, the last one here wins.
const (
	modeCompress mode = iota
	modeDecompress
	modeTest
	modeList
	modeLs
	modeInfo
)

// The names that a header can give the output.
type naming int

const (
	// nameDerived takes the name of the compressed file.
	nameDerived naming = iota
	// nameBase takes the last part of the name in the header, for -N.
	nameBase
	// namePath takes the whole name in the header, for -P.
	namePath
)

// The exit statuses.
const (
	statusError   = 1
	statusWarning = 2
)

// The names of the standard files, as the messages show them.
const (
	stdinName  = "<stdin>"
	stdoutName = "<stdout>"
)

// options holds the flags.
type options struct {
	decompress, test, list, ls, info bool
	// lsFlags holds the letters after --ls=.
	lsFlags string

	level     int
	stdout    bool
	output    string
	hasOutput bool
	path      string
	hasPath   bool
	// sawPath is true after -p, and not after -x, which sets hasPath too.
	sawPath    bool
	suffix     string
	hasSuffix  bool
	force      int
	keep       bool
	remove     bool
	naming     naming
	noMode     bool
	noTime     bool
	noStdin    bool
	noWarn     bool
	ignoreWarn bool
	crc32      bool
	checksum   int
	noChecksum bool
	filter     int
	verbose    int
	quiet      bool
}

// mode returns what the flags ask for.
func (o *options) mode() mode {
	switch {
	case o.info:
		return modeInfo
	case o.ls:
		return modeLs
	case o.list:
		return modeList
	case o.test:
		return modeTest
	case o.decompress:
		return modeDecompress
	}
	return modeCompress
}

// stop ends lzop at once, with a status.
type stop struct {
	status int
}

func (s *stop) Error() string {
	return fmt.Sprintf("lzop ends with the status %d", s.status)
}

// prog runs one command line.
type prog struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    options
	mode mode
	// status is the exit status so far.
	status int
	// outTTY and errTTY are true when the output goes to a terminal, which
	// gets no control character of a name (D82).
	outTTY, errTTY bool
	// open is true when the last line of the standard error has no end yet,
	// as during -t.
	open bool
	// shared is the output of every file with -o and for the standard
	// output, once open. badShared is true after it did not open.
	shared    *output
	badShared bool
	// many is true for more than one input.
	many bool
	// totals of the lists and of -t.
	files, parts  int
	packed, plain int64
}

// spec returns the flags, for the help.
func spec() applet.Spec {
	return applet.Spec{
		Usage:    "compress each FILE into FILE.lzo, or the standard input into the standard output, in the format of lzop",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("decompress", "decompress", ox.Short("d")).
			Bool("extract", "decompress into the current directory with the stored path; the same as -dPp", ox.Short("x")).
			Bool("test", "test the compressed files", ox.Short("t")).
			Bool("list", "list what is in the compressed files; -v shows more", ox.Short("l")).
			String("ls", "list the files as ls -l does; F marks programs, G leaves out the group and Q quotes the names", ox.Spec("[=FLAGS]")).
			Bool("info", "list each field of the headers").
			Bool("stdout", "write to the standard output", ox.Short("c")).
			String("output", "write to FILE", ox.Short("o"), ox.Spec("FILE")).
			String("path", "write into the directory DIR, or into this one without DIR", ox.Short("p"), ox.Spec("[DIR]")).
			Bool("force", "overwrite an output that exists, and use a terminal", ox.Short("f")).
			Bool("no-checksum", "write or check no checksum of the data", ox.Short("F")).
			Bool("no-name", "take the name of an output from the compressed file, which is the default", ox.Short("n")).
			Bool("name", "take the name of an output from the header", ox.Short("N")).
			String("P", "store the path of each file, or take it from the header", ox.Short("P"), ox.ShortOnly()).
			String("suffix", "use the suffix SUF and not .lzo", ox.Short("S"), ox.Spec("SUF")).
			Bool("unlink", "remove each input that succeeds", ox.Short("U")).
			Bool("keep", "keep the inputs, which is the default", ox.Short("k")).
			Bool("quiet", "write fewer messages", ox.Short("q")).
			Bool("verbose", "write more messages", ox.Short("v")).
			Bool("checksum", "store a checksum of the data; twice, one of the compressed data too", ox.Short("C")).
			Bool("crc32", "store CRC-32 checksums and not Adler-32").
			Bool("fast", "compress faster, as -1 does; -1 to -9 give the level, and -3 is the default").
			Bool("best", "compress as much as possible, as -9 does").
			String("filter", "store the difference of each byte from the one N bytes before it, for N from 1 to 16", ox.Spec("N")).
			Bool("no-mode", "do not restore or store the mode").
			Bool("no-time", "do not restore or store the time").
			Bool("no-stdin", "do not read the standard input").
			Bool("no-warn", "write no warning").
			Bool("ignore-warn", "write no warning, and do not end with the status 2").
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

// run runs the applets, with the flags o that the name gives.
func run(ctx context.Context, inv *applet.Invocation, o options) applet.Result {
	p := &prog{ctx: ctx, inv: inv, o: o, outTTY: inv.IsTerminal(1), errTTY: inv.IsTerminal(2)}
	err := p.main()
	var s *stop
	switch {
	case err == nil:
		return applet.Exit(p.status)
	case errors.As(err, &s):
		return applet.Exit(s.status)
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	}
	return inv.WriteError(err)
}

// clean returns the text s for a terminal: a control character becomes an
// escape, such as \033 (D82). Without tty, it returns s as it is.
func clean(s string, tty bool) string {
	control := func(c byte) bool { return c < ' ' || c == 0x7f }
	if !tty || !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r >= 0x7f && r < 0xa0 }) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80 && control(byte(r)):
			fmt.Fprintf(&b, "\\%03o", r)
		case r >= 0x80 && r < 0xa0:
			// The controls of ISO 6429 that take two bytes in UTF-8.
			fmt.Fprintf(&b, "\\302\\%03o", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// show returns the name name for the standard error.
func (p *prog) show(name string) string {
	return clean(name, p.errTTY)
}

// line writes one line to the standard error, after the end of the line
// before it.
func (p *prog) line(format string, args ...any) {
	if p.open {
		p.open = false
		fmt.Fprintln(p.inv.Stderr)
	}
	fmt.Fprintf(p.inv.Stderr, format+"\n", args...)
}

// message writes a line with the name of the applet.
func (p *prog) message(format string, args ...any) {
	p.line("%s: %s", p.inv.ShortName(), fmt.Sprintf(format, args...))
}

// fail reports an error of the file name, and goes on.
func (p *prog) fail(name, format string, args ...any) {
	p.status = statusError
	p.message("%s: %s", p.show(name), fmt.Sprintf(format, args...))
}

// warn reports a warning about the file name.
func (p *prog) warn(name, format string, args ...any) {
	if p.o.ignoreWarn {
		return
	}
	if p.status == 0 {
		p.status = statusWarning
	}
	if !p.o.quiet && !p.o.noWarn {
		p.message("%s: warning: %s", p.show(name), fmt.Sprintf(format, args...))
	}
}

// fatal reports the error text about the file name, and ends the run.
func (p *prog) fatal(text, name string) error {
	p.message("%s: %s", text, p.show(name))
	return &stop{statusError}
}

// skipping tells which output a failure leaves out.
func (p *prog) skipping(in, out string) {
	if !p.o.quiet {
		p.line("skipping %s [%s]", p.show(in), p.show(out))
	}
}

// badUsage reports a bad command line, and ends the run.
func (p *prog) badUsage(format string, args ...any) error {
	p.message("%s", p.show(fmt.Sprintf(format, args...)))
	return p.synopsis()
}

// synopsis writes the line of the usage, and ends the run.
func (p *prog) synopsis() error {
	fmt.Fprintf(p.inv.Stderr, "Usage: %s [-dxtlcfnNPFCUkqv1-9] [-o FILE] [-p[DIR]] [-S SUFFIX] [FILE]...\n", p.inv.ShortName())
	return &stop{statusError}
}

// main reads the command line and does what it asks. An error that is not
// a *stop is an error of the standard output, or the end of the context.
func (p *prog) main() error {
	names, err := p.commandLine()
	if err != nil {
		return err
	}
	if p.o.keep {
		p.o.remove = false
	}
	if !p.terminals(names) {
		return &stop{statusError}
	}
	p.many = len(names) > 1
	one := p.compress
	switch p.mode {
	case modeDecompress, modeTest:
		one = p.decompress
	case modeList, modeLs, modeInfo:
		one = p.list
	}
	for _, name := range names {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		if err := one(name); err != nil {
			if p.shared != nil {
				_ = p.finishShared()
			}
			return err
		}
	}
	if p.shared != nil {
		if err := p.finishShared(); err != nil {
			return err
		}
	}
	return p.summary()
}

// terminals reports, with a message, that a terminal does not get or give
// compressed data without -f.
func (p *prog) terminals(names []string) bool {
	if p.o.force > 0 {
		return true
	}
	in, out := "compressed", "uncompressed"
	if p.mode == modeCompress {
		in, out = out, in
	}
	switch {
	case names[0] == stdinName && p.inv.IsTerminal(0):
		p.fail(stdinName, "%s data not read from a terminal", in)
	case p.mode <= modeDecompress && p.o.stdout && p.outTTY:
		p.fail(stdoutName, "%s data not written to a terminal", out)
	default:
		return true
	}
	return false
}
