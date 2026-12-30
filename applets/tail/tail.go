// Package tail is the applet tail, which follows tail of GNU coreutils
// (D47, D51). It writes the last part of each file, or each file from a
// line or a byte on, and with -f it follows the files as they grow.
package tail

import (
	"bufio"
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/ox"
)

// Tail is the applet tail.
var Tail = &applet.Command{Name: "tail", Run: run}

// The ways to follow a file.
const (
	followNone = iota
	followDescriptor
	followName
)

// options holds what the flags of tail ask for.
type options struct {
	// bytes is true when tail counts bytes, and false for lines.
	bytes bool
	// count is the number of lines or bytes.
	count uint64
	// fromStart is true for +NUM: tail writes from line or byte count on.
	fromStart bool
	// headers is 1 to always write the name of each file, -1 to never
	// write it, and 0 to write it when there is more than one file.
	headers int
	// eol ends a line: '\n', or 0 for -z.
	eol byte

	// follow is how tail follows the files, from the constants above.
	follow int
	// retry keeps trying to open a file that cannot be opened.
	retry bool
	// sleep is the time between two checks of the files.
	sleep time.Duration
	// pid is the process whose end ends tail -f, or 0.
	pid int
	// pidSet is true when --pid was given.
	pidSet bool
	// maxUnchanged is the number of checks of a file that did not change
	// before tail -F opens its name again.
	maxUnchanged uint64
	// debug writes what tail does to follow.
	debug bool
	// pipe is ---presume-input-pipe.
	pipe bool
}

// flags is how tail walks its arguments, for [oldopt.Digit].
var flags = oldopt.Flags{
	Short:    "cfFnqsvz",
	ShortArg: "cns",
	LongArg:  []string{"bytes", "lines", "max-unchanged-stats", "pid", "sleep-interval"},
}

