package applet

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// runnerInv returns an invocation with the files of the system, for a test
// of the runner.
func runnerInv(t *testing.T, stdin string) (*Invocation, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	if !proc.CanStart || runtime.GOOS == "windows" {
		t.Skip("this build starts no Unix program")
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	return &Invocation{
		Args:   []string{"x"},
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &errOut,
		FS:     vfs.OS(),
		Dir:    dir,
		Env:    Environ{"PATH=/usr/bin:/bin", "X=1"},
		Umask:  0o022,
	}, &out, &errOut
}

// TestProcessRunner runs a program with the files, the environment and the
// status that the runner gives it.
func TestProcessRunner(t *testing.T) {
	inv, out, errOut := runnerInv(t, "in\n")
	r := &ProcessRunner{Umask: 0o022}
	res, err := r.Run(context.Background(), inv, []string{"sh", "-c", `read v; echo "$v $X"; echo e >&2; exit 3`})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 3 || out.String() != "in 1\n" || errOut.String() != "e\n" {
		t.Errorf("status %d, out %q, err %q", res.Status, out.String(), errOut.String())
	}
	res, err = r.Run(context.Background(), inv, []string{"sh", "-c", "kill -TERM $$"})
	if err != nil || res.Signal != syscall.SIGTERM || res.Status != 143 {
		t.Errorf("killed: %+v %v", res, err)
	}
}

// TestProcessRunnerOneWriter gives a program the same writer for its
// standard output and its standard error. The writer gets the writes in
// their order, through one pipe.
func TestProcessRunnerOneWriter(t *testing.T) {
	inv, out, _ := runnerInv(t, "")
	inv.Stderr = out
	r := &ProcessRunner{Umask: 0o022}
	script := `for i in 1 2 3 4 5 6 7 8; do echo o$i; echo e$i >&2; done`
	for range 20 {
		out.Reset()
		res, err := r.Run(context.Background(), inv, []string{"sh", "-c", script})
		if err != nil || res.Status != 0 {
			t.Fatal(res, err)
		}
		if want := "o1\ne1\no2\ne2\no3\ne3\no4\ne4\no5\ne5\no6\ne6\no7\ne7\no8\ne8\n"; out.String() != want {
			t.Fatalf("got %q, want %q", out.String(), want)
		}
	}
	if sameWriter(writerFunc(nil), writerFunc(nil)) {
		t.Errorf("two funcs are the same writer")
	}
}

// writerFunc is a writer of a type that cannot be compared.
type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) {
	return f(p)
}

// TestProcessRunnerSignals sends a signal to a program in a group of its
// own, as timeout does.
func TestProcessRunnerSignals(t *testing.T) {
	inv, _, _ := runnerInv(t, "")
	sigs := make(chan syscall.Signal, 1)
	sigs <- syscall.SIGINT
	r := &ProcessRunner{Umask: 0o022}
	res, err := r.RunAttr(context.Background(), inv, []string{"sleep", "10"}, ProcAttr{NewGroup: true, Signals: sigs})
	if err != nil || res.Signal != syscall.SIGINT {
		t.Errorf("%+v %v", res, err)
	}
}

// TestLookPath finds programs as execvp does.
func TestLookPath(t *testing.T) {
	inv, _, _ := runnerInv(t, "")
	if p, err := inv.LookPath("sh"); err != nil || !strings.HasSuffix(p, "/sh") {
		t.Errorf("sh: %q %v", p, err)
	}
	if _, err := inv.LookPath("no-such-program-x"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	if p, err := inv.LookPath("./a/b"); err != nil || p != "./a/b" {
		t.Errorf("slash: %q %v", p, err)
	}
	r := &ProcessRunner{Umask: 0o022}
	if _, err := r.Run(context.Background(), inv, []string{"no-such-program-x"}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("run missing: %v", err)
	}
}
