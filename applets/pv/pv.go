// Package pv is the applet pv, which follows pv 1.12.7 (D47, D51, W327). It
// copies files, or its standard input, to its standard output, and writes the
// progress to its standard error.
//
// The applet has the flags that a pipe needs: what to show, the size, the
// interval, the limit of the rate, the lines, the name and the output file. It
// refuses the flags that watch or change another process, the formats, and the
// ways to write that depend on the system, such as --direct-io. Three things
// differ from pv:
//
//   - The average rate of -a, and the time of -e, come from the updates of the
//     last 30 seconds.
//   - An output file that is also an input stays as it is. pv empties it, and
//     then writes the same error.
//   - A buffer of -B has at most 16 MiB.
package pv

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Pv is the applet pv.
var Pv = &applet.Command{Name: "pv", Run: run}

// The exit statuses of pv. The first four add up.
const (
	statusAccess   = 2
	statusSameFile = 4
	statusTransfer = 16
	statusUsage    = 64
)

const (
	defaultBuffer = 128 << 10
	maxBuffer     = 16 << 20

	defaultInterval = time.Second
	minInterval     = 100 * time.Millisecond
	maxInterval     = 10 * time.Minute

	defaultWidth = 80
	maxWidth     = 10000
)

// options holds the command line.
type options struct {
	progress, timer, eta, rate, average, bytes bool

	numeric, quiet, force bool
	bits, si, wait        bool
	lines, null           bool
	stopAtSize, discard   bool

	delay, interval time.Duration
	// size is the size that the command line gives, when hasSize is true.
	size    uint64
	hasSize bool
	width   int
	name    string
	output  string
	limit   uint64
	buffer  uint64
}

// noFlags holds the flags of pv that the applet refuses. A flag with "=" after
// it takes a value.
var noFlags = []string{
	"I fineta", "T buffer-percent", "A last-written=", "F format=", "g gauge", "m average-rate-window=", "H height=",
	"u bar-style=", "x extra-display=", "9 conemu", "v stats", "c cursor", "J pipe-buffer-size=", "E skip-errors",
	"Z error-skip-block=", "Y sync", "K direct-io", "O sparse", "U store-and-forward=", "d watchfd=", "R remote=",
	"Q query=", "M monitor=", "P pidfile=",
}

