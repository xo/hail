package dmesg

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// errNoPager closes the pipe of a pager that did not start, and
// errPagerGone the pipe of a pager that ended.
var (
	errNoPager   = errors.New("the pager did not start")
	errPagerGone = errors.New("the pager ended")
)

// pager is the pager of -H, which reads the output through a pipe. It
// writes to the standard output itself when the pager does not start, as
// util-linux does.
type pager struct {
	pw   *io.PipeWriter
	out  io.Writer
	task *applet.Task
	// direct is true after the pager failed to start.
	direct bool
	// gone is true after a write that the pager did not read.
	gone bool
	// written counts the bytes of the output so far.
	written int
}

// pipeSize is the size of the buffer of a pipe of Linux. util-linux writes
// into a pipe, so that an output of this size or less does not fail when
// the pager ends without reading it.
const pipeSize = 64 * 1024

// startPager starts the pager of -H when the standard output is a
// terminal, and returns nil without one. The pager is PAGER, or less when
// PAGER is unset. An empty PAGER, or cat, means no pager. As util-linux
// does, dmesg runs PAGER with sh -c, when the first word of PAGER, up to
// a space, names a program that can run. The pager gets LESS=FRSX and
// LV=-c when they are unset.
func startPager(ctx context.Context, inv *applet.Invocation, o *options) *pager {
	if !o.human || o.nopager || inv.Runner == nil || !inv.IsTerminal(1) {
		return nil
	}
	cmd, ok := inv.Env.Lookup("PAGER")
	if !ok {
		cmd = "less"
	}
	if cmd == "" || cmd == "cat" {
		return nil
	}
	first, _, _ := strings.Cut(strings.TrimLeft(cmd, " "), " ")
	if !canRun(inv, first) {
		return nil
	}
	argv := []string{"sh", "-c", cmd}
	pr, pw := io.Pipe()
	child := *inv
	child.Stdin = pr
	child.Env = append(applet.Environ(nil), inv.Env...)
	for _, e := range []string{"LESS=FRSX", "LV=-c"} {
		name, _, _ := strings.Cut(e, "=")
		if _, ok := child.Env.Lookup(name); !ok {
			child.Env = append(child.Env, e)
		}
	}
	p := &pager{pw: pw, out: inv.Stdout}
	p.task = applet.Go(func() {
		cause := errNoPager
		defer func() { _ = pr.CloseWithError(cause) }()
		if _, err := inv.Runner.Run(ctx, &child, argv); err == nil {
			cause = errPagerGone
		}
	})
	return p
}

// Write writes buf to the pager, or to the standard output when the pager
// did not start. A pager that did not start read nothing of buf.
func (p *pager) Write(buf []byte) (int, error) {
	if p.direct {
		return p.out.Write(buf)
	}
	n, err := p.pw.Write(buf)
	p.written += n
	switch {
	case errors.Is(err, errNoPager):
		p.direct = true
		m, err := p.out.Write(buf[n:])
		return n + m, err
	case err != nil && p.written+len(buf)-n <= pipeSize:
		// The rest fits in the buffer of the pipe of util-linux.
		p.written += len(buf) - n
		return len(buf), nil
	case err != nil:
		p.gone = true
	}
	return n, err
}

// wait closes the pipe and waits for the pager to end. It reports whether
// the pager ended before it read the whole output.
func (p *pager) wait() bool {
	_ = p.pw.Close()
	_ = p.task.Wait()
	return p.gone
}

// canRun reports whether the program name can run: a file that the user
// can run, for a name with a slash, or else a file that can run in a
// folder of PATH.
func canRun(inv *applet.Invocation, name string) bool {
	if name == "" {
		return false
	}
	if !strings.Contains(name, "/") {
		_, err := inv.LookPath(name)
		return err == nil
	}
	fsys, rel, err := inv.Resolve(name)
	return err == nil && vfs.Access(fsys, rel, vfs.AccessExec) == nil
}
