// Package bc is the applet bc, a calculator with numbers of any length and
// a language of its own. It follows GNU bc 1.08.2 (D47, D51).
//
// The code comes from the specification of POSIX, the manual of GNU bc and
// the answers of the program, and not from the code of a bc. grammar.y
// holds the grammar. The parser emits the code of a small machine, and
// runs each block of statements when its last line ends. The arithmetic
// is on math/big: num.go holds the operations and their digits, big.go
// splits the long ones so that Ctrl-C can stop them, text.go reads and
// writes numbers, and math.go has the functions of -l.
package bc

import (
	"bufio"
	"context"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

//go:generate go run golang.org/x/tools/cmd/goyacc -l -v "" -o grammar.go grammar.y

// Bc is the applet bc.
var Bc = &applet.Command{Name: "bc", Run: run}

// options holds the flags of bc.
type options struct {
	interactive, library, quiet, standard, warn bool
}

// spec returns the command line of bc.
func (o *options) spec() applet.Spec {
	return applet.Spec{
		Usage:    "calculate with numbers of any length, from the statements in each FILE and then in the standard input",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Bool("interactive", "print the version first, as on a terminal", ox.Short("i"), ox.Bind(&o.interactive)).
			Bool("mathlib", "define s, c, a, l, e and j, and set scale to 20", ox.Short("l"), ox.Bind(&o.library)).
			Bool("quiet", "do not print the version at the start", ox.Short("q"), ox.Bind(&o.quiet)).
			Bool("standard", "refuse each construct that POSIX does not have", ox.Short("s"), ox.Bind(&o.standard)).
			Bool("warn", "warn about each construct that POSIX does not have", ox.Short("w"), ox.Bind(&o.warn)),
		HelpShort:    "h",
		VersionShort: "v",
	}
}

// run runs bc.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	var files []string
	// The arguments in BC_ENV_ARGS come first. GNU bc reads them on their
	// own, with the name of the variable in place of that of the program.
	if words := strings.Fields(inv.Env.Get("BC_ENV_ARGS")); len(words) > 0 {
		env := *inv
		env.Args = append([]string{"BC_ENV_ARGS"}, words...)
		operands, res, ok := env.Parse(o.spec())
		if !ok {
			return res
		}
		files = operands
	}
	args := o
	operands, res, ok := inv.Parse(args.spec())
	if !ok {
		return res
	}
	o.interactive = o.interactive || args.interactive
	o.library = o.library || args.library
	o.quiet = o.quiet || args.quiet
	o.standard = o.standard || args.standard
	o.warn = o.warn || args.warn
	files = append(files, operands...)

	md := modeExtended
	if _, posix := inv.Env.Lookup("POSIXLY_CORRECT"); posix || o.standard {
		md = modeStandard
	} else if o.warn {
		md = modeWarn
	}
	if !o.quiet && (o.interactive || inv.IsTerminal(0) && inv.IsTerminal(1)) {
		inv.WriteVersion()
	}
	out := &writer{w: bufio.NewWriterSize(inv.Stdout, 32*1024), stderr: inv.Stderr, width: lineLength(inv)}
	src := newSource(inv, files, out.flush)
	defer src.close()
	stop := func() bool { return out.err != nil || ctx.Err() != nil }
	m := newMachine(out, src.stdin, stop)
	m.mode = md
	m.seed = func() uint64 { return uint64(inv.Now().UnixNano()) }
	p := newParser(src, m, md)
	if o.library {
		m.scale = 20
		p.library()
	}
	yyParse(p)
	if ctx.Err() == nil {
		out.flush()
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case out.err != nil:
		return inv.WriteError(out.err)
	case src.bad:
		out.message("File " + src.missing + " is unavailable.\n")
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// lineLength returns the length of a line of the output, from
// BC_LINE_LENGTH: 70 when it is not set or too small, and 0 for no limit.
func lineLength(inv *applet.Invocation) int {
	const normal = 70
	s, set := inv.Env.Lookup("BC_LINE_LENGTH")
	if !set {
		return normal
	}
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	end := 0
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || end == 0 && (s[0] == '-' || s[0] == '+')) {
		end++
	}
	// GNU bc reads the number with atoi. A text that is not a number gives
	// 0, and the C library of Linux keeps 32 bits of a long one.
	v, _ := strconv.ParseInt(s[:end], 10, 64)
	n := int(int32(v))
	if n != 0 && n < 3 {
		return normal
	}
	return n
}
