//go:build unix && (!tinygo || linux)

package proc

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestWaitChange stops a child, makes it go on, and expects WaitChange to
// report each change and then the end.
func TestWaitChange(t *testing.T) {
	// The child ends only after the test closes w. The system forgets that a
	// child continued once the child ends.
	r, w := pipe(t)
	c := startChild(t, sh, []string{"sh", "-c", "kill -STOP $$; read -r x; exit 3"}, &Attr{Files: []*os.File{r, nil, nil}})
	st, err := c.p.WaitChange()
	if err != nil || !st.Stopped || st.Signal != syscall.SIGSTOP || st.Exited() {
		t.Fatalf("WaitChange = %v, %v, want a stop by SIGSTOP", st, err)
	}
	if err := syscall.Kill(c.p.Pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	st, err = c.p.WaitChange()
	if err != nil || !st.Continued {
		t.Fatalf("WaitChange = %v, %v, want a continue", st, err)
	}
	_ = w.Close()
	st, err = c.p.WaitChange()
	if err != nil || !st.Exited() || st.Code != 3 {
		t.Fatalf("WaitChange = %v, %v, want exit status 3", st, err)
	}
	c.waited = true
	noChildren(t)
}

// TestPollChange expects PollChange to give each change that WaitChange did not
// take, without a wait. A shell depends on two rules of the system here: the
// record of a continue is there when kill returns, and a new stop takes it away.
func TestPollChange(t *testing.T) {
	r, w := pipe(t)
	c := startChild(t, sh, []string{"sh", "-c", "kill -STOP $$; read -r x; exit 3"}, &Attr{Files: []*os.File{r, nil, nil}})
	kill := func(sig syscall.Signal) {
		if err := syscall.Kill(c.p.Pid, sig); err != nil {
			t.Fatal(err)
		}
	}
	none := func(when string) {
		if st, ok, err := c.p.PollChange(); ok || err != nil {
			t.Fatalf("PollChange %s = %v, %t, %v, want no change", when, st, ok, err)
		}
	}
	if st, err := c.p.WaitChange(); err != nil || !st.Stopped {
		t.Fatalf("WaitChange = %v, %v, want a stop", st, err)
	}
	none("after the stop")
	kill(syscall.SIGCONT)
	if st, ok, err := c.p.PollChange(); !ok || err != nil || !st.Continued {
		t.Fatalf("PollChange after SIGCONT = %v, %t, %v, want a continue", st, ok, err)
	}
	none("after the continue")
	kill(syscall.SIGSTOP)
	if st, err := c.p.WaitChange(); err != nil || !st.Stopped {
		t.Fatalf("WaitChange = %v, %v, want the second stop", st, err)
	}
	kill(syscall.SIGCONT)
	kill(syscall.SIGSTOP)
	for i := 0; ; i++ {
		st, err := c.p.WaitChange()
		if err != nil || i > 1 {
			t.Fatalf("WaitChange = %v, %v, want the third stop", st, err)
		}
		if st.Stopped {
			break
		}
	}
	none("after the third stop")
	kill(syscall.SIGCONT)
	_ = w.Close()
	if st := c.wait(t); st.Code != 3 {
		t.Errorf("Wait = %v, want exit status 3", st)
	}
	noChildren(t)
}

// TestWaitSkipsStops expects Wait to wait past a stop, for the end.
func TestWaitSkipsStops(t *testing.T) {
	c := startChild(t, sh, []string{"sh", "-c", "kill -STOP $$; exit 4"}, nil)
	go func() {
		// Send SIGCONT until the child ended. It is the test's own child.
		for range 100 {
			time.Sleep(20 * time.Millisecond)
			if syscall.Kill(c.p.Pid, syscall.SIGCONT) != nil {
				return
			}
		}
	}()
	if st := c.wait(t); st.Code != 4 {
		t.Errorf("Wait = %v, want exit status 4", st)
	}
}

// sigIgn reads the mask of ignored signals of the child that runs sh -c
// with the attributes attr, from /proc.
func sigIgn(t *testing.T, attr *Attr) uint64 {
	t.Helper()
	if _, err := os.Stat("/proc/self/status"); err != nil {
		t.Skip("no /proc")
	}
	r, w := pipe(t)
	attr.Files = []*os.File{nil, w, w}
	run(t, sh, []string{"sh", "-c", "grep SigIgn /proc/self/status"}, attr)
	out := strings.TrimSpace(read(t, r, w))
	_, hex, _ := strings.Cut(out, ":")
	n, err := strconv.ParseUint(strings.TrimSpace(hex), 16, 64)
	if err != nil {
		t.Fatalf("reading %q: %v", out, err)
	}
	return n
}

// TestIgnore expects the child to start with SIGINT and SIGQUIT ignored,
// through the starter under Go and through the spawner under TinyGo.
func TestIgnore(t *testing.T) {
	want := uint64(1)<<(syscall.SIGINT-1) | 1<<(syscall.SIGQUIT-1)
	got := sigIgn(t, &Attr{Ignore: []syscall.Signal{syscall.SIGINT, syscall.SIGQUIT}, Starter: self(t)})
	if got&want != want {
		t.Errorf("SigIgn = %x, want the bits %x", got, want)
	}
	if got := sigIgn(t, &Attr{}); got&want != 0 {
		t.Errorf("SigIgn without Ignore = %x, want neither bit of %x", got, want)
	}
}

// TestSetsid expects the child to lead a new session. getsid reads the
// session, as ps of macOS names no session ID and macOS has no /proc.
func TestSetsid(t *testing.T) {
	c := sleeper(t, &Attr{Setsid: true})
	sid, err := unix.Getsid(c.p.Pid)
	if runtime.GOOS == "openbsd" && err == unix.EPERM {
		// OpenBSD refuses to name the session of a process that is in
		// another session, which is what the test is after.
		return
	}
	if err != nil {
		t.Fatalf("reading the session of the child: %v", err)
	}
	if sid != c.p.Pid {
		t.Errorf("session of the child = %d, want its own, %d", sid, c.p.Pid)
	}
}

// TestKeeper starts a keeper, sends it two signals, expects them back, and
// expects the keeper to end with status 0 once it is released.
func TestKeeper(t *testing.T) {
	k, err := StartKeeper(&Attr{Starter: self(t), Setpgid: true})
	if err != nil {
		t.Fatal(err)
	}
	if pg, err := syscall.Getpgid(k.Pid); err != nil || pg != k.Pid {
		t.Errorf("the keeper is in group %d, %v, want %d", pg, err, k.Pid)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGUSR1} {
		got := sendUntil(t, k, sig)
		if got != sig {
			t.Errorf("the keeper sent %v, want %v", got, sig)
		}
	}
	if err := syscall.Kill(k.Pid, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if st, err := k.WaitChange(); err != nil || !st.Stopped {
		t.Errorf("WaitChange = %v, %v, want a stop", st, err)
	}
	_ = syscall.Kill(k.Pid, syscall.SIGCONT)
	k.Release()
	if st, err := k.Wait(); err != nil || st.Code != 0 || !st.Exited() {
		t.Errorf("the keeper ended with %v, %v, want exit status 0", st, err)
	}
	noChildren(t)
}

// sendUntil sends sig to the keeper until the keeper sends a signal back,
// as the keeper catches signals only once its runtime started.
func sendUntil(t *testing.T, k *Keeper, sig syscall.Signal) syscall.Signal {
	t.Helper()
	for range 100 {
		if err := syscall.Kill(k.Pid, sig); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-k.Signals:
			return got
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("the keeper sent nothing back for %v", sig)
	return 0
}

// TestStopsWithOtherWaiters waits for a child that stops many times while other
// goroutines wait for children that do not change. The kernel of FreeBSD can
// lose the wakeup of a thread in wait4 then, and WaitChange must still report
// each stop (W306).
func TestStopsWithOtherWaiters(t *testing.T) {
	stops := 1000
	if runtime.GOOS == "freebsd" {
		stops = 30000
	}
	r, w := pipe(t)
	var ended sync.WaitGroup
	for range 3 {
		c := startChild(t, sh, []string{"sh", "-c", "read -r x"}, &Attr{Files: []*os.File{r, nil, nil}})
		c.waited = true
		ended.Go(func() { _, _ = c.p.Wait() })
	}
	defer ended.Wait()
	defer w.Close()
	script := "i=0; while [ $i -lt " + strconv.Itoa(stops) + " ]; do i=$((i + 1)); kill -STOP $$; done"
	c := startChild(t, sh, []string{"sh", "-c", script}, &Attr{})
	c.waited = true
	var seen atomic.Int64
	done := make(chan error, 1)
	go func() {
		for {
			st, err := c.p.WaitChange()
			switch {
			case err != nil || !st.Stopped && !st.Continued:
				done <- err
				return
			case st.Stopped:
				seen.Add(1)
				_ = syscall.Kill(c.p.Pid, syscall.SIGCONT)
			}
		}
	}()
	for last := int64(-1); ; {
		select {
		case err := <-done:
			if err != nil || seen.Load() != int64(stops) {
				t.Errorf("WaitChange gave %d of %d stops, %v", seen.Load(), stops, err)
			}
			return
		case <-time.After(5 * time.Second):
			n := seen.Load()
			if n == last {
				_ = syscall.Kill(c.p.Pid, syscall.SIGKILL)
				<-done
				t.Fatalf("WaitChange does not report the stop after stop %d", n)
			}
			last = n
		}
	}
}
