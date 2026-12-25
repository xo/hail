// Package printenv is the applet printenv, which follows printenv of GNU
// coreutils (D47, D51).
package printenv

import (
	"bufio"
	"context"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Printenv is the applet printenv.
var Printenv = &applet.Command{Name: "printenv", Run: run}

// run runs printenv.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var null bool
	var q *quotestyle.Quoter
	names, res, ok := inv.Parse(applet.Spec{
		Usage:         "print the values of environment variables, or every variable",
		Operands:      "[VARIABLE]...",
		Status:        2,
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("null", "end each line with a NUL byte, not a newline", ox.Short("0"), ox.Bind(&null)).
			Var("quoting-style", "quote the names and the values in the style WORD, also when the output is not a terminal", ox.HookT, ox.Default(quotestyle.Flag(inv, &q)), ox.Spec("WORD")),
	})
	if !ok {
		return res
	}
	end := byte('\n')
	if null {
		end = 0
	}
	if q == nil {
		q = quotestyle.Output(inv, null)
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	if len(names) == 0 {
		for _, e := range inv.Env {
			out.WriteString(q.Variable(e))
			out.WriteByte(end)
		}
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return applet.Exit(1)
		}
		found := false
		if !strings.Contains(name, "=") {
			for _, e := range inv.Env {
				if v, ok := strings.CutPrefix(e, name+"="); ok {
					out.WriteString(q.Name(v))
					out.WriteByte(end)
					found = true
				}
			}
		}
		if !found {
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}
