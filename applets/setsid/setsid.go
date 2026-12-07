// Package setsid is the applet setsid, which follows setsid of util-linux
// (D47, D51). It runs a program in a new session. In a whole process that
// does not lead its process group, the program replaces the process, as
// D57 says. Otherwise the program starts as a new process, and setsid
// waits for it only with --wait.
//
// In the shell, setsid waits for the program unless --fork is given. With
// --wait, util-linux names the process ID of a program that a signal
// ended. The runner does not give that ID, and the applet leaves it out.
package setsid

import (
	"context"
	"errors"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/ox"
)

// Setsid is the applet setsid.
var Setsid = &applet.Command{Name: "setsid", Run: run}

// run runs setsid.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var ctty, fork, wait bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program in a new session",
		Operands:      "PROGRAM [ARGUMENT]...",
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags: ox.Flags().
			Bool("ctty", "make the terminal of the standard input the controlling terminal of the session", ox.Short("c"), ox.Bind(&ctty)).
			Bool("fork", "always start the program as a new process", ox.Short("f"), ox.Bind(&fork)).
			Bool("wait", "wait for the program, and end with its status", ox.Short("w"), ox.Bind(&wait)),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(1, "no command specified")
	}
	res, err := wrap.Run(ctx, inv, operands, applet.ProcAttr{
		Setsid: true, Ctty: ctty, Fork: fork, Detach: !wait, Replace: true,
	})
	if err == nil {
		if res.Signal != 0 && wait {
			inv.Errorf("child did not exit normally: Success")
			return applet.Exit(int(res.Signal))
		}
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		if ae.Setting == proc.SettingCtty {
			inv.Errorf("failed to set the controlling terminal: %s", applet.ErrorText(ae.Err))
		} else {
			inv.Errorf("setsid failed: %s", applet.ErrorText(ae.Err))
		}
		return applet.Exit(1)
	}
	inv.Errorf("failed to execute %s: %s", operands[0], applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}
