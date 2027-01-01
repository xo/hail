//go:build unix && (!tinygo || linux)

package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// sh is the shell that most tests run. Every Unix system has it.
const sh = "/bin/sh"

// helperArg, as the first argument of the test binary, makes the binary a
// helper instead of a test. The helper writes to descriptors that a shell
// cannot name, such as 12, and reads its own environment.
const helperArg = "proc-test-helper"

// TestMain runs the starter or the helper when the first argument asks for
// one, and the tests otherwise.
func TestMain(m *testing.M) {
	// The binary is also the starter of the tests of starter_test.go.
	RunStarter(os.Args)
	if len(os.Args) > 3 && os.Args[1] == helperArg && os.Args[2] == "dropids" {
		syscall.Exit(dropIDsHelper(os.Args[3]))
	}
	if len(os.Args) > 1 && os.Args[1] == helperArg {
		// syscall.Exit skips the end of the race detector, which waits one
		// second.
		syscall.Exit(helper(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// helper runs the commands of args, in order:
//
//	write FD TEXT   writes TEXT to descriptor FD
//	env FD          writes each "KEY=value" of its environment to FD, one a line
//	probe FD OUT    writes "FD:open" or "FD:closed" to OUT
//	null FD OUT     writes "FD:null" when FD is /dev/null, and "FD:other" when not
//	exec ARG...     calls Exec with the arguments of a starter (exec_test.go)
//
// It returns 0, or 2 for a bad command, or 3 when a write fails.
func helper(args []string) int {
	write := func(fd int, s string) bool {
		_, err := syscall.Write(fd, []byte(s))
		return err == nil
	}
	for len(args) > 0 {
		switch {
		case args[0] == "write" && len(args) >= 3:
			fd, _ := strconv.Atoi(args[1])
			if !write(fd, args[2]) {
				return 3
			}
			args = args[3:]
		case args[0] == "env" && len(args) >= 2:
			fd, _ := strconv.Atoi(args[1])
			for _, kv := range os.Environ() {
				if !write(fd, kv+"\n") {
					return 3
				}
			}
			args = args[2:]
		case args[0] == "probe" && len(args) >= 3:
			fd, _ := strconv.Atoi(args[1])
			out, _ := strconv.Atoi(args[2])
			state := "open"
			var st syscall.Stat_t
			if err := syscall.Fstat(fd, &st); err != nil {
				state = "closed"
			}
			if !write(out, fmt.Sprintf("%d:%s\n", fd, state)) {
				return 3
			}
			args = args[3:]
		case args[0] == "null" && len(args) >= 3:
			fd, _ := strconv.Atoi(args[1])
			out, _ := strconv.Atoi(args[2])
			state := "other"
			var st, null syscall.Stat_t
			if syscall.Fstat(fd, &st) == nil && syscall.Stat(os.DevNull, &null) == nil && st.Rdev == null.Rdev && st.Mode&syscall.S_IFMT == syscall.S_IFCHR {
				state = "null"
			}
			if !write(out, fmt.Sprintf("%d:%s\n", fd, state)) {
				return 3
			}
			args = args[3:]
		case args[0] == "exec":
			return helperExec(args[1:])
		default:
			return 2
		}
	}
	return 0
}

// self gives the path of the test binary, to run it as the helper.
func self(t *testing.T) string {
	t.Helper()
	if p, err := os.Executable(); err == nil {
		return p
	}
	p, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("finding the test binary: %v", err)
	}
	return p
}

// testChild is a process that a test started. Its cleanup kills it and waits
// for it, unless the test waited for it already.
type testChild struct {
	p      *Process
	waited bool
}

// startChild starts path and makes sure that the test leaves no process behind.
func startChild(t *testing.T, path string, argv []string, attr *Attr) *testChild {
	t.Helper()
	p, err := Start(path, argv, attr)
	if err != nil {
		t.Fatalf("Start(%q, %q) = %v", path, argv, err)
	}
	c := &testChild{p: p}
	t.Cleanup(func() {
		if !c.waited {
			_ = syscall.Kill(p.Pid, syscall.SIGKILL)
			_, _ = p.Wait()
		}
	})
	return c
}

// wait waits for the child.
func (c *testChild) wait(t *testing.T) Status {
	t.Helper()
	c.waited = true
	st, err := c.p.Wait()
	if err != nil {
		t.Fatalf("Wait() = %v", err)
	}
	return st
}

// run starts path, waits for it and gives its status.
func run(t *testing.T, path string, argv []string, attr *Attr) Status {
	t.Helper()
	return startChild(t, path, argv, attr).wait(t)
}

// pipe makes a pipe that the test closes at its end.
func pipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("making a pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	return r, w
}

// read closes each write end in ws, so that only the child holds them, and
// reads r to its end.
func read(t *testing.T, r *os.File, ws ...*os.File) string {
	t.Helper()
	for _, w := range ws {
		_ = w.Close()
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("reading the pipe: %v", err)
	}
	return string(b)
}

// noChildren makes sure that the test process has no child, not even a
// zombie.
func noChildren(t *testing.T) {
	t.Helper()
	var ws unix.WaitStatus
	pid, err := unix.Wait4(-1, &ws, unix.WNOHANG, nil)
	if !errors.Is(err, syscall.ECHILD) {
		t.Errorf("wait4(-1, WNOHANG) = %d, %v, want ECHILD: a child stayed behind", pid, err)
	}
}

func TestExitStatus(t *testing.T) {
	tests := []struct {
		script string
		code   int
		str    string
	}{
		{"exit 0", 0, "exit status 0"},
		{"exit 1", 1, "exit status 1"},
		{"exit 42", 42, "exit status 42"},
	}
	for _, test := range tests {
		t.Run(test.script, func(t *testing.T) {
			st := run(t, sh, []string{"sh", "-c", test.script}, nil)
			if st.Code != test.code || !st.Exited() || st.Signal != nil {
				t.Errorf("status = %+v, want exit status %d", st, test.code)
			}
			if s := st.String(); s != test.str {
				t.Errorf("String() = %q, want %q", s, test.str)
			}
		})
	}
}

func TestSignal(t *testing.T) {
	// The sh of OpenBSD catches SIGTERM, and exits with 143.
	st := run(t, sh, []string{"sh", "-c", "kill -KILL $$"}, nil)
	if st.Exited() || st.Signal != syscall.SIGKILL || st.Code != -1 {
		t.Errorf("status = %+v, want the signal SIGKILL", st)
	}
	if s, want := st.String(), "signal: killed"; s != want {
		t.Errorf("String() = %q, want %q", s, want)
	}
}

// TestArgv0 gives the child an argv[0] longer than its path, which the
// package syscall drops on FreeBSD, and proc keeps through the starter.
//
// The child reads /dev/null. The sh of macOS is bash 3.2, which under a
// name other than sh reads ~/.bashrc when it thinks that sshd started it:
// when getpeername of its standard input gives no error that says that it
// is no socket. A closed descriptor gives EBADF, which bash reads as a
// socket. The ~/.bashrc of the runners of GitHub runs brew, which fails
// without HOME.
func TestArgv0(t *testing.T) {
	r, w := pipe(t)
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = null.Close() })
	run(t, sh, []string{"custom-name", "-c", `printf '%s\n' "$0"`}, &Attr{Files: []*os.File{null, w, w}, Starter: self(t)})
	if got, want := read(t, r, w), "custom-name\n"; got != want {
		t.Errorf("$0 = %q, want %q", got, want)
	}
}

func TestEnv(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want string
	}{
		{"nil", nil, ""},
		{"empty", []string{}, ""},
		{"exact", []string{"A=1", "B=two words", "C="}, "A=1\nB=two words\nC=\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r, w := pipe(t)
			st := run(t, self(t), []string{"helper", helperArg, "env", "1"}, &Attr{Env: test.env, Files: []*os.File{nil, w, w}})
			got := read(t, r, w)
			if st.Code != 0 {
				t.Fatalf("status = %v, output %q", st, got)
			}
			if got != test.want {
				t.Errorf("environment = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDir(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r, w := pipe(t)
	run(t, sh, []string{"sh", "-c", "pwd -P"}, &Attr{Dir: dir, Files: []*os.File{nil, w, w}})
	if got := strings.TrimSpace(read(t, r, w)); got != dir {
		t.Errorf("directory = %q, want %q", got, dir)
	}
}

func TestDirMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	_, err := Start(sh, []string{"sh", "-c", "true"}, &Attr{Dir: dir})
	if !errors.Is(err, syscall.ENOENT) {
		t.Errorf("Start = %v, want an error that wraps ENOENT", err)
	}
	noChildren(t)
}

func TestStdio(t *testing.T) {
	const script = `read line; echo "out $line"; echo "err $line" >&2`
	t.Run("in order", func(t *testing.T) {
		inR, inW := pipe(t)
		outR, outW := pipe(t)
		errR, errW := pipe(t)
		c := startChild(t, sh, []string{"sh", "-c", script}, &Attr{Files: []*os.File{inR, outW, errW}})
		_ = inR.Close()
		_, _ = io.WriteString(inW, "hello\n")
		_ = inW.Close()
		out := read(t, outR, outW)
		errOut := read(t, errR, errW)
		c.wait(t)
		if out != "out hello\n" || errOut != "err hello\n" {
			t.Errorf("output = %q and %q, want %q and %q", out, errOut, "out hello\n", "err hello\n")
		}
	})
	t.Run("swapped", func(t *testing.T) {
		// Files {r, w2, w1}: the child writes its output to the second pipe
		// and its errors to the first.
		inR, inW := pipe(t)
		r1, w1 := pipe(t)
		r2, w2 := pipe(t)
		c := startChild(t, sh, []string{"sh", "-c", script}, &Attr{Files: []*os.File{inR, w2, w1}})
		_ = inR.Close()
		_, _ = io.WriteString(inW, "x\n")
		_ = inW.Close()
		got1 := read(t, r1, w1)
		got2 := read(t, r2, w2)
		c.wait(t)
		if got1 != "err x\n" || got2 != "out x\n" {
			t.Errorf("pipes = %q and %q, want %q and %q", got1, got2, "err x\n", "out x\n")
		}
	})
}

func TestExtraFile(t *testing.T) {
	r1, w1 := pipe(t)
	r3, w3 := pipe(t)
	run(t, sh, []string{"sh", "-c", "echo three >&3; echo one"}, &Attr{Files: []*os.File{nil, w1, w1, w3}})
	if got := read(t, r3, w3); got != "three\n" {
		t.Errorf("descriptor 3 = %q, want %q", got, "three\n")
	}
	if got := read(t, r1, w1); got != "one\n" {
		t.Errorf("descriptor 1 = %q, want %q", got, "one\n")
	}
}

// TestRemap gives the child descriptors in an order that a naive loop of
// dup2 gets wrong. Each pipe of the test has a number of its own, and the
// helper writes to the numbers that it gets as arguments.
func TestRemap(t *testing.T) {
	t.Run("swap", func(t *testing.T) {
		r1, w1 := pipe(t)
		r2, w2 := pipe(t)
		a, b := int(w1.Fd()), int(w2.Fd())
		if a > b {
			r1, w1, r2, w2 = r2, w2, r1, w1
			a, b = b, a
		}
		// Descriptor a of the child gets the pipe that is b in the test,
		// and b gets a. Files[b] is below b, and a loop of dup2 in order
		// overwrites a before it copies a to b.
		files := make([]*os.File, b+1)
		files[a], files[b] = w2, w1
		st := run(t, self(t), []string{"helper", helperArg,
			"write", strconv.Itoa(a), "to a",
			"write", strconv.Itoa(b), "to b"}, &Attr{Files: files})
		gotA, gotB := read(t, r2, w2), read(t, r1, w1)
		if st.Code != 0 || gotA != "to a" || gotB != "to b" {
			t.Errorf("status %v, descriptor a = %q, b = %q, want %q and %q", st, gotA, gotB, "to a", "to b")
		}
	})
	t.Run("same number", func(t *testing.T) {
		// os.Pipe sets FD_CLOEXEC. The descriptor stays open in the child
		// only when Start clears it.
		r, w := pipe(t)
		n := int(w.Fd())
		files := make([]*os.File, n+1)
		files[n] = w
		st := run(t, self(t), []string{"helper", helperArg, "write", strconv.Itoa(n), "kept"}, &Attr{Files: files})
		if got := read(t, r, w); st.Code != 0 || got != "kept" {
			t.Errorf("status %v, descriptor %d = %q, want %q", st, n, got, "kept")
		}
	})
	t.Run("one file twice", func(t *testing.T) {
		r, w := pipe(t)
		st := run(t, self(t), []string{"helper", helperArg, "write", "4", "four ", "write", "7", "seven"},
			&Attr{Files: []*os.File{nil, nil, nil, nil, w, nil, nil, w}})
		if got := read(t, r, w); st.Code != 0 || got != "four seven" {
			t.Errorf("status %v, pipe = %q, want %q", st, got, "four seven")
		}
	})
}

// TestErrorPipeOnTarget gives Files many entries, so that the error pipe of
// Start is made on a number that Files names. Start still reports the error
// of execve.
func TestErrorPipeOnTarget(t *testing.T) {
	_, w := pipe(t)
	files := make([]*os.File, 64)
	files[63] = w
	_, err := Start("/nonexistent/proc-test", []string{"x"}, &Attr{Files: files})
	if !errors.Is(err, syscall.ENOENT) {
		t.Errorf("Start = %v, want an error that wraps ENOENT", err)
	}
	noChildren(t)
}

func TestNilCloses(t *testing.T) {
	const script = `for i in 0 2 3 4; do if true 9>&$i; then echo $i:open; else echo $i:closed; fi; done`
	tests := []struct {
		name  string
		files func(w *os.File) []*os.File
		want  string
	}{
		{"short", func(w *os.File) []*os.File { return []*os.File{nil, w} }, "0:closed\n2:closed\n3:closed\n4:closed\n"},
		{"nil entries", func(w *os.File) []*os.File { return []*os.File{nil, w, nil, nil, w} }, "0:closed\n2:closed\n3:closed\n4:open\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r, w := pipe(t)
			run(t, sh, []string{"sh", "-c", script}, &Attr{Files: test.files(w)})
			if got := read(t, r, w); got != test.want {
				t.Errorf("descriptors = %q, want %q", got, test.want)
			}
		})
	}
}

// TestClosedStdFiles starts the test binary with the descriptors 0 and 2
// closed. Both are /dev/null in it, under Go and under TinyGo. The
// runtime of Go opens them, and openStdFiles opens them under TinyGo.
func TestClosedStdFiles(t *testing.T) {
	r, w := pipe(t)
	run(t, self(t), []string{"helper", helperArg, "null", "0", "1", "null", "2", "1"}, &Attr{Files: []*os.File{nil, w, nil}})
	if got, want := read(t, r, w), "0:null\n2:null\n"; got != want {
		t.Errorf("descriptors = %q, want %q", got, want)
	}
}

// TestNoLeak opens a file outside Files, and makes sure that the child does
// not get it. os.OpenFile of TinyGo opens a file without O_CLOEXEC.
func TestNoLeak(t *testing.T) {
	f, err := os.OpenFile(filepath.Join(t.TempDir(), "file"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := strconv.Itoa(int(f.Fd()))
	r, w := pipe(t)
	run(t, self(t), []string{"helper", helperArg, "probe", n, "1"}, &Attr{Files: []*os.File{nil, w, nil}})
	if got, want := read(t, r, w), n+":closed\n"; got != want {
		t.Errorf("probe = %q, want %q", got, want)
	}
}

func TestStartErrors(t *testing.T) {
	noExec := filepath.Join(t.TempDir(), "noexec")
	if err := os.WriteFile(noExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		path string
		want error
	}{
		{"missing", "/nonexistent/proc-test", syscall.ENOENT},
		{"not executable", noExec, syscall.EACCES},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p, err := Start(test.path, []string{"x"}, nil)
			if !errors.Is(err, test.want) {
				t.Errorf("Start = %v, %v, want an error that wraps %v", p, err, test.want)
			}
			noChildren(t)
		})
	}
}

func TestBadAttr(t *testing.T) {
	if _, err := Start(sh, nil, nil); err == nil {
		t.Error("Start with no arguments: no error")
	}
	if _, err := Start(sh, []string{"sh"}, &Attr{Foreground: true}); err == nil {
		t.Error("Start with Foreground and no Setpgid: no error")
	}
	noChildren(t)
}

// sleeper starts a shell that sleeps in its own process, in the group of
// attr.
func sleeper(t *testing.T, attr *Attr) *testChild {
	t.Helper()
	return startChild(t, sh, []string{"sh", "-c", "exec sleep 60"}, attr)
}

func TestSetpgid(t *testing.T) {
	c := sleeper(t, &Attr{Setpgid: true})
	pgid, err := unix.Getpgid(c.p.Pid)
	if err != nil {
		t.Fatalf("reading the group of the child: %v", err)
	}
	if pgid != c.p.Pid {
		t.Errorf("group of the child = %d, want its own, %d", pgid, c.p.Pid)
	}
}

func TestPgid(t *testing.T) {
	leader := sleeper(t, &Attr{Setpgid: true})
	member := sleeper(t, &Attr{Setpgid: true, Pgid: leader.p.Pid})
	pgid, err := unix.Getpgid(member.p.Pid)
	if err != nil {
		t.Fatalf("reading the group of the child: %v", err)
	}
	if pgid != leader.p.Pid {
		t.Errorf("group of the second child = %d, want the group of the first, %d", pgid, leader.p.Pid)
	}
}

func TestNoGroup(t *testing.T) {
	c := sleeper(t, nil)
	pgid, err := unix.Getpgid(c.p.Pid)
	if err != nil {
		t.Fatalf("reading the group of the child: %v", err)
	}
	own, err := unix.Getpgid(0)
	if err != nil {
		t.Fatalf("reading the group of the test: %v", err)
	}
	if pgid != own {
		t.Errorf("group of the child = %d, want the group of the test, %d", pgid, own)
	}
}

// TestForeground needs a controlling terminal, in the foreground. It skips
// without one, as in most automated runs. The terminal step of the probe
// (internal/cmd/probe) covers the same path on a pseudo-terminal. Run this
// test under script(1) to give it one.
func TestForeground(t *testing.T) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no controlling terminal: %v", err)
	}
	defer tty.Close()
	fd := int(tty.Fd())
	own, err := unix.Getpgid(0)
	if err != nil {
		t.Fatalf("reading the group of the test: %v", err)
	}
	if fg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err != nil || fg != own {
		t.Skipf("the test is not in the foreground group of the terminal: %d, %v", fg, err)
	}
	c := sleeper(t, &Attr{Setpgid: true, Foreground: true, TTY: fd})
	fg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	_ = syscall.Kill(c.p.Pid, syscall.SIGKILL)
	c.wait(t)
	// The test is in a background group now. TIOCSPGRP from there raises
	// SIGTTOU, unless the test ignores it.
	takeBack(t, fd, own)
	switch {
	case err != nil:
		t.Errorf("reading the foreground group: %v", err)
	case fg != c.p.Pid:
		t.Errorf("foreground group = %d, want the group of the child, %d", fg, c.p.Pid)
	}
}

// takeBack gives the terminal on fd back to the group pgid, with SIGTTOU
// ignored, as the probe does.
func takeBack(t *testing.T, fd, pgid int) {
	t.Helper()
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, pgid); err != nil {
		t.Fatalf("taking the terminal back: %v", err)
	}
}

// TestSignalActions makes sure that a signal that hail ignores stays ignored
// in the child, and that a signal that hail handles has its default action
// in the child.
func TestSignalActions(t *testing.T) {
	signal.Ignore(syscall.SIGUSR1)
	defer signal.Reset(syscall.SIGUSR1)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR2)
	defer signal.Stop(ch)
	r, w := pipe(t)
	st := run(t, sh, []string{"sh", "-c", "kill -USR1 $$; echo ignored"}, &Attr{Files: []*os.File{nil, w, w}})
	if got := read(t, r, w); st.Code != 0 || got != "ignored\n" {
		t.Errorf("SIGUSR1: status %v, output %q, want exit status 0 and %q", st, got, "ignored\n")
	}
	st = run(t, sh, []string{"sh", "-c", "kill -USR2 $$; echo handled"}, nil)
	if st.Signal != syscall.SIGUSR2 {
		t.Errorf("SIGUSR2: status %v, want the signal SIGUSR2", st)
	}
}
