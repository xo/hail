// Package xargs is the applet xargs, which follows xargs of GNU findutils
// (D47, D51).
//
// xargs reads items from the standard input, or from the file of -a, and
// runs a program with them as arguments, through the runner of the
// invocation (D48). The program is echo when no operand names one.
package xargs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
)

// Xargs is the applet xargs.
var Xargs = &applet.Command{Name: "xargs", Run: run}

// The statuses of xargs.
const (
	statusFail     = 1
	statusChild    = 123
	statusChild255 = 124
	statusSignal   = 125
	statusCannot   = 126
	statusNotFound = 127
)

// defaultChars is the size of the command line that xargs uses when -s
// does not give one, as GNU xargs uses it.
const defaultChars = 128 * 1024

// argMax is the most bytes of arguments and environment that a program
// takes, as sysconf(_SC_ARG_MAX) gives it on Linux with the default stack
// of 8 MiB. headroom is the part of it that GNU xargs leaves free.
const (
	argMax   = 2 * 1024 * 1024
	headroom = 2048
)

// limits are the sizes of the command line that xargs works with, as
// --show-limits writes them.
type limits struct {
	// env is the size of the environment, with a NUL after each variable.
	env int
	// posix is the most that -s takes, and usable is the most that a
	// command can use, after the environment.
	posix, usable int
}

// newLimits returns the limits for the environment env.
func newLimits(env applet.Environ) limits {
	var l limits
	for _, kv := range env {
		l.env += len(kv) + 1
	}
	// GNU xargs takes the environment off twice.
	l.posix = argMax - headroom - l.env
	l.usable = l.posix - l.env
	return l
}

// options holds the flags of xargs.
type options struct {
	argFile    string
	argFileSet bool
	delim      int // -1 for items split by blanks and quotes
	eof        string
	replace    string
	hasReplace bool
	maxLines   int
	maxArgs    int
	maxChars   int
	maxProcs   int
	interact   bool
	openTTY    bool
	noRunEmpty bool
	verbose    bool
	exit       bool
	slotVar    string
	// charsSet is true when -s gives maxChars, and showLimits is true for
	// --show-limits.
	charsSet   bool
	showLimits bool
}

// run runs xargs.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{delim: -1, maxChars: defaultChars, maxProcs: 1}
	lim := newLimits(inv.Env)
	operands, res, ok := parseFlags(inv, o, lim)
	if !ok {
		return res
	}
	if !o.charsSet {
		o.maxChars = min(defaultChars, lim.usable)
	}
	if o.showLimits {
		showLimits(inv, o, lim, operands)
	}
	in := inv.Stdin
	if o.argFileSet && o.argFile != "-" {
		f, err := inv.Open(o.argFile)
		if err != nil {
			inv.Errorf("Cannot open input file %s: %s", inv.Quote(o.argFile), applet.ErrorText(err))
			return applet.Exit(statusFail)
		}
		defer f.Close()
		in = f
	}
	if len(operands) == 0 {
		operands = []string{"echo"}
	}
	size := 0
	for _, a := range operands {
		size += len(a) + 1
	}
	if o.charsSet && size > o.maxChars {
		inv.Errorf("cannot fit single argument within argument list size limit")
		return applet.Exit(statusFail)
	}
	if o.delim >= 0 && o.eof != "" {
		_, _ = io.WriteString(inv.Stderr, inv.Name()+": warning: the -E option has no effect if -0 or -d is used.\n\n")
		o.eof = ""
	}
	x := &xargs{ctx: ctx, inv: inv, o: o, base: operands, slots: make([]bool, max(o.maxProcs, 1))}
	if o.maxProcs == 0 {
		x.slots = nil
	}
	r := &reader{r: bufio.NewReader(in), o: o}
	status := x.loop(r)
	x.wait()
	if status != 0 {
		return applet.Exit(status)
	}
	return applet.Exit(x.status)
}

