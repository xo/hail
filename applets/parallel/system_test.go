//go:build unix && !tinygo

package parallel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// The tests of this file run parallel as a process of its own, with jobs in
// the shell of the system. They start it with os/exec, which starts no child
// under TinyGo. Named pipes order the jobs, so that no test depends on the
// speed of the host.

// longWaitTest is how long a test waits for something that must happen.
const longWaitTest = 60 * time.Second

// TestMain runs an applet in place of the tests for an argument such as
// --applet=parallel, as hail does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		if name, ok := strings.CutPrefix(os.Args[1], "--applet="); ok {
			args := append([]string{name}, os.Args[2:]...)
			switch name {
			case "parallel":
				applet.MainArgs(Parallel, args, true)
			case "sem":
				applet.MainArgs(Sem, args, true)
			case "args":
				// args writes each of its arguments as Go quotes it.
				for _, a := range os.Args[2:] {
					fmt.Println(strconv.Quote(a))
				}
				os.Exit(0)
			}
			os.Exit(125)
		}
	}
	os.Exit(m.Run())
}

// started is a run of parallel in a folder of its own.
type started struct {
	t        *testing.T
	dir      string
	cmd      *exec.Cmd
	out, err bytes.Buffer
	cancel   context.CancelFunc
}

// command returns the run of the applet name with the arguments args in the
// folder dir, which does not start yet.
func command(t *testing.T, dir, name string, args ...string) *started {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), longWaitTest)
	s := &started{t: t, dir: dir, cancel: cancel}
	s.cmd = exec.CommandContext(ctx, exe, append([]string{"--applet=" + name}, args...)...)
	s.cmd.Dir = dir
	s.cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir, "LC_ALL=C", "PARALLEL_SHELL=/bin/sh", "SELF=" + exe}
	s.cmd.Stdout, s.cmd.Stderr = &s.out, &s.err
	s.cmd.WaitDelay = longWaitTest
	t.Cleanup(cancel)
	return s
}

// start starts the run.
func (s *started) start() *started {
	s.t.Helper()
	if err := s.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	return s
}

// wait waits for the end of the run and returns its status, or 1000 and the
// number of the signal that ended it.
func (s *started) wait() int {
	s.t.Helper()
	err := s.cmd.Wait()
	if s.cmd.ProcessState == nil {
		s.t.Fatal(err)
	}
	ws := s.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ws.Signaled() {
		return 1000 + int(ws.Signal())
	}
	return ws.ExitStatus()
}

// check fails the test when the run did not end with the status and the
// output.
func (s *started) check(status int, out string) {
	s.t.Helper()
	got, stdout := s.wait(), s.out.String()
	if got == status && stdout == out {
		return
	}
	at := 0
	for at < min(len(stdout), len(out)) && stdout[at] == out[at] {
		at++
	}
	s.t.Fatalf("%q = %d with %d bytes of output and the errors %.2000q, want %d with %d bytes. From byte %d on, the output is %.200q, want %.200q",
		s.cmd.Args[1:], got, len(stdout), s.err.String(), status, len(out), at, stdout[at:], out[at:])
}

// gate makes the named pipe name in dir and holds it open until the test
// ends. A job waits with "read x < name", and each line that the test writes
// lets one job go on. The test opens the pipe before the jobs do, so no job
// can miss the writer.
func gate(t *testing.T, dir, name string) *os.File {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("this system makes no named pipe: %v", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Skipf("this system opens no named pipe for both: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// pass lets n jobs go on that wait at the gate f.
func pass(t *testing.T, f *os.File, n int) {
	t.Helper()
	if _, err := f.WriteString(strings.Repeat("\n", n)); err != nil {
		t.Fatal(err)
	}
}

// until calls ok until it returns true.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(longWaitTest); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long for %s", what)
}

// lines returns the lines of the file name, or nil.
func lines(name string) []string {
	b, _ := os.ReadFile(name)
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// noTemp fails the test when a temporary file is left in dir.
func noTemp(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, "par*")); len(left) > 0 {
		t.Errorf("temporary files are left: %q", left)
	}
}

// ended waits until the processes whose numbers the file name holds are gone.
func ended(t *testing.T, name string) {
	t.Helper()
	for _, l := range lines(name) {
		pid, err := strconv.Atoi(l)
		if err != nil {
			t.Fatal(err)
		}
		until(t, "the end of the job "+l, func() bool { return syscall.Kill(pid, 0) != nil })
	}
}

// numbers returns the lines from 1 to n.
func numbers(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintln(&b, i+1)
	}
	return b.String()
}

