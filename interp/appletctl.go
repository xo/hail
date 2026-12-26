package interp

// This file makes an applet in the process of the shell act as a job, as a
// program of bash does (W83). A signal that ends a program ends the
// context of the applet, with the signal as the cause. A stop of the job
// holds the applet at its next read, write or sleep, and at the next wait
// of its session of the terminal, until the job goes on. A write to a pipe
// that no process reads ends the applet as SIGPIPE ends a program.

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// appletEndWait is how long the shell waits for an applet to end after a
// signal ended its context. An applet that does not end by then runs on,
// and the shell waits for it as it waits for any goroutine.
const appletEndWait = 2 * time.Second

// appletParkWait is how long the shell waits for an applet of a job that
// stopped to reach its gate, so that the applet gives the terminal back
// its mode before the shell reads the next line.
const appletParkWait = 250 * time.Millisecond

// errAppletKilled is the error of a read, a write or a sleep of an applet
// after a signal ended its context: the process of a program would be
// gone.
var errAppletKilled = syscall.EINTR

// appletControl holds the context of one run of an applet in the shell,
// and the job that it stops with.
type appletControl struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	// job is the job of the applet, or nil.
	job *job
	// pipeIgnored is true when the shell ignores SIGPIPE, so that a write
	// to a pipe with no reader fails with EPIPE.
	pipeIgnored bool
	// waker wakes a read that waits in poll, at the end of the context
	// and at a stop of the job. It is nil where poll cannot wait for it.
	waker *waker
	done  chan struct{}
	ended chan struct{}

	catchMu sync.Mutex
	// catches holds the signals that the applet catches, and catch the
	// channel that gets them. catch is nil when it catches none.
	catches []syscall.Signal
	catch   chan os.Signal
}

// newAppletControl returns the control of a run of the applet of inv, and
// makes the files and the clock of inv follow it.
func (s *Shell) newAppletControl(inv *applet.Invocation) *appletControl {
	ctx, cancel := context.WithCancelCause(context.Background())
	c := &appletControl{
		ctx: ctx, cancel: cancel, job: s.job, pipeIgnored: inv.PipeIgnored,
		done: make(chan struct{}), ended: make(chan struct{}),
	}
	if w, err := newWaker(); err == nil {
		c.waker = w
	}
	inv.Catcher = c
	for _, f := range []any{inv.Stdin, inv.Stdout, inv.Stderr} {
		if st := streamOf(f); st != nil {
			st.ctl = c
		}
	}
	switch {
	case c.job != nil:
		inv.Gate = jobGate{c: c}
		inv.Host.Clock = gatedClock{inner: inv.Host.Clock, c: c}
	case s.jobControl():
		// The shell catches SIGTSTP, so a session must not stop the
		// process of hail. An applet without a job does not stop.
		inv.Gate = noStopGate{}
	}
	go c.watch()
	return c
}

// streamOf returns the stream of the file f of an applet, or nil.
func streamOf(f any) *appletStream {
	switch f := f.(type) {
	case *appletStream:
		return f
	case *appletOSFile:
		return &f.appletStream
	}
	return nil
}

// watch wakes a read that waits in poll when the context ends and when
// the job stops, until close.
func (c *appletControl) watch() {
	defer close(c.ended)
	for {
		var stopped <-chan struct{}
		if c.job != nil {
			stopped = c.job.stoppedCh()
		}
		select {
		case <-c.done:
			return
		case <-c.ctx.Done():
			c.wake()
			return
		case <-stopped:
			c.wake()
			if c.job.pauseCtx(c.ctx) != nil {
				c.wake()
				return
			}
		}
	}
}

// wake wakes a read that waits in poll.
func (c *appletControl) wake() {
	if c.waker != nil {
		c.waker.wake()
	}
}

// close ends the control after the applet ended.
func (c *appletControl) close() {
	close(c.done)
	<-c.ended
	c.cancel(nil)
	if c.waker != nil {
		c.waker.close()
	}
}

// Catch makes the signals sigs reach the applet through the channel that it
// returns, and not end its context, until the applet calls stop.
func (c *appletControl) Catch(sigs ...syscall.Signal) (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 8)
	c.catchMu.Lock()
	defer c.catchMu.Unlock()
	c.catches, c.catch = sigs, ch
	return ch, func() {
		c.catchMu.Lock()
		defer c.catchMu.Unlock()
		if c.catch == ch {
			c.catches, c.catch = nil, nil
		}
	}
}

