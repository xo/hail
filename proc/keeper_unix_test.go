//go:build unix

package proc

import (
	"syscall"
	"testing"
	"time"
)

// TestKeeperFlush sends a signal to a keeper and flushes it at once. The keeper
// must send the signal before the 0 that answers the flush.
func TestKeeperFlush(t *testing.T) {
	k, err := StartKeeper(&Attr{Starter: self(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		k.Release()
		_, _ = k.Wait()
	})
	next := func() syscall.Signal {
		select {
		case sig := <-k.Signals:
			return sig
		case <-time.After(10 * time.Second):
			t.Fatal("the keeper does not answer")
			return 0
		}
	}
	const runs = 1000
	late := 0
	for range runs {
		if err := syscall.Kill(k.Pid, syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := k.Flush(); err != nil {
			t.Fatal(err)
		}
		if first := next(); first == 0 {
			late++
		}
		next()
	}
	if late != 0 {
		t.Errorf("the keeper answered %d of %d flushes before it sent the signal", late, runs)
	}
}