// TestManyJobs runs 1000 jobs, 40 at once, and checks that no output is
// mixed or lost. The modes after the first run fewer jobs, because the start
// of a shell is slow on some systems.
func TestManyJobs(t *testing.T) {
	for i, mode := range [][]string{{"--group"}, {"-k"}, {"--tag"}, {"-k", "--line-buffer"}, {"--line-buffer"}} {
		t.Run(strings.Join(mode, " "), func(t *testing.T) {
			n := 1000
			if i > 0 {
				n = 200
			}
			dir := t.TempDir()
			s := command(t, dir, "parallel", append(mode, "-j40", "echo a{}; echo b{}; echo e{} >&2; echo c{}")...)
			s.cmd.Stdin = strings.NewReader(numbers(n))
			if got := s.start().wait(); got != 0 {
				t.Fatalf("the status is %d: %.1000s", got, s.err.String())
			}
			out := strings.Split(strings.TrimSuffix(s.out.String(), "\n"), "\n")
			if len(out) != 3*n {
				t.Fatalf("%d lines, want %d", len(out), 3*n)
			}
			if got := strings.Count(s.err.String(), "\n"); got != n {
				t.Errorf("%d lines of errors, want %d", got, n)
			}
			seen := map[string]bool{}
			for i, l := range out {
				if mode[0] == "--tag" {
					n, rest, _ := strings.Cut(l, "\t")
					if rest[1:] != n {
						t.Fatalf("the tag of the line %q is wrong", l)
					}
					l = rest
				}
				seen[l] = true
				if len(mode) == 1 && mode[0] == "--line-buffer" {
					continue // the lines of the jobs mix
				}
				first := i - i%3
				_, number, _ := strings.Cut(out[first], "a")
				if want := "abc"[i%3:i%3+1] + number; l != want {
					t.Fatalf("the line %d is %q, want %q", i, l, want)
				}
				if mode[0] == "-k" && l[1:] != strconv.Itoa(i/3+1) {
					t.Fatalf("the line %d is %q, and the order is wrong", i, l)
				}
			}
			if len(seen) != 3*n {
				t.Errorf("%d different lines, want %d", len(seen), 3*n)
			}
			noTemp(t, dir)
		})
	}
}

// TestFullPipe reads the output of large jobs only after all of them wrote
// it. With --line-buffer, the jobs wait for the reader, which starts after all
// of them began.
func TestFullPipe(t *testing.T) {
	const size = 3 << 20
	for _, mode := range []string{"--group", "--line-buffer"} {
		t.Run(mode, func(t *testing.T) {
			s := command(t, t.TempDir(), "parallel", mode, "-k", "-j4", fmt.Sprintf("touch begin{}; dd if=/dev/zero bs=1024 count=%d 2>/dev/null | tr '\\0' {}; echo; touch end{}", size>>10), ":::", "1", "2", "3", "4")
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			s.cmd.Stdout = w
			s.start()
			_ = w.Close()
			names := "end*"
			if mode == "--line-buffer" {
				names = "begin*"
			}
			until(t, "the jobs", func() bool {
				done, _ := filepath.Glob(filepath.Join(s.dir, names))
				return len(done) == 4
			})
			out, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.wait(); got != 0 {
				t.Fatalf("the status is %d: %s", got, s.err.String())
			}
			var want bytes.Buffer
			for i := range 4 {
				want.Write(bytes.Repeat([]byte{byte('1' + i)}, size))
				want.WriteByte('\n')
			}
			if !bytes.Equal(out, want.Bytes()) {
				t.Errorf("%d bytes that are not the output of the jobs in their order", len(out))
			}
		})
	}
}

// TestLeftChild runs jobs that leave a child behind, which holds their
// output. parallel does not wait for it.
func TestLeftChild(t *testing.T) {
	for _, mode := range []string{"--group", "--line-buffer"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			g := gate(t, dir, "gate")
			s := command(t, dir, "parallel", mode, "-j1", "(read x < gate; echo x >> left; echo late) & echo {}; printf end", ":::", "1", "2")
			s.start().check(0, "1\nend2\nend")
			pass(t, g, 2)
			until(t, "the children", func() bool { return len(lines(filepath.Join(dir, "left"))) == 2 })
		})
	}
}

// TestTerminate sends a signal that ends parallel, and checks that it ends
// its jobs and leaves nothing.
func TestTerminate(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			if signal.Ignored(sig) {
				t.Skip("the tests started with the signal ignored, and parallel keeps that")
			}
			dir := t.TempDir()
			gate(t, dir, "gate")
			s := command(t, dir, "parallel", "-j2", `trap 'echo {} >> ended; exit 1' TERM; echo $$ >> begun; echo lost; read x < gate`, ":::", "1", "2", "3").start()
			until(t, "two jobs", func() bool { return len(lines(filepath.Join(dir, "begun"))) == 2 })
			if err := s.cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			s.check(255, "")
			// A trap runs after the read of the shell, which the signal
			// ends. Without the trap, the second step ends the job.
			if n := len(lines(filepath.Join(dir, "begun"))); n != 2 {
				t.Errorf("%d jobs began, want 2", n)
			}
			ended(t, filepath.Join(dir, "begun"))
			noTemp(t, dir)
		})
	}
}