// run runs tail.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{count: 10, eol: '\n', sleep: time.Second, maxUnchanged: 5}
	args := old(presume(inv.Args, &o), &o, oldopt.Plus(inv))
	f := flags
	_, f.Posix = inv.Env.Lookup("POSIXLY_CORRECT")
	if c, ok := oldopt.Digit(args[1:], f); ok {
		inv.Errorf("option used in invalid context -- %c", c)
		return applet.Exit(1)
	}
	fail := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1}
	}
	count := func(isBytes bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			o.bytes = isBytes
			if err := o.setCount(s); err != nil {
				what := "lines"
				if isBytes {
					what = "bytes"
				}
				return fail("invalid number of %s: %s", what, inv.Quote(s))
			}
			return nil
		}
	}
	follow := func(_ *ox.Context, s string) error {
		if s == "" && !argmatch.HasValue(args[1:], "follow") {
			o.follow = followDescriptor
			return nil
		}
		words := []string{"descriptor", "name"}
		i := argmatch.Match(s, words, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--follow", s, i, words, nil)
		}
		o.follow = followDescriptor + i
		return nil
	}
	sleep := func(_ *ox.Context, s string) error {
		d, ok := seconds(inv.Numbers().Either(s))
		if !ok {
			return fail("invalid number of seconds: %s", inv.Quote(s))
		}
		o.sleep = d
		return nil
	}
	pid := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case errors.Is(err, num.ErrOverflow) || err == nil && v > math.MaxInt32:
			return fail("invalid PID: %s: Value too large for defined data type", inv.Quote(s))
		case err != nil:
			return fail("invalid PID: %s", inv.Quote(s))
		}
		o.pid, o.pidSet = int(v), true
		return nil
	}
	unchanged := func(_ *ox.Context, s string) error {
		v, err := num.Parse(s, "")
		switch {
		case strings.HasPrefix(strings.TrimLeft(s, " \t\n\v\f\r"), "-"):
			return fail("invalid maximum number of unchanged stats between opens: %s: Numerical result out of range", inv.Quote(s))
		case errors.Is(err, num.ErrOverflow):
			v = math.MaxUint64
		case err != nil:
			return fail("invalid maximum number of unchanged stats between opens: %s", inv.Quote(s))
		}
		o.maxUnchanged = v
		return nil
	}
	sub := *inv
	sub.Args = args
	files, res, ok := sub.Parse(applet.Spec{
		Usage:    "write the last part of each file to the standard output",
		Operands: "[FILE]...",
		LongOptions: []string{"bytes", "follow", "lines", "max-unchanged-stats", "pid",
			"quiet", "retry", "silent", "sleep-interval", "verbose",
			"zero-terminated", "debug", "help", "version"},
		Flags: ox.Flags().
			Var("bytes", "write the last NUM bytes, or with +NUM, the bytes from byte NUM on", ox.HookT,
				ox.Default(count(true)), ox.Short("c"), ox.Spec("[+]NUM")).
			Hook("debug", "say how tail follows the files", func(*ox.Context) { o.debug = true }).
			Var("follow", "write the data that the files get as they grow, by descriptor or by name", ox.HookT,
				ox.Default(follow), ox.Short("f"), ox.OptionalValue("{name|descriptor}")).
			Hook("F", "same as --follow=name --retry", func(*ox.Context) { o.follow, o.retry = followName, true },
				ox.Short("F"), ox.ShortOnly()).
			Var("lines", "write the last NUM lines, or with +NUM, the lines from line NUM on", ox.HookT,
				ox.Default(count(false)), ox.Short("n"), ox.Spec("[+]NUM")).
			Var("max-unchanged-stats", "with --follow=name, open a file again after N checks that saw no change", ox.HookT,
				ox.Default(unchanged), ox.Spec("N")).
			Var("pid", "with -f, end after the process PID ends", ox.HookT, ox.Default(pid), ox.Spec("PID")).
			Hook("quiet", "never write the names of the files", func(*ox.Context) { o.headers = -1 },
				ox.Short("q"), ox.Aliases("silent")).
			Hook("retry", "keep trying to open a file that cannot be opened", func(*ox.Context) { o.retry = true }).
			Var("sleep-interval", "with -f, wait N seconds between two checks", ox.HookT,
				ox.Default(sleep), ox.Short("s"), ox.Spec("N")).
			Hook("verbose", "always write the names of the files", func(*ox.Context) { o.headers = 1 },
				ox.Short("v")).
			Hook("zero-terminated", "end lines with NUL, not newline", func(*ox.Context) { o.eol = 0 },
				ox.Short("z")),
	})
	if !ok {
		return res
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	if o.headers == 0 && len(files) > 1 {
		o.headers = 1
	}
	if o.retry && o.follow == followNone {
		inv.Errorf("warning: --retry ignored; --retry is useful only when following")
	}
	if o.pidSet && o.follow == followNone {
		inv.Errorf("warning: PID ignored; --pid=PID is useful only when following")
	}
	if o.retry && o.follow == followDescriptor {
		inv.Errorf("warning: --retry only effective for the initial open")
	}
	if o.follow == followName && slices.Contains(files, "-") {
		inv.Errorf("cannot follow %s by name", inv.QuoteAlways("-"))
		return applet.Exit(1)
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	t := &tailer{inv: inv, o: &o, out: out, first: true}
	status := t.files(ctx, files)
	if status < 0 {
		return t.result
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(status)
}

// setCount reads the count s of -c or -n, with an optional leading '+' or
// '-'. A count too large for 64 bits counts everything.
func (o *options) setCount(s string) error {
	o.fromStart = false
	switch {
	case strings.HasPrefix(s, "+"):
		o.fromStart = true
		s = s[1:]
	case strings.HasPrefix(s, "-"):
		s = s[1:]
	}
	v, err := num.Parse(s, num.Size)
	switch {
	case errors.Is(err, num.ErrOverflow):
		v = math.MaxUint64
	case err != nil:
		return err
	}
	o.count = v
	return nil
}

// seconds reads the interval s of -s, as strtod reads it in the C locale,
// and refuses a value below 0 or not a number.
func seconds(s string) (time.Duration, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" || strings.ContainsAny(t, "_") {
		return 0, false
	}
	if l := strings.ToLower(t); (strings.HasPrefix(l, "0x") || strings.HasPrefix(l, "+0x")) && !strings.Contains(l, "p") {
		t += "p0"
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		var ne *strconv.NumError
		if !errors.As(err, &ne) || ne.Err != strconv.ErrRange {
			return 0, false
		}
	}
	if f < 0 || f != f {
		return 0, false
	}
	if f*float64(time.Second) >= math.MaxInt64 {
		return time.Duration(math.MaxInt64), true
	}
	return time.Duration(f * float64(time.Second)), true
}

// old reads the old form [-+][NUM][bcl][f] in the first argument, where
// GNU tail takes it: when it is the only argument, when one operand
// follows it, or when -- and one operand follow it. It takes the form
// that starts with + only when plus is true, as the release of POSIX in
// _POSIX2_VERSION says. It returns the arguments without it.
func old(args []string, o *options, plus bool) []string {
	switch {
	case len(args) == 2:
	case len(args) == 3 && (args[2] == "-" || !strings.HasPrefix(args[2], "-")):
	case len(args) == 4 && args[2] == "--":
	default:
		return args
	}
	a := args[1]
	if len(a) < 2 && a != "+" || a[0] != '-' && a[0] != '+' || a[0] == '+' && !plus {
		return args
	}
	i := 1
	for i < len(a) && '0' <= a[i] && a[i] <= '9' {
		i++
	}
	digits := a[1:i]
	unit, unitSet := byte('l'), false
	if i < len(a) && strings.IndexByte("bcl", a[i]) >= 0 {
		unit, unitSet = a[i], true
		i++
	}
	follow := false
	if i < len(a) && a[i] == 'f' {
		follow = true
		i++
	}
	if i != len(a) {
		return args
	}
	// -c and -f are flags of getopt, not the old form.
	if a[0] == '-' && digits == "" && (unit == 'c' || !unitSet && follow) {
		return args
	}
	if digits == "" {
		digits = "10"
	}
	v, err := num.Parse(digits, "")
	if err != nil {
		v = math.MaxUint64
	}
	if unit == 'b' {
		if v > math.MaxUint64/512 {
			v = math.MaxUint64
		} else {
			v *= 512
		}
	}
	o.count = v
	o.bytes = unit != 'l'
	o.fromStart = a[0] == '+'
	if follow {
		o.follow = followDescriptor
	}
	return append([]string{args[0]}, args[2:]...)
}

// presume removes ---presume-input-pipe, or an abbreviation of it, from
// args, and sets o.pipe. GNU tail has it as a hidden long flag whose name
// starts with a dash.
func presume(args []string, o *options) []string {
	out := args[:1:1]
	for i, a := range args[1:] {
		if a == "--" {
			return append(out, args[i+1:]...)
		}
		if len(a) >= 4 && strings.HasPrefix("---presume-input-pipe", a) {
			o.pipe = true
			continue
		}
		out = append(out, a)
	}
	return out
}