// parse reads the command line.
func parse(inv *applet.Invocation) (*options, []string, applet.Result, bool) {
	o := &options{interval: defaultInterval}
	var bad string
	// value reads the value of the flag short with read. The message of a value
	// that is not valid ends with what.
	value := func(short, what string, read func(string) bool) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			if bad == "" && !read(s) {
				bad = "-" + short + ": " + s + ": " + what
			}
			return nil
		})
	}
	const (
		noSize    = "numeric value not understood"
		noNumber  = "numeric argument expected"
		noInteger = "integer argument expected"
	)
	number := func(p *uint64) func(string) bool {
		return func(s string) (ok bool) {
			*p, ok = parseSize(s, o.si)
			return ok
		}
	}
	seconds := func(p *time.Duration) func(string) bool {
		return func(s string) (ok bool) {
			*p, ok = parseSeconds(s)
			return ok
		}
	}
	var sizeFile string
	flags := ox.Flags().
		Bool("progress", "show a bar", ox.Short("p"), ox.Bind(&o.progress)).
		Bool("timer", "show the time since the start", ox.Short("t"), ox.Bind(&o.timer)).
		Bool("eta", "show the time until the end, when pv knows the size", ox.Short("e"), ox.Bind(&o.eta)).
		Bool("rate", "show the rate since the last update", ox.Short("r"), ox.Bind(&o.rate)).
		Bool("average-rate", "show the rate of the last 30 seconds", ox.Short("a"), ox.Bind(&o.average)).
		Bool("bytes", "show the number of bytes", ox.Short("b"), ox.Bind(&o.bytes)).
		Bool("numeric", "write only numbers, one update on each line", ox.Short("n"), ox.Bind(&o.numeric)).
		Bool("quiet", "show nothing", ox.Short("q"), ox.Bind(&o.quiet)).
		Bool("bits", "show the number of bits, and the rate in bits", ox.Short("8"), ox.Bind(&o.bits)).
		Hook("si", "count with 1000 in place of 1024, also in the values after this flag", func(*ox.Context) { o.si = true }, ox.Short("k")).
		Bool("wait", "start at the first byte", ox.Short("W"), ox.Bind(&o.wait)).
		Var("delay-start", "show nothing in the first SEC seconds", ox.HookT, ox.Short("D"), ox.Spec("SEC"), value("D", noNumber, seconds(&o.delay))).
		Var("size", "take SIZE as the size, or the size of a file for @FILE", ox.HookT, ox.Short("s"), ox.Spec("SIZE"), value("s", noSize, func(s string) bool {
			if name, ok := strings.CutPrefix(s, "@"); ok {
				sizeFile = name
				return true
			}
			sizeFile, o.hasSize = "", true
			return number(&o.size)(s)
		})).
		Bool("line-mode", "count lines in place of bytes", ox.Short("l"), ox.Bind(&o.lines)).
		Bool("null", "count lines that end with NUL", ox.Short("0"), ox.Bind(&o.null)).
		Var("interval", "write an update each SEC seconds", ox.HookT, ox.Short("i"), ox.Spec("SEC"), value("i", noNumber, seconds(&o.interval))).
		Var("width", "take WIDTH columns for the terminal", ox.HookT, ox.Short("w"), ox.Spec("WIDTH"), value("w", noInteger, func(s string) bool {
			n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 31)
			o.width = int(min(n, maxWidth))
			return err == nil
		})).
		String("name", "write NAME before each update", ox.Short("N"), ox.Spec("NAME"), ox.Bind(&o.name)).
		Bool("force", "show the progress also when the standard error is not a terminal", ox.Short("f"), ox.Bind(&o.force)).
		String("output", "write to FILE", ox.Short("o"), ox.Spec("FILE"), ox.Bind(&o.output)).
		Var("rate-limit", "copy at most RATE bytes in a second, or lines with -l", ox.HookT, ox.Short("L"), ox.Spec("RATE"), value("L", noSize, number(&o.limit))).
		Var("buffer-size", "read at most BYTES bytes at once", ox.HookT, ox.Short("B"), ox.Spec("BYTES"), value("B", noSize, number(&o.buffer))).
		Bool("no-splice", "do nothing, because the applet always copies through its memory", ox.Short("C")).
		Bool("stop-at-size", "stop after the size of -s", ox.Short("S"), ox.Bind(&o.stopAtSize)).
		Bool("discard", "write nothing to the standard output", ox.Short("X"), ox.Bind(&o.discard))
	for _, f := range noFlags {
		short, long, _ := strings.Cut(f, " ")
		name, takes := strings.CutSuffix(long, "=")
		refuse := func() {
			if bad == "" {
				bad = "the flag --" + name + " is not in the pv of hail"
			}
		}
		if takes {
			flags = flags.Var(name, "refused", ox.HookT, ox.Short(short), ox.Hidden(true),
				ox.Default(func(*ox.Context, string) error { refuse(); return nil }))
		} else {
			flags = flags.Hook(name, "refused", func(*ox.Context) { refuse() }, ox.Short(short), ox.Hidden(true))
		}
	}
	args, res, ok := inv.Parse(applet.Spec{
		Usage:        "copy files to the standard output, and show the progress",
		Operands:     "[FILE]...",
		Status:       statusUsage,
		HelpShort:    "h",
		VersionShort: "V",
		Hint:         "Try `pv --help' for more information.",
		Flags:        flags,
	})
	if !ok {
		return nil, nil, res, false
	}
	if bad != "" {
		quotestyle.Errorf(inv, "%s", bad)
		return nil, nil, applet.Exit(statusUsage), false
	}
	if sizeFile != "" {
		fi, err := inv.Stat(sizeFile)
		if err != nil {
			quotestyle.Errorf(inv, "%s: %s", sizeFile, applet.ErrorText(err))
			return nil, nil, applet.Exit(statusUsage), false
		}
		o.size, o.hasSize = uint64(max(fi.Size(), 0)), true
	}
	o.interval = min(max(o.interval, minInterval), maxInterval)
	o.lines = o.lines || o.null
	// -8 also shows the number, and -S needs a size.
	o.bytes = o.bytes || o.bits
	o.hasSize = o.hasSize && o.size > 0
	o.stopAtSize = o.stopAtSize && o.hasSize
	if !o.progress && !o.timer && !o.eta && !o.rate && !o.average && !o.bytes && !o.numeric {
		o.progress, o.timer, o.eta, o.rate, o.bytes = true, true, true, true, true
	}
	return o, args, applet.Result{}, true
}

// parseSize reads a number that can have a point and a suffix K, M, G or T.
func parseSize(s string, si bool) (uint64, bool) {
	s = strings.TrimLeft(s, " \t")
	unit := 1.0
	if s != "" {
		base := 1024.0
		if si {
			base = 1000
		}
		if i := strings.IndexByte("KMGT", s[len(s)-1]&^0x20); i >= 0 {
			unit = math.Pow(base, float64(i+1))
			s = strings.TrimRight(s[:len(s)-1], " ")
		}
	}
	n, ok := parseDecimal(s)
	if n *= unit; !ok || n >= 1<<63 {
		return 0, false
	}
	return uint64(n), true
}

// parseSeconds reads a number of seconds that can have a point.
func parseSeconds(s string) (time.Duration, bool) {
	n, ok := parseDecimal(strings.TrimLeft(s, " \t"))
	if !ok {
		return 0, false
	}
	return time.Duration(min(n, 1e9) * float64(time.Second)), true
}