// TestTerminateTwice sends SIGTERM to parallel while its job does not end by
// it. The second signal ends the job at once.
func TestTerminateTwice(t *testing.T) {
	dir := t.TempDir()
	s := command(t, dir, "parallel", "--term-seq", "TERM,600000", "trap 'echo x > got' TERM; echo $$ > begun; mv begun up; while :; do sleep 0.02; done; :", ":::", "1").start()
	exists := func(name string) func() bool {
		return func() bool {
			_, err := os.Stat(filepath.Join(dir, name))
			return err == nil
		}
	}
	until(t, "the job", exists("up"))
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	until(t, "the first signal", exists("got"))
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	s.check(255, "")
	ended(t, filepath.Join(dir, "up"))
}

// TestHangup sends SIGHUP. The jobs that run end as usual, and no other job
// starts. SIGUSR1 lists the jobs.
func TestHangup(t *testing.T) {
	dir := t.TempDir()
	g := gate(t, dir, "gate")
	s := command(t, dir, "parallel", "-k", "-j2", "echo {} >> begun; read x < gate; echo {}", ":::", "1", "2", "3")
	errs, err := os.Create(filepath.Join(dir, "errs"))
	if err != nil {
		t.Fatal(err)
	}
	defer errs.Close()
	s.cmd.Stderr = errs
	s.start()
	said := func(text string) func() bool {
		return func() bool {
			b, _ := os.ReadFile(errs.Name())
			return strings.Contains(string(b), text)
		}
	}
	// parallel catches the signals before its first job starts, and a signal
	// that comes before that ends it.
	until(t, "both jobs", func() bool { return len(lines(filepath.Join(dir, "begun"))) == 2 })
	until(t, "the list of both jobs", func() bool {
		_ = s.cmd.Process.Signal(syscall.SIGUSR1)
		return said("; echo 1\n")() && said("; echo 2\n")()
	})
	if err := s.cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	until(t, "the message", said("parallel: SIGHUP received. No new jobs will be started.\nparallel: Waiting for these 2 jobs to finish. Send SIGTERM to stop now.\n"))
	pass(t, g, 2)
	s.check(0, "1\n2\n")
}

// TestHaltNow ends the other jobs when one fails.
func TestHaltNow(t *testing.T) {
	dir := t.TempDir()
	gate(t, dir, "gate")
	begin := gate(t, dir, "begin")
	s := command(t, dir, "parallel", "-j2", "--halt", "now,fail=1", "--joblog", "log", "if [ {} = 1 ]; then read x < gate; else read x < begin; exit 7; fi", ":::", "1", "2", "3")
	pass(t, begin, 1)
	s.start()
	s.check(7, "")
	if l := lines(filepath.Join(dir, "log")); len(l) != 2 || !strings.HasPrefix(l[1], "2\t") {
		t.Errorf("the log is %q", l)
	}
}

// TestTimeout ends a job that takes too long, and tries it again. The job
// waits without end, so that no other time counts.
func TestTimeout(t *testing.T) {
	dir := t.TempDir()
	gate(t, dir, "gate")
	s := command(t, dir, "parallel", "--timeout", "0.2", "--retries", "2", "--joblog", "log", "read x < gate; echo {}", ":::", "1")
	s.start().check(1, "")
	const warning = "parallel: Warning: This job was killed because it timed out:\n"
	if n := strings.Count(s.err.String(), warning); n != 2 {
		t.Errorf("%d warnings, want 2: %q", n, s.err.String())
	}
	for _, l := range lines(filepath.Join(dir, "log"))[1:] {
		if f := strings.Split(l, "\t"); f[6] != "-1" || f[7] != "15" {
			t.Errorf("the line of the log is %q", l)
		}
	}
}

