package proc

import (
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestStatHandles checks the readers of the file stat of a thread and of the
// file status, and signalMask.
func TestStatHandles(t *testing.T) {
	const stat = "42 (%n) %s 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 0 16384 0 0\n"
	term, usr1 := uint64(1<<14), uint64(1<<9)
	tests := []struct {
		name, state string
		want        uint64
		exp         bool
	}{
		{"hail", "R", term, true},
		{"hail", "R", usr1 | term, true},
		{"hail", "R", usr1, false},
		{"hail", "D", term, true},
		{"hail", "S", term, false},
		{"hail", "T", term, false},
		{"a) S 1 (b", "R", term, true},
	}
	for _, test := range tests {
		b := strings.NewReplacer("%n", test.name, "%s", test.state).Replace(stat)
		if got := statHandles([]byte(b), test.want); got != test.exp {
			t.Errorf("%q with %#x = %v, want %v", b, test.want, got, test.exp)
		}
	}
	for _, s := range []string{"", "42", "42 (hail)", "42 (hail) R 1 2"} {
		if statHandles([]byte(s), term) {
			t.Errorf("%q = true, want false", s)
		}
	}
	// The first signals are at the end of a longer set.
	for s, want := range map[string]uint64{"": 0, "0000000000004200": 0x4200, "ffffffffffffffff0000000000000002": 2} {
		if got := signalMask([]byte(s)); got != want {
			t.Errorf("the set %q = %#x, want %#x", s, got, want)
		}
	}
	if n := len(threadIDs()); n < 1 {
		t.Errorf("the process has %d threads, want at least 1", n)
	}
	// SIGTERM waits for the process, and the main thread blocks SIGUSR1.
	const status = "Name:\thail\nThreads:\t9\nSigPnd:\t0000000000000000\nShdPnd:\t0000000000004200\nSigBlk:\t0000000000000200\n"
	for want, holds := range map[uint64]bool{term: true, usr1: false, term | usr1: true, 1: false} {
		if n, got := readSignalStatus([]byte(status), want); n != 9 || got != holds {
			t.Errorf("the status with %#x = %d threads and %v, want 9 and %v", want, n, got, holds)
		}
	}
	if n, holds := readSignalStatus(nil, term); n != 0 || holds {
		t.Errorf("an empty status = %d threads and %v, want 0 and false", n, holds)
	}
}

// TestSettleThreads checks that SettleSignals finds new threads, and forgets
// those that ended.
func TestSettleThreads(t *testing.T) {
	if runtime.Compiler == "tinygo" {
		t.Skip("a goroutine that ends with its thread locked does not end the thread under TinyGo")
	}
	for range 3 {
		var ready, done sync.WaitGroup
		release := make(chan struct{})
		var tids [8]int
		for i := range tids {
			ready.Add(1)
			done.Go(func() {
				// The thread ends with the goroutine, because it stays locked.
				runtime.LockOSThread()
				tids[i] = unix.Gettid()
				ready.Done()
				<-release
			})
		}
		ready.Wait()
		SettleSignals(syscall.SIGTERM)
		settle.mu.Lock()
		for _, tid := range tids {
			if _, ok := settle.threads[strconv.Itoa(tid)]; !ok {
				t.Errorf("no file for the thread %d", tid)
			}
		}
		settle.mu.Unlock()
		close(release)
		done.Wait()
	}
	// A thread ends a little after its goroutine.
	deadline := time.Now().Add(10 * time.Second)
	for {
		SettleSignals(syscall.SIGTERM)
		settle.mu.Lock()
		open := len(settle.threads)
		settle.mu.Unlock()
		if n := len(threadIDs()); open <= n {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("%d files are open for %d threads", open, n)
		}
		time.Sleep(time.Millisecond)
	}
}

// TestSettleSignals checks that a signal from another process is in its
// channel after SettleSignals and signal.Stop.
func TestSettleSignals(t *testing.T) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR2)
	defer signal.Stop(ch)
	const runs = 200
	late := 0
	for range runs {
		p, err := Start("/bin/sh", []string{"sh", "-c", "kill -USR2 $PPID"}, &Attr{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Wait(); err != nil {
			t.Fatal(err)
		}
		SettleSignals(syscall.SIGUSR2)
		idle := make(chan os.Signal, 1)
		signal.Notify(idle, syscall.SIGUSR2)
		signal.Stop(idle)
		if len(ch) == 0 && runtime.Compiler == "tinygo" {
			// os/signal can still be on its way to ch.
			time.Sleep(settleWait)
		}
		if len(ch) == 0 {
			late++
		}
		<-ch
	}
	if late != 0 {
		t.Errorf("%d of %d signals were late", late, runs)
	}
}

// BenchmarkSettleSignals measures the cost after each program.
func BenchmarkSettleSignals(b *testing.B) {
	for b.Loop() {
		SettleSignals(syscall.SIGTERM, syscall.SIGUSR1)
	}
}