// parseDecimal reads digits with at most one point or comma between them.
func parseDecimal(s string) (float64, bool) {
	s = strings.Replace(s, ",", ".", 1)
	digits := false
	for i := range len(s) {
		switch {
		case s[i] >= '0' && s[i] <= '9':
			digits = true
		case s[i] != '.':
			return 0, false
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil && digits
}

// input is a file to copy.
type input struct {
	name string
	r    io.Reader
	f    vfs.File
}

// run runs pv.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o, args, res, ok := parse(inv)
	if !ok {
		return res
	}
	if len(args) == 0 {
		args = []string{"-"}
	}
	c := &copier{ctx: ctx, inv: inv, o: o}
	var inputs []input
	defer func() {
		for _, in := range inputs {
			if in.f != nil {
				_ = in.f.Close()
			}
		}
	}()
	var total uint64
	known := true
	for _, name := range args {
		in, size, sized, status := c.open(name)
		if status != 0 {
			c.status |= status
			known = false
			continue
		}
		inputs = append(inputs, in)
		if total += size; !sized {
			known = false
		}
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if len(inputs) == 0 {
		return applet.Exit(c.status)
	}
	if o.hasSize {
		total, known = o.size, true
	}
	c.out = inv.Stdout
	if o.output != "" {
		f, err := inv.OpenFile(o.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o600)
		if err != nil {
			quotestyle.Errorf(inv, "%s: %s", o.output, applet.ErrorText(err))
			return applet.Exit(statusAccess)
		}
		defer f.Close()
		c.out = f
	}
	m := &meter{o: o, now: inv.Now, w: inv.Stderr, size: total, known: known && total > 0, width: c.columns}
	m.hidden = o.quiet || !o.numeric && !o.force && !inv.IsTerminal(2)
	c.m = m
	c.copyAll(inputs)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(c.status)
}

// columns returns the width of the terminal.
func (c *copier) columns() int {
	if c.o.width > 0 {
		return c.o.width
	}
	if size, err := c.inv.TerminalSize(2); err == nil && size.Cols > 0 {
		return min(int(size.Cols), maxWidth)
	}
	return defaultWidth
}

// open opens the input name. It returns its size in bytes or lines, and whether
// it has one. The status is not 0 after an error.
func (c *copier) open(name string) (in input, size uint64, sized bool, status int) {
	in = input{name: name}
	var fi fs.FileInfo
	var err error
	if name == "-" {
		in.r = c.inv.Stdin
		f, ok := c.inv.Stdin.(fs.File)
		if !ok {
			return in, 0, false, 0
		}
		if fi, err = f.Stat(); err != nil {
			return in, 0, false, 0
		}
	} else {
		if in.f, err = c.inv.Open(name); err == nil {
			fi, err = in.f.Stat()
		}
		if err != nil {
			if in.f != nil {
				_ = in.f.Close()
			}
			quotestyle.Errorf(c.inv, "%s: %s", name, applet.ErrorText(err))
			return in, 0, false, statusAccess
		}
		in.r = in.f
	}
	if out := c.outputInfo(); out != nil && fi.Mode().IsRegular() && vfs.SameFile(fi, out) {
		if in.f != nil {
			_ = in.f.Close()
		}
		quotestyle.Errorf(c.inv, "%s: input file is also the output", name)
		return in, 0, false, statusSameFile
	}
	s, seeks := in.r.(io.Seeker)
	switch {
	case c.o.hasSize || !seeks:
		return in, 0, false, 0
	case fi.Mode().IsRegular() && c.o.lines:
		if name == "-" {
			return in, 0, false, 0
		}
		n, ok := c.countLines(in.r)
		if _, err := s.Seek(0, io.SeekStart); err != nil {
			quotestyle.Errorf(c.inv, "%s: %s", name, applet.ErrorText(err))
			_ = in.f.Close()
			return in, 0, false, statusAccess
		}
		return in, n, ok, 0
	case fi.Mode().IsRegular():
		return in, uint64(max(fi.Size(), 0)), true, 0
	case fi.Mode()&fs.ModeDevice != 0 && fi.Mode()&fs.ModeCharDevice == 0 && !c.o.lines:
		// The size of a disk is where it ends.
		at, err := s.Seek(0, io.SeekCurrent)
		if err != nil {
			return in, 0, false, 0
		}
		end, err := s.Seek(0, io.SeekEnd)
		if _, berr := s.Seek(at, io.SeekStart); err != nil || berr != nil {
			return in, 0, false, 0
		}
		return in, uint64(max(end, 0)), true, 0
	}
	return in, 0, false, 0
}

// outputInfo returns the properties of the output, or nil.
func (c *copier) outputInfo() fs.FileInfo {
	if c.o.output != "" {
		if fi, err := c.inv.Stat(c.o.output); err == nil {
			return fi
		}
		return nil
	}
	if f, ok := c.inv.Stdout.(interface{ Stat() (fs.FileInfo, error) }); ok && !c.o.discard {
		if fi, err := f.Stat(); err == nil {
			return fi
		}
	}
	return nil
}

// countLines counts the lines of r.
func (c *copier) countLines(r io.Reader) (uint64, bool) {
	buf := make([]byte, defaultBuffer)
	var n uint64
	for c.ctx.Err() == nil {
		k, err := r.Read(buf)
		n += c.count(buf[:k])
		if errors.Is(err, io.EOF) {
			return n, true
		}
		if err != nil {
			return 0, false
		}
	}
	return 0, false
}
