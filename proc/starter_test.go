//go:build unix && (!tinygo || linux)

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// starterAttr returns an Attr whose child writes its output to w, and
// starts through the test binary as its starter.
func starterAttr(t *testing.T, w *os.File) *Attr {
	t.Helper()
	return &Attr{Files: []*os.File{nil, w, w}, Starter: self(t)}
}

func TestStarterUmask(t *testing.T) {
	r, w := pipe(t)
	attr := starterAttr(t, w)
	attr.SetUmask, attr.Umask = true, 0o077
	run(t, sh, []string{"sh", "-c", "umask"}, attr)
	if got := strings.TrimSpace(read(t, r, w)); got != "0077" && got != "077" {
		t.Errorf("umask = %q, want 0077", got)
	}
}

// TestOwnUmask gives a child a umask without the starter: the process
// sets its own umask around the start, and puts it back.
func TestOwnUmask(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	r, w := pipe(t)
	attr := &Attr{Files: []*os.File{nil, w, w}, SetUmask: true, Umask: 0o077, OwnUmask: true}
	run(t, sh, []string{"sh", "-c", "umask"}, attr)
	if got := strings.TrimSpace(read(t, r, w)); got != "0077" && got != "077" {
		t.Errorf("umask = %q, want 0077", got)
	}
	if now := syscall.Umask(0o022); now != 0o022 {
		t.Errorf("the umask of the process is %o after the start, want 022", now)
	}
}

func TestStarterLimit(t *testing.T) {
	var cur syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &cur); err != nil {
		t.Fatal(err)
	}
	r, w := pipe(t)
	attr := starterAttr(t, w)
	attr.Limits = []Limit{{Resource: syscall.RLIMIT_NOFILE, Soft: 100, Hard: uint64(cur.Max)}}
	run(t, sh, []string{"sh", "-c", "ulimit -n"}, attr)
	if got := strings.TrimSpace(read(t, r, w)); got != "100" {
		t.Errorf("ulimit -n = %q, want 100", got)
	}
}

// TestStarterLimitFails gives a limit of a resource that the system does
// not have, which setrlimit refuses, and expects its error. FreeBSD lowers
// a soft limit above the hard limit, where Linux refuses it.
func TestStarterLimitFails(t *testing.T) {
	attr := &Attr{Starter: self(t), Limits: []Limit{{Resource: 1000, Soft: 1, Hard: 1}}}
	p, err := Start(sh, []string{"sh", "-c", "true"}, attr)
	if !errors.Is(err, syscall.EINVAL) {
		t.Errorf("Start = %v, %v, want an error that wraps EINVAL", p, err)
	}
	if le := (*LimitError)(nil); !errors.As(err, &le) {
		t.Errorf("Start = %T, want a LimitError", err)
	}
	noChildren(t)
}

// TestStarterErrors expects the errors of execve from the starter, as Start
// gives them without one.
func TestStarterErrors(t *testing.T) {
	dir := t.TempDir()
	noExec := filepath.Join(dir, "noexec")
	if err := os.WriteFile(noExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "script")
	if err := os.WriteFile(script, []byte("echo no line of #!\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		path string
		want error
	}{
		{"missing", "/nonexistent/proc-test", syscall.ENOENT},
		{"not executable", noExec, syscall.EACCES},
		{"no format", script, syscall.ENOEXEC},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			attr := &Attr{Starter: self(t), SetUmask: true, Umask: 0o022}
			p, err := Start(test.path, []string{"x"}, attr)
			if !errors.Is(err, test.want) {
				t.Errorf("Start = %v, %v, want an error that wraps %v", p, err, test.want)
			}
			noChildren(t)
		})
	}
}

// TestStarterFiles makes sure that the child gets the descriptors of
// Files, a closed one too, and not the pipe of errors of the starter.
func TestStarterFiles(t *testing.T) {
	const script = `for i in 0 2 3 4; do if true 9>&$i; then echo $i:open; else echo $i:closed; fi; done`
	r, w := pipe(t)
	attr := &Attr{Files: []*os.File{nil, w, nil, nil, w}, Starter: self(t), SetUmask: true, Umask: 0o022}
	run(t, sh, []string{"sh", "-c", script}, attr)
	if got, want := read(t, r, w), "0:closed\n2:closed\n3:closed\n4:open\n"; got != want {
		t.Errorf("descriptors = %q, want %q", got, want)
	}
}

// TestClosePlace makes sure that the starter leaves a descriptor open that
// closes on execve. The runtime of Go waits on such a descriptor, and ends the
// starter when it is closed.
func TestClosePlace(t *testing.T) {
	stays, passed := pipe(t)
	// F_DUPFD gives a copy that stays open on execve.
	fd, err := unix.FcntlInt(passed.Fd(), unix.F_DUPFD, 3)
	if err != nil {
		t.Fatal(err)
	}
	closePlace(fd)
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); !errors.Is(err, syscall.EBADF) {
		t.Errorf("a descriptor of the child: got %v, want EBADF", err)
	}
	closePlace(int(stays.Fd()))
	if _, err := unix.FcntlInt(stays.Fd(), unix.F_GETFD, 0); err != nil {
		t.Errorf("a descriptor that closes on execve: %v", err)
	}
}

// TestStarterNeedsPath expects an error, and no child, from a child with a
// umask and no starter.
func TestStarterNeedsPath(t *testing.T) {
	p, err := Start(sh, []string{"sh", "-c", "true"}, &Attr{SetUmask: true})
	if err == nil {
		t.Errorf("Start = %v, nil, want an error", p)
		_, _ = p.Wait()
	}
	noChildren(t)
}

// TestRunStarterIgnoresOtherArgs makes sure that a process with other
// arguments is no starter.
func TestRunStarterIgnoresOtherArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"hail"}, {"hail", "-c", "echo"}, {"hail", "--hail-starter-x"}} {
		if RunStarter(args) {
			t.Errorf("RunStarter(%q) = true", args)
		}
	}
}
