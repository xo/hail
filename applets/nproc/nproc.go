// Package nproc is the applet nproc, which follows nproc of GNU coreutils
// (D47, D51). The counts of processors come from the part System of the
// host.
package nproc

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/num"
	"github.com/xo/ox"
)

// Nproc is the applet nproc.
var Nproc = &applet.Command{Name: "nproc", Run: run}

// run runs nproc.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var all bool
	var ignore string
	var ignoreSet bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the number of processors that the process can use",
		Flags: ox.Flags().
			Bool("all", "print the number of installed processors", ox.Bind(&all)).
			String("ignore", "leave out N processors, but print at least 1", ox.Spec("N"), ox.BindSet(&ignore, &ignoreSet)),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	var skip uint64
	if ignoreSet {
		v, err := num.Parse(ignore, "")
		if err != nil && !errors.Is(err, num.ErrOverflow) {
			inv.Errorf("invalid number: %s", inv.Quote(ignore))
			return applet.Exit(1)
		}
		skip = v
	}
	if inv.Host.System == nil {
		inv.Errorf("%s", applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(1)
	}
	usable, installed, err := inv.Host.System.NumCPU()
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	n := uint64(max(installed, 1))
	if !all {
		n = uint64(max(usable, 1))
		if v, ok := ompValue(inv.Env, "OMP_NUM_THREADS"); ok && v > 0 {
			n = v
		}
		if v, ok := ompValue(inv.Env, "OMP_THREAD_LIMIT"); ok && v > 0 && v < n {
			n = v
		}
	}
	if skip < n {
		n -= skip
	} else {
		n = 1
	}
	if _, err := fmt.Fprintf(inv.Stdout, "%d\n", n); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// ompValue reads the variable name as GNU nproc reads OMP_NUM_THREADS:
// spaces, digits, then spaces, and the end or a comma. A number that
// overflows is the largest one.
func ompValue(env applet.Environ, name string) (uint64, bool) {
	s, ok := env.Lookup(name)
	if !ok {
		return 0, false
	}
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	start := i
	var v uint64
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := uint64(s[i] - '0')
		if v > (math.MaxUint64-d)/10 {
			v = math.MaxUint64
		} else {
			v = v*10 + d
		}
	}
	if i == start {
		return 0, false
	}
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	if i < len(s) && s[i] != ',' {
		return 0, false
	}
	return v, true
}

// isSpace reports whether c is a space in the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}