// TestResume runs the jobs that a log does not hold, and then those that
// failed.
func TestResume(t *testing.T) {
	dir := t.TempDir()
	run := func(status int, out string, args ...string) {
		t.Helper()
		command(t, dir, "parallel", append([]string{"-k", "--joblog", "log"}, args...)...).start().check(status, out)
	}
	run(1, "0\n1\n", "echo {}; exit {}", ":::", "0", "1")
	run(0, "2\n", "--resume", "echo", ":::", "0", "1", "2")
	run(0, "1\n3\n", "--resume-failed", "echo", ":::", "0", "1", "2", "3")
	run(0, "", "--resume-failed", "echo", ":::", "0", "1", "2", "3")
	run(1, "x\n", "echo x; test -e ok #", ":::", "1")
	if err := os.WriteFile(filepath.Join(dir, "ok"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run(0, "x\n", "--retry-failed")
	run(0, "", "--retry-failed")
}

// TestInput checks what the jobs of --pipe do with their input: one that
// reads all, one that reads little, and one that never opens its pipe.
func TestInput(t *testing.T) {
	data := numbers(200000)
	for _, tt := range []struct {
		args   []string
		status int
		out    string
	}{
		{[]string{"--pipe", "-k", "--block", "30k", "cat"}, 0, data},
		{[]string{"--pipe", "-k", "--block", "30k", "--cat", "cat {}"}, 0, data},
		{[]string{"--pipe", "-k", "--block", "30k", "--fifo", "cat {}"}, 0, data},
		{[]string{"--pipe", "-k", "--block", "30k", "-j1", "--line-buffer", "cat"}, 0, data},
		{[]string{"--pipe", "-k", "--block", "300k", "--fifo", "echo {#}"}, 0, numbers(5)},
		// A job that leaves a part of its block fails. Each block is larger than
		// a pipe.
		{[]string{"--pipe", "-k", "--block", "650k", "head -n1 > /dev/null; echo {#}"}, 2, numbers(2)},
		{[]string{"-a", "data", "--pipe-part", "-k", "--block", "30k", "cat"}, 0, data},
		{[]string{"-a", "data", "--pipe-part", "-k", "--block", "-3", "-j2", "cat"}, 0, data},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "data"), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			s := command(t, dir, "parallel", tt.args...)
			if tt.args[0] == "--pipe" {
				s.cmd.Stdin = strings.NewReader(data)
			}
			s.start().check(tt.status, tt.out)
			noTemp(t, dir)
		})
	}
}

// TestBrokenOutput ends the jobs when nobody reads the output.
func TestBrokenOutput(t *testing.T) {
	dir := t.TempDir()
	gate(t, dir, "gate")
	s := command(t, dir, "parallel", "-j2", "if [ {} = 1 ]; then read x < gate; fi; echo {}", ":::", "1", "2", "3")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	s.cmd.Stdout = w
	s.start()
	_ = w.Close()
	if got := s.wait(); got != 1000+int(syscall.SIGPIPE) {
		t.Errorf("the status is %d with the errors %q", got, s.err.String())
	}
}

// TestSlots checks that no more jobs than -j run at once, and that a file of
// -j can change the number.
func TestSlots(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "jobs"), []byte("3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := command(t, dir, "parallel", "-j", "jobs", "echo $PARALLEL_JOBSLOT {%}; :", "::::", "-")
	s.cmd.Stdin = strings.NewReader(numbers(100))
	if got := s.start().wait(); got != 0 {
		t.Fatalf("the status is %d: %s", got, s.err.String())
	}
	for l := range strings.Lines(s.out.String()) {
		if l != "1 1\n" && l != "2 2\n" && l != "3 3\n" {
			t.Errorf("the slots of a job are %q", l)
		}
	}
}

// TestSem checks that sem runs no more commands than -j at once, that --wait
// waits, and that the end of a process gives its slot back.
func TestSem(t *testing.T) {
	dir := t.TempDir()
	// Each command in the background waits at the gate.
	g := gate(t, dir, "gate")
	release := sync.OnceFunc(func() { pass(t, g, 2) })
	defer release()
	sem := func(status int, args ...string) {
		t.Helper()
		s := command(t, dir, "sem", append([]string{"--id", "x"}, args...)...)
		// The command in the background keeps the files of sem.
		s.cmd.Stdout, s.cmd.Stderr = nil, nil
		if got := s.start().wait(); got != status {
			t.Fatalf("sem %q = %d, want %d", args, got, status)
		}
	}
	begun := func() []string { return lines(filepath.Join(dir, "begun")) }
	sem(0, "-j2", "echo $PPID >> begun; read x < gate; echo done >> ended")
	sem(0, "-j2", "echo $PPID >> begun; read x < gate; echo done >> ended")
	until(t, "two commands", func() bool { return len(begun()) == 2 })
	sem(1, "-j2", "--st", "-0.05", "echo no >> begun")
	sem(0, "-j2", "--st", "0.05", "--fg", "echo stolen >> begun")
	if b := begun(); len(b) != 3 || b[2] != "stolen" {
		t.Fatalf("the commands are %q", b)
	}
	// The kernel drops the lock of a process that dies.
	pid, err := strconv.Atoi(begun()[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	sem(3, "-j2", "--fg", "exit 3")
	release()
	sem(0, "--wait")
	ended := func() []string { return lines(filepath.Join(dir, "ended")) }
	if e := ended(); e[0] != "done" {
		t.Errorf("--wait did not wait: %q", e)
	}
	// The shell of the process that died goes on, and no lock tells when it
	// ends. The pipe must stay until then.
	until(t, "the second command", func() bool { return len(ended()) == 2 })
}
