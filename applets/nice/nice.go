// Package nice is the applet nice, which follows nice of GNU coreutils
// (D47, D51). Without a program it prints the niceness. With one it runs
// the program with a niceness that is higher or lower by the adjustment,
// 10 by default. In a whole process, the program replaces the process, as
// D57 says.
package nice

import (
	"bufio"
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/ox"
)

// Nice is the applet nice.
var Nice = &applet.Command{Name: "nice", Run: run}

// statusFail is the status of nice when it fails itself.
const statusFail = 125

// maxAdjust is the largest adjustment that has an effect: twice the range
// of the niceness.
const maxAdjust = 40

// run runs nice.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	// unset is a value that no argument can hold, which tells whether
	// -n was given.
	const unset = "\x00"
	adjText := unset
	inv.Args = oldForms(inv.Args)
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with another niceness, or print the niceness",
		Operands:      "[COMMAND [ARG]...]",
		Status:        statusFail,
		StopAtOperand: true,
		Flags: ox.Flags().
			String("adjustment", "add N to the niceness, 10 by default", ox.Short("n"), ox.Spec("N"), ox.Bind(&adjText)),
	})
	if !ok {
		return res
	}
	adjust := 10
	given := adjText != unset
	if given {
		n, ok := parseAdjust(adjText)
		if !ok {
			inv.Errorf("invalid adjustment %s", inv.Quote(adjText))
			return applet.Exit(statusFail)
		}
		adjust = n
	}
	if len(operands) == 0 {
		if given {
			return inv.Usage(statusFail, "a command must be given with an adjustment")
		}
		n, err := niceness(inv)
		if err != nil {
			inv.Errorf("cannot get niceness: %s", applet.ErrorText(err))
			return applet.Exit(statusFail)
		}
		out := bufio.NewWriter(inv.Stdout)
		_, _ = out.WriteString(strconv.Itoa(n) + "\n")
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(0)
	}
	attr := applet.ProcAttr{Replace: true}
	attr.Settings.Nice = adjust
	res, err := wrap.Run(ctx, inv, operands, attr)
	if ae, ok := wrap.Setting(err); ok {
		inv.Errorf("cannot set niceness: %s", applet.ErrorText(ae.Err))
		if !errors.Is(ae.Err, syscall.EPERM) && !errors.Is(ae.Err, syscall.EACCES) {
			return applet.Exit(statusFail)
		}
		// A user that may not lower the niceness gets a warning, and the
		// program runs with the niceness of nice.
		attr.Settings.Nice = 0
		res, err = wrap.Run(ctx, inv, operands, attr)
	}
	if err == nil {
		return res
	}
	inv.Errorf("%s: %s", inv.Quote(operands[0]), applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// oldForms returns args with each old form of an adjustment, such as -5,
// --5 and -+5, written as -n with its value, up to the first operand.
func oldForms(args []string) []string {
	out := append([]string(nil), args[:1]...)
	for i := 1; i < len(args); i++ {
		s := args[i]
		switch {
		case isOld(s):
			out = append(out, "-n"+s[1:])
			continue
		case s == "--" || s == "-" || !strings.HasPrefix(s, "-"):
			return append(out, args[i:]...)
		}
		out = append(out, s)
		if takesNext(s) && i+1 < len(args) {
			i++
			out = append(out, args[i])
		}
	}
	return out
}

// isOld reports whether s is an old form of an adjustment: a dash, then a
// digit, or a sign and a digit.
func isOld(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	i := 1
	if s[1] == '-' || s[1] == '+' {
		i = 2
	}
	return i < len(s) && s[i] >= '0' && s[i] <= '9'
}

// takesNext reports whether the option s takes the next argument as its
// value: -n alone, or a prefix of --adjustment without a value.
func takesNext(s string) bool {
	if s == "-n" {
		return true
	}
	name, ok := strings.CutPrefix(s, "--")
	return ok && len(name) > 0 && !strings.Contains(name, "=") && strings.HasPrefix("adjustment", name)
}

// parseAdjust reads an adjustment as strtol reads a number in base 10:
// spaces, a sign and digits, and nothing after them. A value beyond the
// range has the effect of the largest one.
func parseAdjust(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	n := 0
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = min(n*10+int(s[i]-'0'), maxAdjust)
	}
	if neg {
		n = -n
	}
	return n, true
}

// niceness returns the niceness of the process, as getpriority(2) gives
// it.
func niceness(inv *applet.Invocation) (int, error) {
	if inv.Host.Priority == nil {
		return 0, errors.ErrUnsupported
	}
	return inv.Host.Priority.Priority(applet.PrioProcess, 0)
}
