// Package tput is the applet tput, which follows tput of ncurses 6.6 (D47, D51,
// W325). It prints capabilities of the terminfo entry of the terminal, and
// clears, starts or resets the terminal. The package follows progs/tput.c and
// ncurses/tinfo/lib_tparm.c of ncurses, whose license is in LICENSE.ncurses.
package tput

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/ttyset"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Tput is the applet tput.
var Tput = &applet.Command{Name: "tput", Run: run}

// The statuses of tput. 0 is success, and 1 is a flag that is off or a string
// that the entry lacks.
const (
	statusAbsent     = 1
	statusUsage      = 2
	statusTerminal   = 3
	statusCapability = 4
)

// maxLine is the longest line that -S reads at once, as in ncurses, which reads
// the rest of a longer line as a line of its own.
const maxLine = 8191

// writer is one run of tput.
type writer struct {
	inv *applet.Invocation
	tty *ttyset.Terminal
	ti  *terminfo.Terminfo
	out *bufio.Writer
	// verbose writes warnings about the parameters, and keep keeps the
	// scrollback.
	verbose, keep bool
	vars          variables
	// end holds the result of a command that ends the run at once.
	end *applet.Result
}

// run runs tput.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var lines, given bool
	w := &writer{inv: inv, out: bufio.NewWriter(inv.Stdout)}
	name := tinfo.Term(inv)
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "print a capability of the terminal, or clear, start or reset it",
		Operands:     "init | reset | clear | longname | CAPABILITY [PARAMETER]...",
		VersionShort: "V",
		Status:       statusUsage,
		Flags: ox.Flags().
			Bool("stdin", "read the commands from the standard input, one or more on each line", ox.Short("S"), ox.ShortOnly(), ox.Bind(&lines)).
			Var("term", "use the terminal TYPE, not $TERM, and ignore LINES and COLUMNS", ox.HookT, ox.Short("T"), ox.ShortOnly(), ox.Spec("TYPE"), ox.Default(func(_ *ox.Context, s string) error {
				name, given = s, true
				return nil
			})).
			Bool("verbose", "warn about parameters that are missing or too many", ox.Short("v"), ox.ShortOnly(), ox.Bind(&w.verbose)).
			Bool("keep", "keep the scrollback when tput clears the screen", ox.Short("x"), ox.ShortOnly(), ox.Bind(&w.keep)),
	})
	if !ok {
		return res
	}
	if name == "" {
		inv.Errorf("No value for $TERM and no -T specified")
		return applet.Exit(statusUsage)
	}
	need := len(operands) > 0 && (operands[0] == "init" || operands[0] == "reset")
	tty, closer, err := ttyset.Open(inv, need)
	if err != nil {
		return w.noTerminal(err)
	}
	defer closer()
	size := tty.Size()
	size.NoEnv = given
	// A terminal that prints on paper is an error of Setup, and still has its
	// capabilities.
	ti, _ := tinfo.Setup(inv, name, size)
	if ti == nil {
		inv.Errorf("unknown terminal \"%s\"", tinfo.Printable(name))
		return applet.Exit(statusTerminal)
	}
	w.tty, w.ti = tty, ti
	switch {
	case lines:
		res = w.lines(ctx)
	case len(operands) == 0:
		return inv.Usage(statusUsage, "")
	default:
		status := 0
		for len(operands) > 0 && status == 0 && w.end == nil {
			var used int
			status, used = w.command(ctx, operands)
			operands = operands[min(used, len(operands)):]
		}
		res = applet.Exit(status)
	}
	if w.end != nil {
		res = *w.end
	}
	if err := w.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return res
}

// noTerminal reports the error err of a command that needs a terminal.
func (w *writer) noTerminal(err error) applet.Result {
	w.inv.Errorf("terminal attributes: %s", applet.ErrorText(err))
	_, _ = io.WriteString(w.inv.Stderr, "\n")
	return applet.Exit(ttyset.Status(err))
}

