// Package wrap holds what the wrappers of hail share: nohup, nice, chroot,
// setsid, taskset, chrt, ionice and setarch. A wrapper runs a program with
// an attribute of a process. It asks inv.Runner to give the attribute to
// the program, and never sets it on its own process (D49, D57).
package wrap

import (
	"context"
	"errors"
	"io/fs"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
)

// The statuses of a program that did not run, as the GNU and util-linux
// wrappers give them.
const (
	StatusCannot   = 126
	StatusNotFound = 127
)

// SIGHUP is the signal 1, which a terminal sends when it hangs up. The js
// port of Go names no such signal, so the package names it by its number.
const SIGHUP = syscall.Signal(1)

// ErrNoRunner is the error of a build that cannot run a program.
var ErrNoRunner = errors.New("this build cannot run a program")

// Run runs the program argv with the attributes attr through inv.Runner.
// When attr.Replace is set and the process holds only the wrapper, Run
// returns only when the program could not start (D57). The error is an
// *proc.AttrError when a setting failed, and the error of execve
// otherwise.
func Run(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	if ar, ok := inv.Runner.(applet.AttrRunner); ok {
		return ar.RunAttr(ctx, inv, argv, attr)
	}
	return applet.Result{}, ErrNoRunner
}

// Status returns the status of a wrapper whose program did not start
// with the error err: 127 when no file of that name exists, and 126
// otherwise.
func Status(err error) int {
	if errors.Is(err, fs.ErrNotExist) {
		return StatusNotFound
	}
	return StatusCannot
}

// Setting returns the setting that failed in err, and false when err is
// not the error of a setting.
func Setting(err error) (*proc.AttrError, bool) {
	var ae *proc.AttrError
	ok := errors.As(err, &ae)
	return ae, ok
}
