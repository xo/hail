package applettest

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// Programs is a runner for the cases of a wrapper, such as env or timeout.
// It runs the applet of the last element of argv[0] in memory, as the
// program of that name on PATH runs under the reference. A name that it
// lacks is not found, as a file that is not on PATH. A signal of
// ProcAttr.Signals, or the end of the context, ends the context of the
// program with the signal as the cause.
type Programs map[string]*applet.Command

// Run runs the program argv[0].
func (p Programs) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return p.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

// RunAttr runs the program argv[0]. The attributes other than Signals
// have no effect in memory.
func (p Programs) RunAttr(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	name := argv[0]
	if strings.Contains(name, "/") {
		if _, err := inv.Stat(name); err != nil {
			return applet.Result{}, &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
		}
	}
	cmd := p[path.Base(name)]
	if cmd == nil {
		return applet.Result{}, &fs.PathError{Op: "exec", Path: name, Err: syscall.ENOENT}
	}
	child := *inv
	child.Args = argv
	child.Applet = cmd.Name
	child.Direct = true
	child.Env = append(applet.Environ(nil), inv.Env...)
	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var res applet.Result
	task := applet.Go(func() {
		res = cmd.Run(cctx, &child)
	})
	for {
		select {
		case <-task.Done():
			if err := task.Wait(); err != nil {
				return applet.Result{}, err
			}
			return res, nil
		case sig := <-attr.Signals:
			cancel(&applet.SignalCause{Signal: sig})
		}
	}
}
