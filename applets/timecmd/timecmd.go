// Package timecmd is the applet time, which follows GNU time 1.10 (D47,
// D51). It runs a program through the runner of the invocation, and then
// reports the time and the other resources that the program used.
//
// The package is not named time, so that it can use the package time of
// Go.
package timecmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sigtab"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Time is the applet time.
var Time = &applet.Command{Name: "time", Run: run}

// The formats of GNU time. Each line ends in "\n" when time writes it.
const (
	defaultFormat = "%Uuser %Ssystem %Eelapsed %PCPU (%Xavgtext+%Davgdata %Mmaxresident)k\n" +
		"%Iinputs+%Ooutputs (%Fmajor+%Rminor)pagefaults %Wswaps"
	posixFormat   = "real %e\nuser %U\nsys %S"
	verboseFormat = "\tCommand being timed: \"%C\"\n" +
		"\tUser time (seconds): %U\n" +
		"\tSystem time (seconds): %S\n" +
		"\tPercent of CPU this job got: %P\n" +
		"\tElapsed (wall clock) time (h:mm:ss or m:ss): %E\n" +
		"\tAverage shared text size (kbytes): %X\n" +
		"\tAverage unshared data size (kbytes): %D\n" +
		"\tAverage stack size (kbytes): %p\n" +
		"\tAverage total size (kbytes): %K\n" +
		"\tMaximum resident set size (kbytes): %M\n" +
		"\tAverage resident set size (kbytes): %t\n" +
		"\tMajor (requiring I/O) page faults: %F\n" +
		"\tMinor (reclaiming a frame) page faults: %R\n" +
		"\tVoluntary context switches: %w\n" +
		"\tInvoluntary context switches: %c\n" +
		"\tSwaps: %W\n" +
		"\tFile system inputs: %I\n" +
		"\tFile system outputs: %O\n" +
		"\tSocket messages sent: %s\n" +
		"\tSocket messages received: %r\n" +
		"\tSignals delivered: %k\n" +
		"\tPage size (bytes): %Z\n" +
		"\tExit status: %x"
)

// pageSize returns the size of a page of memory. A test replaces it.
var pageSize = syscall.Getpagesize

// options holds what the options ask for.
type options struct {
	format         string
	posix, verbose bool
	appendOut      bool
	quiet          bool
	output         string
	outputSet      bool
}

// report holds what time reports about one run.
type report struct {
	argv    []string
	res     applet.Result
	usage   proc.Usage
	elapsed time.Duration
	// pageSize is the size of a page of memory.
	pageSize int
}

// run runs time.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	format, set := inv.Env.Lookup("TIME")
	if !set {
		format = defaultFormat
	}
	o.format = format
	// The last of -f and -p gives the format. -v wins over both, wherever
	// it is.
	setFormat := func(_ *ox.Context, s string) error {
		o.format, o.posix = s, false
		return nil
	}
	portable := func(*ox.Context) error {
		o.format, o.posix = posixFormat, true
		return nil
	}
	verbose := func(*ox.Context) error {
		o.verbose = true
		return nil
	}
	argv, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program, and then show the time and the resources that it used",
		Operands:      "PROGRAM [ARG]...",
		Status:        125,
		StopAtOperand: true,
		VersionShort:  "V",
		LongOptions:   []string{"append", "format", "help", "output-file", "portability", "quiet", "verbose", "version"},
		Flags: ox.Flags().
			Bool("append", "with -o, add to FILE and keep what it holds", ox.Short("a"), ox.Bind(&o.appendOut)).
			Var("format", "show the resources in the format FORMAT", ox.HookT, ox.Default(setFormat), ox.Short("f"), ox.Spec("FORMAT")).
			String("output-file", "write the report to FILE and not to the standard error", ox.Short("o"), ox.BindSet(&o.output, &o.outputSet), ox.Spec("FILE")).
			Hook("portability", "use the format of POSIX", portable, ox.Short("p")).
			Bool("quiet", "do not say how the program ended", ox.Short("q"), ox.Bind(&o.quiet)).
			Hook("verbose", "show every resource, one on each line", verbose, ox.Short("v")),
	})
	if !ok {
		return res
	}
	if len(argv) == 0 {
		// GNU time names itself by its whole first argument, as in
		// "/usr/bin/time: missing program to run".
		fmt.Fprintf(inv.Stderr, "%s: missing program to run\n", inv.Name())
		return inv.Usage(125, "")
	}
	if o.verbose {
		o.format, o.posix = verboseFormat, false
	}
	var out io.Writer = inv.Stderr
	if o.outputSet {
		flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
		if o.appendOut {
			flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
		}
		f, err := inv.OpenFile(o.output, flag, 0o666)
		if err != nil {
			fmt.Fprintf(inv.Stderr, "%s: %s: %s\n", inv.Name(), o.output, applet.ErrorText(err))
			return applet.Exit(125)
		}
		defer f.Close()
		out = f
	}
	r := &report{argv: argv, pageSize: pageSize()}
	start := inv.Now()
	r.res, r.usage = runProgram(ctx, inv, argv)
	r.elapsed = inv.Now().Sub(start)
	var b strings.Builder
	if !o.quiet && !o.posix {
		switch {
		case r.res.Signal != 0:
			fmt.Fprintf(&b, "Command terminated by signal %d\n", int(r.res.Signal))
		case r.res.Status != 0:
			fmt.Fprintf(&b, "Command exited with non-zero status %d\n", r.res.Status)
		}
	}
	r.format(&b, o.format)
	b.WriteByte('\n')
	_, _ = io.WriteString(out, b.String())
	return applet.Exit(r.res.Status)
}

