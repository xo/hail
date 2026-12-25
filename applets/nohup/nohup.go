// Package nohup is the applet nohup, which follows nohup of GNU coreutils
// (D47, D51). It runs its program with SIGHUP ignored. When the standard
// input is a terminal, the program gets a descriptor that it cannot read.
// When the standard output is a terminal, the output goes to the file
// nohup.out, in the working directory or in HOME. When the standard error
// is a terminal, it goes where the standard output goes. In a whole
// process, the program replaces the process, as D57 says.
package nohup

import (
	"context"
	"errors"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Nohup is the applet nohup.
var Nohup = &applet.Command{Name: "nohup", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, inv.IsTerminal)
}}

// outName is the name of the file that takes the output.
const outName = "nohup.out"

// run runs nohup. isTerm reports whether a descriptor of inv is a
// terminal, so that a test can fake one.
func run(ctx context.Context, inv *applet.Invocation, isTerm func(fd int) bool) applet.Result {
	// POSIX asks for 127 when nohup itself fails.
	statusFail := 125
	if _, ok := inv.Env.Lookup("POSIXLY_CORRECT"); ok {
		statusFail = 127
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program that goes on when the terminal hangs up",
		Operands:      "COMMAND [ARG]...",
		Status:        statusFail,
		StopAtOperand: true,
		Flags:         ox.Flags(),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(statusFail, "missing operand")
	}
	child := *inv
	ignoreInput, redirectOut, redirectErr := isTerm(0), isTerm(1), isTerm(2)
	if ignoreInput {
		// The program gets a descriptor that it can only write, so that
		// it does not read the terminal.
		f, err := inv.OpenFile("/dev/null", vfs.O_WRONLY, 0)
		if err != nil {
			inv.Errorf("failed to render standard input unusable: %s", applet.ErrorText(err))
			return applet.Exit(statusFail)
		}
		defer f.Close()
		child.Stdin = f
	}
	if redirectOut {
		f, name, ok := openOut(inv)
		if !ok {
			return applet.Exit(statusFail)
		}
		defer f.Close()
		child.Stdout = f
		if ignoreInput {
			inv.Errorf("ignoring input and appending output to %s", inv.QuoteAlways(name))
		} else {
			inv.Errorf("appending output to %s", inv.QuoteAlways(name))
		}
	}
	if redirectErr {
		if !redirectOut {
			if ignoreInput {
				inv.Errorf("ignoring input and redirecting standard error to standard output")
			} else {
				inv.Errorf("redirecting standard error to standard output")
			}
		}
		child.Stderr = child.Stdout
	} else if ignoreInput && !redirectOut {
		inv.Errorf("ignoring input")
	}
	res, err := wrap.Run(ctx, &child, operands, applet.ProcAttr{
		Ignore:  []syscall.Signal{wrap.SIGHUP},
		Replace: true,
	})
	if err == nil {
		return res
	}
	inv.Errorf("failed to run command %s: %s", inv.QuoteAlways(operands[0]), applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// openOut opens nohup.out to append to it, in the working directory, or
// in HOME when that fails. The file gets the mode 600, whatever the umask.
// It writes each error, and returns false when no file opens.
func openOut(inv *applet.Invocation) (vfs.File, string, bool) {
	f, err := openAppend(inv, outName)
	if err == nil {
		return f, outName, true
	}
	inv.Errorf("failed to open %s: %s", inv.QuoteAlways(outName), applet.ErrorText(err))
	home, ok := inv.Env.Lookup("HOME")
	if !ok || home == "" {
		return nil, "", false
	}
	name := home + "/" + outName
	if home[len(home)-1] == '/' {
		name = home + outName
	}
	f, err = openAppend(inv, name)
	if err != nil {
		inv.Errorf("failed to open %s: %s", inv.QuoteAlways(name), applet.ErrorText(err))
		return nil, "", false
	}
	return f, name, true
}

// openAppend opens the file name to append to it, and creates it with the
// mode 600.
func openAppend(inv *applet.Invocation, name string) (vfs.File, error) {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return nil, err
	}
	return vfs.OpenFile(fsys, rel, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_APPEND, 0o600)
}