// deliver gives the signal n to the applet, when it catches n. It reports
// whether it does.
func (c *appletControl) deliver(n int) bool {
	c.catchMu.Lock()
	defer c.catchMu.Unlock()
	sig := syscall.Signal(n)
	if c.catch == nil || !slices.Contains(c.catches, sig) {
		return false
	}
	select {
	case c.catch <- sig:
	default:
		// The applet has eight signals that it did not take yet.
	}
	return true
}

// signal returns the signal that ended the context, or 0.
func (c *appletControl) signal() int {
	if sc, ok := context.Cause(c.ctx).(*applet.SignalCause); ok {
		return int(sc.Signal)
	}
	return 0
}

// gate holds the applet while its job is stopped. It fails when a signal
// ended the context of the applet.
func (c *appletControl) gate() error {
	if c.ctx.Err() != nil {
		return errAppletKilled
	}
	if c.job != nil {
		if c.job.pauseCtx(c.ctx) != nil {
			return errAppletKilled
		}
	}
	return nil
}

// read reads p from the stream st. A descriptor that is not a regular file
// waits in poll, so that a stop of the job or the end of the context ends
// the wait, and no read stays blocked on the terminal while the shell
// reads it.
func (c *appletControl) read(st *appletStream, p []byte) (int, error) {
	if err := c.gate(); err != nil {
		return 0, err
	}
	if c.waker != nil && st.f.f != nil && st.polls() {
		// The bound holds even when poll wakes without end.
		for range 1 << 30 {
			ready, _ := pollInput(st.f.f, -1, c.waker)
			if err := c.gate(); err != nil {
				return 0, err
			}
			if ready {
				break
			}
		}
	}
	return st.f.r.Read(p)
}

// write writes p to the stream st. A write to a pipe with no reader ends
// the context with SIGPIPE, unless the shell ignores SIGPIPE (D49).
func (c *appletControl) write(st *appletStream, p []byte) (int, error) {
	if err := c.gate(); err != nil {
		return 0, err
	}
	n, err := st.f.w.Write(p)
	if err != nil && applet.IsPipe(err) && !c.pipeIgnored {
		c.cancel(&applet.SignalCause{Signal: applet.SIGPIPE})
	}
	return n, err
}

// polls reports whether a read of the stream waits in poll: whether its
// file is not a regular file.
func (st *appletStream) polls() bool {
	if st.poll == 0 {
		st.poll = 2
		if fi, err := st.f.f.Stat(); err == nil && fi.Mode()&fs.ModeType == 0 {
			st.poll = 1
		}
	}
	return st.poll == 2
}

// jobGate is the gate of an applet in a job (W128).
type jobGate struct {
	c *appletControl
}

// Stopped returns a channel that is closed while the job is stopped.
func (g jobGate) Stopped() <-chan struct{} {
	return g.c.job.stoppedCh()
}

// Wait waits while the job is stopped, until ctx ends.
func (g jobGate) Wait(ctx context.Context) error {
	return g.c.job.pauseCtx(ctx)
}

// Stop stops the job, as the key of a stop does: it stops the keeper,
// which stops the job, or the job itself when it has no keeper.
func (g jobGate) Stop() {
	j := g.c.job
	if j.keeper != nil {
		_ = sendSignal(j.keeper.Pid, sigTSTP)
		return
	}
	j.setStopped(sigTSTP)
}

// noStopGate is the gate of an applet that never stops, in a shell with
// job control that runs it outside a job.
type noStopGate struct{}

// Stopped returns nil, which never closes.
func (noStopGate) Stopped() <-chan struct{} { return nil }

// Wait returns at once.
func (noStopGate) Wait(context.Context) error { return nil }

// Stop does nothing.
func (noStopGate) Stop() {}

// gatedClock is the clock of an applet in a job. A sleep waits while the
// job is stopped, before and after it. The time of the stop counts, as it
// does for sleep of a program.
type gatedClock struct {
	inner applet.Clock
	c     *appletControl
}

// Now returns the time of the clock.
func (g gatedClock) Now() time.Time {
	return g.inner.Now()
}

// Sleep sleeps for d, and waits while the job is stopped.
func (g gatedClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := g.c.gate(); err != nil {
		return err
	}
	if err := g.inner.Sleep(ctx, d); err != nil {
		return err
	}
	return g.c.gate()
}
