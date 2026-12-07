// Package tty is the applet tty, which follows tty of GNU coreutils (D47,
// D51). It names the terminal of the real descriptor behind the standard
// input.
package tty

import (
	"context"
	"fmt"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Tty is the applet tty.
var Tty = &applet.Command{Name: "tty", Run: run}

// run runs tty.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var silent bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:  "print the name of the terminal on the standard input",
		Status: 2,
		Flags: ox.Flags().
			Bool("silent", "print nothing, and give only the status", ox.Short("s"), ox.Aliases("quiet"), ox.Bind(&silent)),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(2, "extra operand %s", inv.Quote(operands[0]))
	}
	name, err := inv.TTYName(0)
	if silent {
		if err != nil {
			return applet.Exit(1)
		}
		return applet.Exit(0)
	}
	status := 0
	if err != nil {
		name, status = "not a tty", 1
	}
	if _, err := fmt.Fprintln(inv.Stdout, name); err != nil {
		if applet.IsPipe(err) && !inv.PipeIgnored {
			return inv.WriteError(err)
		}
		inv.Errorf("write error: %s", applet.ErrorText(err))
		return applet.Exit(3)
	}
	return applet.Exit(status)
}
