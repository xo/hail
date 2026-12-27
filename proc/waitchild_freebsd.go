//go:build !tinygo

package proc

import (
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// firstPause is the time to the second look at a child after SIGCHLD, and
	// each pause after it is two times as long. lastPause is the longest one.
	firstPause = 50 * time.Microsecond
	lastPause  = 500 * time.Millisecond
)

// waitChild is wait4(2). It never blocks in the system call.
//
// The kernel of FreeBSD 14.5 can lose the wakeup of a thread that waits in
// wait4 while another thread of the process waits there too. The flag of the
// process that says "a child changed" is one for all threads. A thread clears it
// as it starts to look at its child, and another thread, which looked before the
// change and is about to sleep, then sleeps with the change in place. SIGCHLD
// still arrives, and a call with WNOHANG gives the change (W306).
//
// So waitChild asks with WNOHANG after each SIGCHLD. The kernel can send SIGCHLD
// for a stop shortly before wait4 can give it, so waitChild asks again after
// pauses that grow.
func waitChild(pid int, ws *syscall.WaitStatus, options int, ru *syscall.Rusage) (int, error) {
	if options&unix.WNOHANG != 0 {
		return retryWait4(pid, ws, options, ru)
	}
	pause := firstPause
	t := time.NewTimer(pause)
	defer t.Stop()
	for {
		// The channel comes before the look at the child, so that a change
		// after the look closes it.
		changed := children.next()
		got, err := retryWait4(pid, ws, options|unix.WNOHANG, ru)
		if got != 0 || err != nil {
			return got, err
		}
		select {
		case <-changed:
			pause = firstPause
			t.Reset(pause)
		case <-t.C:
			if pause < lastPause {
				pause *= 2
				t.Reset(pause)
			}
		}
	}
}

// children tells each waitChild that a child changed.
var children childWatch

// childWatch catches SIGCHLD from the first waitChild until the process ends.
// One handler serves all of them. With signal.Notify and signal.Stop for each
// change, 1000 stops took up to 17 seconds under load. They take about half a
// second with one handler.
type childWatch struct {
	start sync.Once
	mu    sync.Mutex
	// changed closes at the next SIGCHLD, and a new channel replaces it.
	changed chan struct{}
}

// next returns a channel that closes at the next SIGCHLD.
func (w *childWatch) next() <-chan struct{} {
	w.start.Do(func() {
		w.changed = make(chan struct{})
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGCHLD)
		go w.watch(sigs)
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.changed
}

// watch closes changed after each signal of sigs.
func (w *childWatch) watch(sigs <-chan os.Signal) {
	for range sigs {
		w.mu.Lock()
		close(w.changed)
		w.changed = make(chan struct{})
		w.mu.Unlock()
	}
}

// retryWait4 calls wait4 again after a signal interrupts it.
func retryWait4(pid int, ws *syscall.WaitStatus, options int, ru *syscall.Rusage) (int, error) {
	for {
		got, err := syscall.Wait4(pid, ws, options, ru)
		if !errors.Is(err, syscall.EINTR) {
			return got, err
		}
	}
}
