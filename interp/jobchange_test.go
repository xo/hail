//go:build unix && (!tinygo || linux)

package interp

import (
	"io"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/proc"
)

// startStopped starts a program that leads a process group and stops itself, and
// returns it with the report of its stop. The end of the test ends it.
func startStopped(t *testing.T) (*proc.Process, proc.Status) {
	t.Helper()
	p, err := proc.Start("/bin/sh", []string{"sh", "-c", "kill -STOP $$; sleep 60"}, &proc.Attr{
		Env: os.Environ(), Files: []*os.File{nil, nil, nil}, Setpgid: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
		_, _ = p.Wait()
	})
	return p, nextChange(t, p)
}

// nextChange waits for the next change of p.
func nextChange(t *testing.T, p *proc.Process) proc.Status {
	t.Helper()
	st, err := p.WaitChange()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// jobShell returns a shell with job control.
func jobShell(t *testing.T) *Shell {
	t.Helper()
	sh := New(Config{Name: "bash", Dir: t.TempDir(), Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard})
	if err := sh.SetOption("monitor", true); err != nil {
		t.Fatal(err)
	}
	return sh
}

// TestOldStop gives a job a stop of its program after the shell sent SIGCONT to
// the job. The keeper of the job reported the stop first, and the shell acted on
// it before the waiter of the program did. The job must go on.
func TestOldStop(t *testing.T) {
	sh := jobShell(t)
	p, st := startStopped(t)
	if !st.Stopped {
		t.Fatalf("the program reports %v, want a stop", st)
	}
	j := newJob(jobAsync, "sh")
	j.pid, j.pgid = p.Pid, p.Pid
	pr := &program{pid: p.Pid, changed: make(chan struct{}, 1)}
	j.addProgram(pr)
	j.setStopped(sigSTOP)
	sh.continueJob(j)
	j.programChanged(p, pr, st)
	if stopped, _ := j.stopped(); stopped {
		t.Error("an old stop of the program stopped the job again")
	}
	if stopped, _, _ := pr.state(); stopped {
		t.Error("the program counts as stopped, and runs")
	}
}

// TestKeeperContinues gives a job the report that its keeper went on. When the
// shell sent the SIGCONT, a program of the job can be at its next stop already,
// and the job must stay stopped. When another process sent it, the job goes on.
func TestKeeperContinues(t *testing.T) {
	sh := jobShell(t)
	p, st := startStopped(t)
	j := newJob(jobAsync, "sh")
	j.pid, j.pgid, j.keeper = p.Pid, p.Pid, &proc.Keeper{Process: p}
	stopped := func(when string, want bool) {
		t.Helper()
		if got, _ := j.stopped(); got != want {
			t.Fatalf("%s: the job counts as stopped: %t, want %t", when, got, want)
		}
	}
	j.keeperChanged(st)
	stopped("after the stop of the keeper", true)
	sh.continueJob(j)
	stopped("after fg", false)
	st = nextChange(t, p)
	if !st.Continued {
		t.Fatalf("the keeper reports %v, want a continue", st)
	}
	j.setStopped(sigSTOP)
	j.keeperChanged(st)
	stopped("after the second stop of a program", true)
	for _, sig := range []syscall.Signal{syscall.SIGSTOP, syscall.SIGCONT} {
		if err := syscall.Kill(p.Pid, sig); err != nil {
			t.Fatal(err)
		}
		j.keeperChanged(nextChange(t, p))
	}
	stopped("after SIGCONT from another process", false)
}

// TestProgramContinues makes the programs of a stopped job go on with SIGCONT
// from another process. The job goes on when none of its programs is stopped.
func TestProgramContinues(t *testing.T) {
	j := newJob(jobAsync, "sh | sh")
	j.root = newSigQueue(0)
	var ps [2]*proc.Process
	var prs [2]*program
	for i := range ps {
		p, st := startStopped(t)
		ps[i], prs[i] = p, &program{pid: p.Pid, changed: make(chan struct{}, 1)}
		j.addProgram(prs[i])
		j.programChanged(p, prs[i], st)
	}
	for i, p := range ps {
		if stopped, _ := j.stopped(); !stopped {
			t.Fatalf("the job runs after %d of its 2 stopped programs went on", i)
		}
		if err := syscall.Kill(p.Pid, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
		j.programChanged(p, prs[i], nextChange(t, p))
	}
	if stopped, _ := j.stopped(); stopped {
		t.Error("the job is stopped, and its programs run")
	}
}