// parseFlags reads the flags of xargs.
func parseFlags(inv *applet.Invocation, o *options, lim limits) ([]string, applet.Result, bool) {
	usage := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: statusFail, Usage: true}
	}
	num := func(flag string, min int, dst *int) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
			if errors.Is(err, strconv.ErrRange) {
				// The number is the nearest one that fits.
				err = nil
			}
			if err != nil {
				return usage("invalid number %s for -%s option", strconv.Quote(s), flag)
			}
			if n < int64(min) {
				if flag == "s" {
					inv.Errorf("value %s for -%s option should be >= %d", s, flag, min)
					return &applet.Stop{Status: statusFail}
				}
				return usage("value %s for -%s option should be >= %d", s, flag, min)
			}
			*dst = int(min64(n, 1<<31-1))
			return nil
		}
	}
	// mode records the last of -L, -n and -I, which exclude each other.
	mode := ""
	setMode := func(m string) {
		names := map[string]string{"L": "-L", "l": "--max-lines", "n": "--max-args", "I": "--replace/-I/-i"}
		switch {
		case mode == "", mode == m:
		case m == "n" && mode == "I":
			if o.maxArgs == 1 {
				// -n 1 agrees with -I.
				o.maxArgs = 0
				return
			}
			inv.Errorf("warning: options --replace and --max-args/-n are mutually exclusive, ignoring previous --replace value")
			o.hasReplace, o.maxLines = false, 0
		case m == "n":
			inv.Errorf("warning: options --max-lines and --max-args/-n are mutually exclusive, ignoring previous --max-lines value")
			o.maxLines = 0
		case m == "I":
			inv.Errorf("warning: options %s and --replace/-I/-i are mutually exclusive, ignoring previous %s value", names[mode], names[mode])
			o.maxArgs, o.maxLines = 0, 0
		default:
			names["I"] = "--replace"
			inv.Errorf("warning: options %s and %s are mutually exclusive, ignoring previous %s value", names[mode], names[m], names[mode])
			o.maxArgs, o.hasReplace = 0, false
		}
		mode = m
	}
	lines := func(flag string, optional bool) func(*ox.Context, string) error {
		return func(c *ox.Context, s string) error {
			n := 1
			if s != "" || !optional {
				if err := num(flag, 1, &n)(c, s); err != nil {
					return err
				}
			}
			setMode(flag)
			o.maxLines = n
			return nil
		}
	}
	replace := func(_ *ox.Context, s string) error {
		if s == "" {
			s = "{}"
		}
		setMode("I")
		o.replace, o.hasReplace, o.maxLines = s, true, 1
		return nil
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with arguments read from the standard input",
		Operands:      "[COMMAND [INITIAL-ARGS]...]",
		StopAtOperand: true,
		Flags: ox.Flags().
			Hook("null", "read items split by NUL, with no quotes or backslashes", func(*ox.Context) error { o.delim = 0; return nil }, ox.Short("0")).
			String("arg-file", "read the items from FILE, and keep the standard input for the program", ox.Short("a"), ox.Spec("FILE"), ox.BindSet(&o.argFile, &o.argFileSet)).
			Var("delimiter", "read items split by the character CHARACTER", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
				d, msg := delimiter(s)
				if msg != "" {
					inv.Errorf("%s", msg)
					return &applet.Stop{Status: statusFail}
				}
				o.delim = d
				return nil
			}), ox.Short("d"), ox.Spec("CHARACTER")).
			String("E", "stop at the item END", ox.Short("E"), ox.ShortOnly(), ox.Spec("END"), ox.Bind(&o.eof)).
			Hook("eof", "same as -E END, or with no END, no end item", func(_ *ox.Context, s string) error { o.eof = s; return nil }, ox.Short("e"), ox.OptionalValue("END")).
			Var("I", "replace R in the initial arguments with each line", ox.HookT, ox.Default(replace), ox.Short("I"), ox.ShortOnly(), ox.Spec("R")).
			Hook("replace", "same as -I R, with {} when R is not given", replace, ox.Short("i"), ox.OptionalValue("R")).
			Var("L", "use at most MAX-LINES lines of input for each command", ox.HookT, ox.Default(lines("L", false)), ox.Short("L"), ox.ShortOnly(), ox.Spec("MAX-LINES")).
			Hook("max-lines", "same as -L, with 1 when MAX-LINES is not given", lines("l", true), ox.Short("l"), ox.OptionalValue("MAX-LINES")).
			Var("max-args", "use at most MAX-ARGS arguments for each command", ox.HookT, ox.Default(func(c *ox.Context, s string) error {
				if err := num("n", 1, &o.maxArgs)(c, s); err != nil {
					return err
				}
				setMode("n")
				return nil
			}), ox.Short("n"), ox.Spec("MAX-ARGS")).
			Bool("open-tty", "give the program the terminal as its standard input", ox.Short("o"), ox.Bind(&o.openTTY)).
			Bool("interactive", "ask before each command", ox.Short("p"), ox.Bind(&o.interact)).
			Var("max-procs", "run up to MAX-PROCS commands at a time, with 0 for no limit", ox.HookT, ox.Default(num("P", 0, &o.maxProcs)), ox.Short("P"), ox.Spec("MAX-PROCS")).
			String("process-slot-var", "set the variable VAR in each program to the number of its slot", ox.Spec("VAR"), ox.Bind(&o.slotVar)).
			Bool("no-run-if-empty", "run no command when there is no item", ox.Short("r"), ox.Bind(&o.noRunEmpty)).
			Var("max-chars", "use at most MAX-CHARS characters on each command line", ox.HookT, ox.Default(func(c *ox.Context, s string) error {
				o.charsSet = true
				err := num("s", 1, &o.maxChars)(c, s)
				var stop *applet.Stop
				if errors.As(err, &stop) && !stop.Usage {
					// GNU xargs warns, and goes on with a size that holds
					// no argument.
					o.maxChars = 0
					return nil
				}
				if err == nil && o.maxChars > lim.posix {
					inv.Errorf("value %s for -s option should be <= %d", s, lim.posix)
					o.maxChars = lim.posix
				}
				return err
			}), ox.Short("s"), ox.Spec("MAX-CHARS")).
			Bool("show-limits", "write the limits of the size of the command line", ox.Bind(&o.showLimits)).
			Bool("verbose", "write each command to the standard error before it runs", ox.Short("t"), ox.Bind(&o.verbose)).
			Bool("exit", "stop when a command line is too long", ox.Short("x"), ox.Bind(&o.exit)),
	})
	return operands, res, ok
}

