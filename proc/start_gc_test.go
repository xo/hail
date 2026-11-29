//go:build unix && (!tinygo || linux)

package proc

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// TestStartWhileCollecting starts many children in process groups of their
// own while another goroutine allocates without end, so that the collector
// runs during the forks. Under TinyGo, the spawner once allocated while it
// blocked every signal, and the collector then waited for that thread
// forever: the process hung in about 1 run in 30 of an interactive shell
// that started a job.
func TestStartWhileCollecting(t *testing.T) {
	var stop atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		var keep [][]byte
		for !stop.Load() {
			keep = append(keep, make([]byte, 4096))
			if len(keep) > 256 {
				keep = nil
				runtime.GC()
			}
		}
	}()
	defer func() {
		stop.Store(true)
		<-done
	}()
	finished := make(chan error, 1)
	go func() {
		for range 200 {
			p, err := Start(sh, []string{sh, "-c", ":"}, &Attr{Setpgid: true})
			if err != nil {
				finished <- err
				return
			}
			if _, err := p.Wait(); err != nil {
				finished <- err
				return
			}
		}
		finished <- nil
	}()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Minute):
		t.Fatal("the children did not start within 2 minutes")
	}
}
