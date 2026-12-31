// Package sshrun holds what the applets scp and sftp share, beside the
// protocol: it starts the program ssh with pipes, reads the command line as
// getopt of BSD does, and parses hosts, addresses and numbers as OpenSSH
// does.
package sshrun

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"syscall"

	"github.com/xo/hail/applet"
)

// lockedWriter lets the applet and the program that it runs write to one
// writer.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// Share returns a copy of inv whose outputs a program can write to while the
// applet writes to them too. A file of the system already allows that. The
// caller asks for the terminal of inv before, because the copy can hide
// it.
func Share(inv *applet.Invocation) *applet.Invocation {
	c := *inv
	mu := new(sync.Mutex)
	for _, w := range []*io.Writer{&c.Stdout, &c.Stderr} {
		if _, ok := (*w).(*os.File); !ok && *w != nil {
			*w = &lockedWriter{mu: mu, w: *w}
		}
	}
	return &c
}

// errNoRunner says that the build cannot start a program, as in a browser.
var errNoRunner = errors.New("this build cannot run a program")

// Run runs the program argv[0] with the files of inv, and waits for it.
func Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	if inv.Runner == nil {
		return applet.Result{}, errNoRunner
	}
	child := *inv
	return inv.Runner.Run(ctx, &child, argv)
}

// Proc is a program that runs with a pipe on its standard input and one on
// its standard output.
type Proc struct {
	// R reads the output of the program, and W writes its input.
	R io.Reader
	W io.Writer

	in     *io.PipeWriter
	out    *io.PipeReader
	task   *applet.Task
	cancel context.CancelCauseFunc
	res    applet.Result
	err    error
}

// endWriter is the standard output of a program whose reader sees the end as
// soon as the program closes it.
type endWriter struct{ *io.PipeWriter }

// OutputEnd implements [applet.OutputEnder].
func (w endWriter) OutputEnd() { _ = w.Close() }

// Start starts the program argv[0]. It calls ended when the program ends,
// before the reader of its output sees the end. The error of ended says that
// the program did not start.
//
// Without ended, the reader sees the end when the program closes its output. A
// program can do that and then wait for its input.
func Start(ctx context.Context, inv *applet.Invocation, argv []string, ended func(err error)) *Proc {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancelCause(ctx)
	p := &Proc{R: outR, W: inW, in: inW, out: outR, cancel: cancel}
	child := *inv
	child.Stdin, child.Stdout = inR, outW
	child.Descriptors = nil
	if ended == nil {
		child.Stdout = endWriter{outW}
	}
	p.task = applet.Go(func() {
		p.res, p.err = Run(ctx, &child, argv)
		if ended != nil {
			ended(p.err)
		}
		_ = outW.Close()
		_ = inR.Close()
	})
	return p
}

// Kill ends the program with SIGTERM and drops its output. A copy that ends
// on an error of the protocol calls it, because the other side can
// go on without an end.
func (p *Proc) Kill() {
	p.cancel(&applet.SignalCause{Signal: syscall.Signal(15)})
	p.Close()
}

// Close closes both pipes, and lets the program end on its own.
func (p *Proc) Close() {
	_ = p.in.Close()
	_ = p.out.Close()
}

// CloseInput ends the standard input of the program. Its output goes on.
func (p *Proc) CloseInput() { _ = p.in.Close() }

// Status returns the exit status of the program after Wait, as the shell gives
// it: 127 for a program that is not there, 126 for one that cannot run, and
// 128 and the number of the signal for one that a signal ended.
func (p *Proc) Status() int {
	switch {
	case errors.Is(p.err, fs.ErrNotExist):
		return 127
	case p.err != nil:
		return 126
	case p.res.Signal != 0:
		return 128 + int(p.res.Signal)
	}
	return p.res.Status
}

// Signaled reports whether a signal ended the program, after Wait.
func (p *Proc) Signaled() bool { return p.res.Signal != 0 }

// Err returns the error of a program that did not start, after Wait.
func (p *Proc) Err() error { return p.err }

// Wait ends the standard input of the program, drops the output that is
// left, waits for the program, and reports whether it ended with status 0.
func (p *Proc) Wait() bool {
	_ = p.in.Close()
	_, _ = io.Copy(io.Discard, p.out)
	_ = p.out.Close()
	err := p.task.Wait()
	p.cancel(nil)
	return err == nil && p.err == nil && p.res.Status == 0 && p.res.Signal == 0
}
