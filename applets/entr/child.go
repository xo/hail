package entr

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
)

// child is a run of the command.
type child struct {
	task    *applet.Task
	signals chan syscall.Signal
	res     applet.Result
	err     error
}

// ended returns a channel that closes when the command ends, or nil.
func (c *child) ended() <-chan struct{} {
	if c == nil {
		return nil
	}
	return c.task.Done()
}

// done reports whether the command ended.
func (c *child) done() bool {
	select {
	case <-c.ended():
		return true
	default:
		return false
	}
}

// signal sends the signal sig to the command, or to its group with -r.
func (c *child) signal(sig syscall.Signal) {
	select {
	case c.signals <- sig:
	case <-c.task.Done():
	}
}

// startChild starts the command.
func (r *runner) startChild(ctx context.Context) (*child, error) {
	switch r.o.clear {
	case 0:
	case 1:
		r.say("\x1b[2J\x1b[H")
	default:
		r.say("\x1b[2J\x1b[3J\x1b[H")
	}
	sub := *r.inv
	sub.Env = r.inv.Env
	if _, ok := sub.Env.Lookup("PAGER"); !ok {
		// A pager would wait for a key.
		sub.Env = append(append(applet.Environ(nil), sub.Env...), "PAGER=/bin/cat")
	}
	c := &child{signals: make(chan syscall.Signal)}
	closeIn := func() {}
	switch {
	case r.o.restart:
		null, err := r.inv.OpenFile("/dev/null", vfs.O_RDONLY, 0)
		if err != nil {
			return nil, r.stopped("/dev/null: %s", applet.ErrorText(err))
		}
		sub.Stdin, closeIn = null, func() { _ = null.Close() }
	case r.tty != nil:
		sub.Stdin = r.tty.In
	}
	argv := r.command()
	attr := applet.ProcAttr{NewGroup: r.o.restart, Signals: c.signals}
	c.task = applet.Go(func() {
		defer closeIn()
		// The context of entr ends the command through r.signals, which also
		// reaches a group.
		cctx := context.WithoutCancel(ctx)
		for range reopenTries {
			c.res, c.err = r.ar.RunAttr(cctx, &sub, argv, attr)
			if !isBusy(c.err) {
				break
			}
			_ = r.inv.Sleep(ctx, time.Millisecond)
		}
		if c.err != nil {
			quotestyle.Errorf(r.inv, "exec %s: %s", argv[0], applet.ErrorText(rootCause(execCause(c.err))))
			c.res = applet.Exit(statusFailure)
		}
	})
	return c, nil
}

// execCause returns the error of the program inside err.
func execCause(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// runCommand runs the command. With -r it ends the last run first, and does
// not wait for the new one.
func (r *runner) runCommand(ctx context.Context) error {
	if r.o.restart {
		r.endChild(0)
		if err := r.pause(ctx, time.Millisecond); err != nil {
			return err
		}
	}
	c, err := r.startChild(ctx)
	if err != nil {
		return err
	}
	r.child = c
	if r.o.restart {
		return nil
	}
	select {
	case <-c.ended():
	case sig := <-r.signals:
		return r.ended(sig)
	}
	if err := c.task.Wait(); err != nil {
		return err
	}
	if err := r.status.write(c.res, r.base()); err != nil {
		return err
	}
	r.child = nil
	if r.o.oneshot {
		return &stopError{applet.Exit(c.res.Status)}
	}
	return nil
}

// base returns the name of the command for -x.
func (r *runner) base() string {
	if r.o.shell {
		return path.Base(r.shellArgs()[0])
	}
	return path.Base(strings.TrimRight(r.argv[0], "/"))
}

// finished returns the error that ends entr with the status of the command,
// which ended on its own with -r and -z.
func (r *runner) finished() error {
	c := r.child
	r.child = nil
	if err := c.task.Wait(); err != nil {
		return err
	}
	return &stopError{applet.Exit(c.res.Status)}
}

// endChild ends the command that runs, and waits for its end. With -r, the
// signal of ENTR_RESTART_SIGNAL goes to its process group. Without -r, it gets
// the signal sig that ends entr. A second signal to entr kills a command that
// does not end.
func (r *runner) endChild(sig syscall.Signal) {
	c := r.child
	if c == nil {
		return
	}
	r.child = nil
	if r.o.restart || sig == 0 {
		sig = r.restartSignal
	}
	c.signal(sig)
	for {
		select {
		case <-c.ended():
			_ = c.task.Wait()
			return
		case <-r.signals:
			c.signal(syscall.SIGKILL)
		}
	}
}