// runProgram runs the program argv through the runner of inv. A program
// that cannot start gives the status 127 when it is not found and 126
// otherwise, after a message, as the child of GNU time gives it.
func runProgram(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, proc.Usage) {
	var res applet.Result
	var u proc.Usage
	var err error
	switch r := inv.Runner.(type) {
	case nil:
		err = &fs.PathError{Op: "exec", Path: argv[0], Err: syscall.ENOSYS}
	case applet.UsageRunner:
		res, u, err = r.RunUsage(ctx, inv, argv)
	default:
		res, err = r.Run(ctx, inv, argv)
	}
	if err == nil {
		return res, u
	}
	fmt.Fprintf(inv.Stderr, "%s: cannot run %s: %s\n", inv.Name(), argv[0], applet.ErrorText(err))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOENT) {
		return applet.Exit(127), proc.Usage{}
	}
	return applet.Exit(126), proc.Usage{}
}

// format writes the report in the format format to b, as GNU time reads
// it: % starts a resource, and \ starts an escape of a tab, a newline or a
// backslash. Anything else after % or \ is written after a question mark.
func (r *report) format(b *strings.Builder, format string) {
	for i := 0; i < len(format); i++ {
		c := format[i]
		switch {
		case c == '%' && i+1 < len(format):
			i++
			if format[i] != 'T' {
				r.resource(b, format[i])
				continue
			}
			if i+1 == len(format) {
				b.WriteString("T=missing letter")
				continue
			}
			i++
			r.end(b, format[i])
		case c == '%':
			b.WriteByte('?')
		case c == '\\' && i+1 < len(format):
			i++
			switch format[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case '\\':
				b.WriteByte('\\')
			default:
				b.WriteString("?\\")
				b.WriteByte(format[i])
			}
		case c == '\\':
			b.WriteString("?\\")
		default:
			b.WriteByte(c)
		}
	}
}

// end writes how the program ended, for the letter c after %T.
func (r *report) end(b *strings.Builder, c byte) {
	signal := int(r.res.Signal)
	switch {
	case strings.IndexByte("txnso", c) < 0:
		b.WriteString("T?=unknown")
	case c == 't' && signal != 0:
		b.WriteString("signalled")
	case c == 't':
		b.WriteString("normal")
	case c == 'x' && signal == 0:
		b.WriteString(strconv.Itoa(r.res.Status))
	case c == 'n' && signal != 0:
		b.WriteString(strconv.Itoa(signal))
	case c == 's' && signal != 0:
		b.WriteString(sigtab.Name(signal))
	case c == 'o' && signal == 0 && r.res.Status == 0:
		b.WriteString("ok")
	}
}

// resource writes the resource of the letter c to b.
func (r *report) resource(b *strings.Builder, c byte) {
	u := &r.usage
	num := func(n int64) {
		b.WriteString(strconv.FormatInt(n, 10))
	}
	// ticks is the time on the processor in ticks of 100 a second. GNU
	// time divides the integrals of the sizes by it, after it turns pages
	// into kilobytes, and gives 0 when it is 0.
	ticks := int64((u.User + u.System) / (10 * time.Millisecond))
	avg := func(pages ...int64) {
		var n int64
		if ticks != 0 {
			for _, p := range pages {
				n += r.kilobytes(p) / ticks
			}
		}
		num(n)
	}
	switch c {
	case '%':
		b.WriteByte('%')
	case 'C':
		b.WriteString(strings.Join(r.argv, " "))
	case 'D':
		avg(u.IDRSS, u.ISRSS)
	case 'E':
		b.WriteString(clock(r.elapsed))
	case 'F':
		num(u.MajFlt)
	case 'I':
		num(u.InBlock)
	case 'K':
		avg(u.IXRSS + u.IDRSS + u.ISRSS)
	case 'M':
		num(u.MaxRSS)
	case 'O':
		num(u.OutBlock)
	case 'P':
		ms := r.elapsed.Milliseconds()
		if ms <= 0 {
			b.WriteString("?%")
			break
		}
		num((u.User + u.System).Milliseconds() * 100 / ms)
		b.WriteByte('%')
	case 'R':
		num(u.MinFlt)
	case 'S':
		b.WriteString(seconds(u.System))
	case 'U':
		b.WriteString(seconds(u.User))
	case 'W':
		num(u.NSwap)
	case 'X':
		avg(u.IXRSS)
	case 'Z':
		num(int64(r.pageSize))
	case 'c':
		num(u.NIVCSw)
	case 'e':
		b.WriteString(seconds(r.elapsed))
	case 'k':
		num(u.NSignals)
	case 'p':
		avg(u.ISRSS)
	case 'r':
		num(u.MsgRcv)
	case 's':
		num(u.MsgSnd)
	case 't':
		avg(u.IDRSS)
	case 'w':
		num(u.NVCSw)
	case 'x':
		if r.res.Signal != 0 {
			num(0)
		} else {
			num(int64(r.res.Status))
		}
	default:
		b.WriteByte('?')
		b.WriteByte(c)
	}
}

// kilobytes returns the size of pages pages in kilobytes.
func (r *report) kilobytes(pages int64) int64 {
	ps := int64(r.pageSize)
	if ps <= 0 {
		return 0
	}
	if pages > math.MaxInt64/ps {
		return pages / 1024 * ps
	}
	return pages * ps / 1024
}

// seconds returns d in seconds with two decimals, cut and not rounded.
func seconds(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	cs := int64(d / (10 * time.Millisecond))
	return fmt.Sprintf("%d.%02d", cs/100, cs%100)
}

// clock returns d as [h:]mm:ss or m:ss.cc, as %E shows it.
func clock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	cs := int64(d / (10 * time.Millisecond))
	s := cs / 100
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d.%02d", s/60, s%60, cs%100)
}
