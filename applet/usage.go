package applet

import (
	"context"
	"errors"
	"syscall"

	"github.com/xo/hail/proc"
)

// UsageRunner is a [Runner] that also gives the resources that the
// program used, for time. A wrapper that needs them asserts that
// inv.Runner is a UsageRunner. Another runner gives none.
type UsageRunner interface {
	Runner
	// RunUsage runs the program as Run does, and gives its resources.
	RunUsage(ctx context.Context, inv *Invocation, argv []string) (Result, proc.Usage, error)
}

// RunUsage runs the program argv[0] with the arguments argv, as Run does,
// and gives the resources that it used. When ctx ends, the program gets
// the signal of the cause of ctx, or SIGKILL.
func (r *ProcessRunner) RunUsage(ctx context.Context, inv *Invocation, argv []string) (Result, proc.Usage, error) {
	if len(argv) == 0 {
		return Result{}, proc.Usage{}, errors.New("no program to run")
	}
	f, err := inv.LookPath(argv[0])
	if err != nil {
		return Result{}, proc.Usage{}, err
	}
	file, name := inv.Abs(f), argv[0]
	if hostWindows {
		if file, argv, err = inv.winScript(file, argv); err != nil {
			return Result{}, proc.Usage{}, execError(name, err)
		}
	}
	files, err := r.files(inv, file)
	if err != nil {
		return Result{}, proc.Usage{}, execError(name, err)
	}
	file, dir, env := nativeForm(file, inv.Dir, inv.Env)
	pa := &proc.Attr{
		Dir:     dir,
		Env:     env,
		Files:   files.list,
		Starter: r.Starter,
	}
	if inv.Umask != r.Umask {
		pa.SetUmask, pa.Umask = true, uint32(inv.Umask)
		pa.OwnUmask = r.Replace && r.Starter == ""
	}
	r.State.apply(pa)
	p, err := startProgram(file, argv, pa)
	if errors.Is(err, syscall.ENOEXEC) {
		// execvp runs a file that the kernel does not take with the shell.
		p, err = startProgram("/bin/sh", append([]string{argv[0], file}, argv[1:]...), pa)
	}
	files.started()
	if err != nil {
		files.finish()
		return Result{}, proc.Usage{}, execError(name, err)
	}
	type waited struct {
		st  proc.Status
		u   proc.Usage
		err error
	}
	done := make(chan waited, 1)
	waiter := Go(func() {
		st, u, err := p.WaitUsage(func(st proc.Status) { r.State.changed(p, st) })
		done <- waited{st, u, err}
	})
	var w waited
	select {
	case w = <-done:
	case <-ctx.Done():
		sig := syscall.Signal(9)
		var sc *SignalCause
		if errors.As(context.Cause(ctx), &sc) {
			sig = sc.Signal
		}
		_ = killChild(p.Pid, sig)
		w = <-done
	}
	_ = waiter.Wait()
	files.finish()
	if w.err != nil {
		return Result{}, proc.Usage{}, w.err
	}
	if s, ok := w.st.Signal.(syscall.Signal); ok && s != 0 {
		return Killed(s), w.u, nil
	}
	return Exit(w.st.Code & 0xff), w.u, nil
}