// showLimits writes the limits of --show-limits to the standard error.
func showLimits(inv *applet.Invocation, o *options, lim limits, operands []string) {
	buf := max(o.maxChars, 1)
	fmt.Fprintf(inv.Stderr, "Your environment variables take up %d bytes\n", lim.env)
	fmt.Fprintf(inv.Stderr, "POSIX upper limit on argument length (this system): %d\n", lim.posix)
	fmt.Fprintf(inv.Stderr, "POSIX smallest allowable upper limit on argument length (all systems): %d\n", 4096)
	fmt.Fprintf(inv.Stderr, "Maximum length of command we could actually use: %d\n", lim.usable)
	fmt.Fprintf(inv.Stderr, "Size of command buffer we are actually using: %d\n", buf)
	fmt.Fprintf(inv.Stderr, "Maximum parallelism (--max-procs must be no greater): %d\n", 1<<31-1)
	if !inv.IsTerminal(0) {
		return
	}
	fmt.Fprintf(inv.Stderr, "\nExecution of xargs will continue now, and it will try to read its input and run commands; if this is not what you wanted to happen, please type the end-of-file keystroke.\n")
	if !o.noRunEmpty {
		name := "echo"
		if len(operands) > 0 {
			name = operands[0]
		}
		fmt.Fprintf(inv.Stderr, "Warning: %s will be run at least once.  If you do not want that to happen, then press the interrupt keystroke.\n", name)
	}
}

