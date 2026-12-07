// Package reset is the applet reset, which follows reset of ncurses (D47,
// D51). It sets the modes of the terminal to sane values through the part
// Terms of the host, and writes the strings of the terminfo entry of the
// terminal that reset it.
package reset

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Reset is the applet reset.
var Reset = &applet.Command{Name: "reset", Run: run}

// failed is the status of reset when it finds no terminal, as reset of
// ncurses 6.6 exits.
const failed = 10

// options holds what the flags of reset ask for.
type options struct {
	noInit bool
	quiet  bool
	report bool
	// erase, intr and kill are the characters of -e, -i and -k, or -1.
	erase, intr, kill int
}

// run runs reset.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	o := options{erase: -1, intr: -1, kill: -1}
	char := func(p *int) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			*p = controlChar(s)
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "reset the terminal",
		Operands:     "[TERMINAL]",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("control", "set the control characters and the modes, as reset always does", ox.Short("c"), ox.ShortOnly()).
			Var("erase", "set the erase character to CHAR", ox.HookT, ox.Short("e"), ox.ShortOnly(), ox.Spec("CHAR"), ox.Default(char(&o.erase))).
			Bool("no-init", "write no strings that reset the terminal", ox.Short("I"), ox.ShortOnly(), ox.Bind(&o.noInit)).
			Var("intr", "set the interrupt character to CHAR", ox.HookT, ox.Short("i"), ox.ShortOnly(), ox.Spec("CHAR"), ox.Default(char(&o.intr))).
			Var("kill", "set the line kill character to CHAR", ox.HookT, ox.Short("k"), ox.ShortOnly(), ox.Spec("CHAR"), ox.Default(char(&o.kill))).
			Bool("quiet", "write no messages about the characters", ox.Short("Q"), ox.ShortOnly(), ox.Bind(&o.quiet)).
			Bool("report", "write the type of the terminal", ox.Short("r"), ox.ShortOnly(), ox.Bind(&o.report)),
	})
	if !ok {
		return res
	}
	if len(operands) > 1 {
		return inv.Usage(1, "")
	}
	terms := inv.Host.Terms
	f, mode, err := terminal(inv, terms)
	if err != nil {
		inv.Errorf("terminal attributes: %s", applet.ErrorText(err))
		_, _ = inv.Stderr.Write([]byte("\n"))
		return applet.Exit(failed)
	}
	name := ""
	if len(operands) == 1 {
		name = operands[0]
	} else if v, ok := inv.Env.Lookup("TERM"); ok {
		name = v
	}
	ti, err := tinfo.Load(inv, name)
	if err != nil {
		inv.Errorf("unknown terminal type %s", name)
		return applet.Exit(1)
	}
	mode = sane(mode)
	for _, c := range []struct {
		index, value int
	}{{indexErase, o.erase}, {indexIntr, o.intr}, {indexKill, o.kill}} {
		if c.value >= 0 && c.index >= 0 {
			mode.Cc[c.index] = uint8(c.value)
		}
	}
	if err := terms.SetAttr(f, applet.SetDrain, mode); err != nil {
		inv.Errorf("terminal attributes: %s", applet.ErrorText(err))
		return applet.Exit(failed)
	}
	if !o.noInit {
		out := bufio.NewWriter(inv.Stdout)
		for _, s := range initStrings(ti) {
			if _, err := ti.Puts(out, s, 1, 0); err != nil {
				return inv.WriteError(err)
			}
		}
		out.WriteString("\r")
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
	}
	if o.report {
		fmt.Fprintf(inv.Stderr, "Terminal type is %s.\n", name)
	}
	return applet.Exit(0)
}

// terminal returns the first of the standard error, the standard output and
// the standard input that is a terminal, and its modes.
func terminal(inv *applet.Invocation, terms applet.Terminals) (any, applet.Termios, error) {
	if terms == nil {
		return nil, applet.Termios{}, errors.ErrUnsupported
	}
	for _, fd := range []int{2, 1, 0} {
		f, ok := inv.Descriptor(fd)
		if !ok {
			continue
		}
		if mode, err := terms.Attr(f); err == nil {
			return f, mode, nil
		}
	}
	return nil, applet.Termios{}, syscall.ENXIO
}

// initStrings returns the strings that reset the terminal ti: the reset
// strings, or the init strings where it has no reset string, and the
// string that clears the margins.
func initStrings(ti *terminfo.Terminfo) []string {
	pick := func(reset, init int) string {
		if s := tinfo.String(ti, reset); s != "" {
			return s
		}
		return tinfo.String(ti, init)
	}
	return []string{
		pick(terminfo.Reset1string, terminfo.Init1string),
		pick(terminfo.Reset2string, terminfo.Init2string),
		tinfo.String(ti, terminfo.ClearMargins),
		pick(terminfo.Reset3string, terminfo.Init3string),
	}
}

// controlChar reads a character of -e, -i or -k: ^X for a control
// character, ^? for DEL, or one character.
func controlChar(s string) int {
	switch {
	case s == "":
		return -1
	case s == "^?":
		return 0x7f
	case len(s) == 2 && s[0] == '^':
		return int(s[1] & 0x1f)
	}
	return int(s[0])
}