// lines runs the commands of the standard input. The status is 0, or more than 4
// when a command failed.
func (w *writer) lines(ctx context.Context) applet.Result {
	in := bufio.NewReaderSize(w.inv.Stdin, maxLine)
	status := 0
	for ctx.Err() == nil {
		line, err := in.ReadSlice('\n')
		// A byte 0 ends a line in C.
		text, _, _ := strings.Cut(string(line), "\x00")
		words := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r >= '\t' && r <= '\r' })
		for len(words) > 0 {
			code, used := w.command(ctx, words)
			if w.end != nil {
				return *w.end
			}
			if code != 0 {
				if status == 0 {
					status = 4
				}
				status++
			}
			words = words[min(used, len(words)):]
		}
		if in.Buffered() == 0 {
			_ = w.out.Flush() // for a person or a program that waits for it
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			break
		}
	}
	return applet.Exit(status & 0xff)
}

// stop ends the run with the status status.
func (w *writer) stop(status int) (int, int) {
	res := applet.Exit(status)
	w.end = &res
	return status, 1
}

// command runs the command at the start of args. It returns its status, and the
// number of arguments that it used.
func (w *writer) command(ctx context.Context, args []string) (status, used int) {
	switch name := args[0]; name {
	case "init", "reset":
		return w.start(ctx, name == "reset")
	case "longname":
		_, _ = w.out.WriteString(w.ti.Names[len(w.ti.Names)-1])
		return 0, 1
	case "clear":
		return w.clear(), 1
	default:
		c, ok := find(w.ti, name)
		if !ok {
			if known, isTermcap := fromTermcap(name); isTermcap {
				return w.command(ctx, append([]string{known}, args[1:]...))
			}
		}
		switch {
		case !ok:
			// The commands before this one reach the terminal first.
			if err := w.out.Flush(); err != nil {
				res := w.inv.WriteError(err)
				w.end = &res
				return res.Status, 1
			}
			w.inv.Errorf("unknown terminfo capability '%s'", tinfo.Printable(name))
			return w.stop(statusCapability)
		case c.kind == flag:
			if c.on {
				return 0, 1
			}
			return statusAbsent, 1
		case c.kind == number:
			fmt.Fprintf(w.out, "%d\n", c.num)
			return 0, 1
		case c.str == nil:
			return statusAbsent, 1
		}
		s, used, warning := expand(w.ti, name, c, args[1:], &w.vars)
		if warning != "" && w.verbose {
			w.inv.Errorf("%s parameters for \"%s\"", warning, tinfo.Printable(name))
		}
		_ = tinfo.Putp(w.out, w.ti, s, w.tty.Baud())
		return 0, 1 + used
	}
}

// put writes the string s, which changes lines lines of the screen.
func (w *writer) put(s string, lines int) {
	_ = tinfo.Puts(w.out, w.ti, s, lines, w.tty.Baud())
}

// clear clears the screen, and the scrollback unless keep is true. It returns
// the status.
func (w *writer) clear() int {
	lines := max(w.ti.Nums[terminfo.Lines], 1)
	wipe := w.ti.Strings[terminfo.ClearScreen]
	if wipe != nil {
		w.put(string(wipe), lines)
	}
	if !w.keep {
		w.put(tinfo.Ext(w.ti, "E3"), lines)
	}
	if wipe == nil {
		return statusUsage
	}
	return 0
}

// start starts the terminal, or resets it when reset is true.
func (w *writer) start(ctx context.Context, reset bool) (status, used int) {
	if !w.tty.Found() {
		// The first command opened no terminal, because it needs none.
		tty, closer, err := ttyset.Open(w.inv, true)
		if err != nil {
			res := w.noTerminal(err)
			w.end = &res
			return res.Status, 1
		}
		defer closer()
		w.tty = tty
	}
	first := w.tty.Mode
	old, mode := first, first
	if reset {
		mode = w.tty.Sane(mode)
		_ = w.tty.Set(mode)
	}
	w.tty.SetSize(w.ti)
	mode = ttyset.Convert(ttyset.SetChars(mode, w.ti, ttyset.NoChars), w.ti)
	old, _, err := w.tty.Start(ctx, &ttyset.Starter{Info: w.ti, Out: w.out, Reset: reset}, old)
	if err != nil {
		_ = w.tty.Set(first)
		var file *ttyset.FileError
		if !errors.As(err, &file) {
			res := w.inv.WriteError(err)
			w.end = &res
			return res.Status, 1
		}
		w.inv.Errorf("%s", file)
		_, _ = w.out.WriteString("\n")
		return w.stop(ttyset.Status(file.Err))
	}
	if mode != old {
		_ = w.tty.Set(mode)
	}
	return 0, 1
}