// min64 returns the smaller of a and b.
func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// delimiter reads the argument of -d: one character, or an escape such as
// \n, \t, \x41 or \012. It returns the message for a bad one.
func delimiter(s string) (int, string) {
	if len(s) == 1 {
		return int(s[0]), ""
	}
	if len(s) < 2 || s[0] != '\\' {
		return 0, "Invalid input delimiter specification " + s + ": the delimiter must be either a single character or an escape sequence starting with \\."
	}
	if i := strings.IndexByte(`abfnrtv\`, s[1]); i >= 0 {
		return int("\a\b\f\n\r\t\v\\"[i]), ""
	}
	bad := "Invalid escape sequence " + s + " in input delimiter specification"
	base, digits, set, most := 8, s[1:], "01234567", "377"
	switch {
	case s[1] == 'x':
		base, digits, set, most = 16, s[2:], "0123456789abcdefABCDEF", "ff"
	case s[1] < '0' || s[1] > '9':
		return 0, bad + "."
	}
	if rest := strings.TrimLeft(digits, set); rest != "" {
		return 0, bad + "; trailing characters " + rest + " not recognised."
	}
	if digits == "" {
		return 0, ""
	}
	n, err := strconv.ParseUint(digits, base, 8)
	if err != nil {
		return 0, bad + "; character values must not exceed " + most + "."
	}
	return int(n), ""
}

// reader reads the items of xargs.
type reader struct {
	r *bufio.Reader
	o *options
	// done is true after the end item, or the end of the input.
	done bool
}

// errQuote is the error of an item with a quote that does not end.
type errQuote struct {
	kind string
}

func (e *errQuote) Error() string {
	return "unmatched " + e.kind + " quote; by default quotes are special to xargs unless you use the -0 option"
}

// next returns the next item, and whether it ends a line of input, as -L
// counts them. ok is false at the end of the input.
func (r *reader) next() (item string, eol bool, ok bool, err error) {
	if r.done {
		return "", false, false, nil
	}
	if r.o.delim >= 0 {
		s, err := r.r.ReadString(byte(r.o.delim))
		if err == io.EOF {
			r.done = true
			if s == "" {
				return "", false, false, nil
			}
			return s, true, true, nil
		}
		if err != nil {
			return "", false, false, err
		}
		return s[:len(s)-1], true, true, nil
	}
	var b strings.Builder
	quote := byte(0)
	started := false
	lastBlank := false
	for {
		c, err := r.r.ReadByte()
		if err == io.EOF {
			r.done = true
			if quote != 0 {
				return "", false, false, quoteError(quote)
			}
			if !started {
				return "", false, false, nil
			}
			return r.end(b.String(), true)
		}
		if err != nil {
			return "", false, false, err
		}
		switch {
		case quote != 0:
			if c == '\n' {
				return "", false, false, quoteError(quote)
			}
			if c == quote {
				quote = 0
				continue
			}
			b.WriteByte(c)
		case c == '\n':
			if started {
				if r.o.hasReplace {
					return r.end(b.String(), true)
				}
				return r.end(b.String(), !lastBlank)
			}
		case (c == ' ' || c == '\t') && (!r.o.hasReplace || !started):
			if started {
				// A blank ends the item, but not the line. A blank at the
				// end of a line joins the line to the next for -L.
				return r.end(b.String(), false)
			}
			lastBlank = true
			continue
		case c == '\'' || c == '"':
			quote, started = c, true
		case c == '\\':
			n, err := r.r.ReadByte()
			if err != nil {
				b.WriteByte(c)
				started = true
				continue
			}
			b.WriteByte(n)
			started = true
		default:
			b.WriteByte(c)
			started = true
		}
		lastBlank = false
	}
}

// end returns the item s, unless it is the end item.
func (r *reader) end(s string, eol bool) (string, bool, bool, error) {
	if r.o.eof != "" && s == r.o.eof {
		r.done = true
		return "", false, false, nil
	}
	return s, eol, true, nil
}

// quoteError returns the error of the quote q that does not end.
func quoteError(q byte) error {
	if q == '\'' {
		return &errQuote{kind: "single"}
	}
	return &errQuote{kind: "double"}
}

// xargs builds and runs the commands.
type xargs struct {
	ctx  context.Context
	inv  *applet.Invocation
	o    *options
	base []string

	mu sync.Mutex
	// status is the status of xargs so far, from the commands.
	status int
	// stop is true after a command that ends xargs.
	stop bool
	// slots are the slots of -P that a command holds.
	slots []bool
	tasks []*applet.Task
	ran   bool
	cond  *sync.Cond
}

// size returns the size of args on a command line, with a NUL after each.
func size(args []string) int {
	n := 0
	for _, a := range args {
		n += len(a) + 1
	}
	return n
}

// loop reads the items and runs the commands. It returns a status that
// ends xargs, or 0.
func (x *xargs) loop(r *reader) int {
	o := x.o
	baseSize := size(x.base)
	var args []string
	argSize, lines := baseSize, 0
	for !x.stopped() {
		if err := x.ctx.Err(); err != nil {
			return statusFail
		}
		item, eol, ok, err := r.next()
		if err != nil {
			var qe *errQuote
			if errors.As(err, &qe) {
				x.inv.Errorf("%s", qe.Error())
			} else {
				x.inv.Errorf("%s", applet.ErrorText(err))
			}
			x.flush(args)
			return statusFail
		}
		if !ok {
			break
		}
		if o.hasReplace {
			argv := make([]string, len(x.base))
			for i, a := range x.base {
				argv[i] = strings.ReplaceAll(a, o.replace, item)
			}
			if !x.runCommand(argv) {
				return 0
			}
			continue
		}
		if baseSize+len(item)+1 > o.maxChars {
			x.flush(args)
			if o.maxChars < baseSize+1 {
				x.inv.Errorf("cannot fit single argument within argument list size limit")
			} else {
				x.inv.Errorf("argument line too long")
			}
			return statusFail
		}
		if argSize+len(item)+1 > o.maxChars {
			if o.exit && (o.maxArgs > 0 || o.maxLines > 0) {
				x.inv.Errorf("argument line too long")
				return statusFail
			}
			if !x.runCommand(append(x.base[:len(x.base):len(x.base)], args...)) {
				return 0
			}
			args, argSize, lines = nil, baseSize, 0
		}
		args = append(args, item)
		argSize += len(item) + 1
		if eol {
			lines++
		}
		if o.maxArgs > 0 && len(args) >= o.maxArgs || o.maxLines > 0 && lines >= o.maxLines {
			if !x.runCommand(append(x.base[:len(x.base):len(x.base)], args...)) {
				return 0
			}
			args, argSize, lines = nil, baseSize, 0
		}
	}
	if x.stopped() {
		return 0
	}
	if len(args) > 0 || !x.ran && !o.noRunEmpty && !o.hasReplace {
		x.runCommand(append(x.base[:len(x.base):len(x.base)], args...))
	}
	return 0
}

// flush runs the command with the items args read before an error.
func (x *xargs) flush(args []string) {
	if len(args) > 0 {
		x.runCommand(append(x.base[:len(x.base):len(x.base)], args...))
	}
}

// stopped reports whether a command ended xargs.
func (x *xargs) stopped() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.stop
}

// runCommand runs argv, at once or in a slot of -P. It returns false when
// xargs must stop.
func (x *xargs) runCommand(argv []string) bool {
	x.ran = true
	inv := x.inv
	if x.o.verbose || x.o.interact {
		var b strings.Builder
		for i, a := range argv {
			if i > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(inv.QuoteFile(a))
		}
		if x.o.interact {
			yes, ok := x.ask(b.String())
			if !ok {
				return false
			}
			if !yes {
				return true
			}
		} else {
			_, _ = io.WriteString(inv.Stderr, b.String()+"\n")
		}
	}
	if x.o.maxProcs == 1 {
		x.exec(argv, 0)
		return !x.stopped()
	}
	slot := x.takeSlot()
	t := applet.Go(func() {
		x.exec(argv, slot)
		x.freeSlot(slot)
	})
	x.mu.Lock()
	x.tasks = append(x.tasks, t)
	x.mu.Unlock()
	return !x.stopped()
}

// ask writes the prompt of -p for the command line cmd, and reads the
// answer from the terminal.
func (x *xargs) ask(cmd string) (yes, ok bool) {
	_, _ = io.WriteString(x.inv.Stderr, cmd)
	tty, err := x.inv.Open("/dev/tty")
	if err != nil {
		x.inv.Errorf("failed to open /dev/tty for reading: %s", applet.ErrorText(err))
		x.mu.Lock()
		x.status, x.stop = statusFail, true
		x.mu.Unlock()
		return false, false
	}
	defer tty.Close()
	_, _ = io.WriteString(x.inv.Stderr, " ?...")
	line, _ := bufio.NewReader(tty).ReadString('\n')
	return strings.HasPrefix(line, "y") || strings.HasPrefix(line, "Y"), true
}

// takeSlot waits for a free slot of -P and takes it.
func (x *xargs) takeSlot() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.cond == nil {
		x.cond = sync.NewCond(&x.mu)
	}
	for {
		if x.slots == nil {
			return 0
		}
		for i, used := range x.slots {
			if !used {
				x.slots[i] = true
				return i
			}
		}
		x.cond.Wait()
	}
}

// freeSlot gives back the slot i.
func (x *xargs) freeSlot(i int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.slots != nil {
		x.slots[i] = false
	}
	if x.cond != nil {
		x.cond.Broadcast()
	}
}

// wait waits for the commands of -P.
func (x *xargs) wait() {
	x.mu.Lock()
	tasks := x.tasks
	x.mu.Unlock()
	for _, t := range tasks {
		_ = t.Wait()
	}
}

// exec runs argv in the slot slot and records its status.
func (x *xargs) exec(argv []string, slot int) {
	inv := x.inv
	child := *inv
	if !x.o.argFileSet || x.o.argFile == "-" {
		// GNU xargs gives the command /dev/null. Without one, as in a file
		// system in memory, it gets an empty input.
		child.Stdin = strings.NewReader("")
		if null, err := openNull(inv); err == nil {
			defer null.Close()
			child.Stdin = null
		}
	}
	if x.o.openTTY {
		if tty, err := inv.Open("/dev/tty"); err == nil {
			defer tty.Close()
			child.Stdin = tty
		}
	}
	if x.o.slotVar != "" {
		env := make(applet.Environ, 0, len(inv.Env)+1)
		for _, kv := range inv.Env {
			if k, _, _ := strings.Cut(kv, "="); k != x.o.slotVar {
				env = append(env, kv)
			}
		}
		child.Env = append(env, x.o.slotVar+"="+strconv.Itoa(slot))
	}
	var res applet.Result
	var err error
	if inv.Runner == nil {
		err = &fs.PathError{Op: "exec", Path: argv[0], Err: errors.ErrUnsupported}
	} else {
		res, err = inv.Runner.Run(x.ctx, &child, argv)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	switch {
	case err != nil:
		inv.Errorf("failed to run command %s: %s", inv.Quote(argv[0]), applet.ErrorText(err))
		x.status, x.stop = statusCannot, true
		if errors.Is(err, fs.ErrNotExist) {
			x.status = statusNotFound
		}
	case res.Signal != 0:
		inv.Errorf("%s: terminated by signal %d", argv[0], int(res.Signal))
		x.status, x.stop = statusSignal, true
	case res.Status == 255:
		inv.Errorf("%s: exited with status 255; aborting", argv[0])
		x.status, x.stop = statusChild255, true
	case res.Status != 0 && x.status == 0:
		x.status = statusChild
	}
}

// openNull opens /dev/null for the command, when the invocation has files.
func openNull(inv *applet.Invocation) (fs.File, error) {
	if inv.FS == nil {
		return nil, fs.ErrNotExist
	}
	return inv.Open("/dev/null")
}
