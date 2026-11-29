//go:build unix && (!tinygo || linux)

package interp

import (
	"io"
	"slices"
	"syscall"
	"testing"
)

// TestFlushSignals checks that flushSignals gives the shell at the top each
// signal that waits on the channel of a trap in the receiver of signals,
// before it returns. A program can send hail a signal and end, and the
// shell then sees the signal before the next command, as bash does. hail
// once saw the end of the program first, and ran the trap late or not at
// all.
func TestFlushSignals(t *testing.T) {
	sh := New(Config{Name: "bash", Stdout: io.Discard, Stderr: io.Discard, Dir: "/"})
	sh.HandleSignals()
	defer sh.fam.hub.stop()
	if status := sh.RunString("trap 'echo usr1' USR1"); status != 0 {
		t.Fatalf("trap ended with status %d", status)
	}
	h := sh.fam.hub
	h.mu.Lock()
	ch := h.caught[syscall.SIGUSR1]
	h.mu.Unlock()
	if ch == nil {
		t.Fatal("the receiver of signals does not catch SIGUSR1 after trap")
	}
	want := []int{int(syscall.SIGUSR1)}
	for i := range 100 {
		ch <- syscall.SIGUSR1
		sh.flushSignals()
		if got := sh.pending.take(); !slices.Equal(got, want) {
			t.Fatalf("run %d: the queue holds %v after flushSignals, want %v", i, got, want)
		}
	}
}
