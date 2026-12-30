//go:build unix && !tinygo && !wasip2

package applet_test

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestRunnerLeave runs a program that leaves a child behind, which holds its
// output until the test ends. The runner returns before that, with all that
// the program wrote.
func TestRunnerLeave(t *testing.T) {
	dir := t.TempDir()
	gate := filepath.Join(dir, "gate")
	if err := syscall.Mkfifo(gate, 0o600); err != nil {
		t.Skipf("this system makes no named pipe: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	const size = 200000 // more than a pipe holds
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ(syscall.Environ()), Umask: 0o022, Host: applet.SystemHost(),
	}
	r := &applet.ProcessRunner{Umask: 0o022}
	res, err := r.RunAttr(ctx, inv, []string{"sh", "-c", `(read x < gate; echo late) & dd if=/dev/zero bs=1000 count=200 2>/dev/null; echo err >&2; exit 3`}, applet.ProcAttr{Leave: true})
	if err != nil || res.Status != 3 {
		t.Fatalf("the result is %+v, %v", res, err)
	}
	if stdout.Len() != size || stderr.String() != "err\n" {
		t.Errorf("%d bytes and the errors %q, want %d bytes and \"err\\n\"", stdout.Len(), stderr.String(), size)
	}
	// The child reads the pipe until now. Its write then fails.
	fd, err := syscall.Open(gate, syscall.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = syscall.Close(fd)
}

// endedBuffer is a buffer that notes the end of the output.
type endedBuffer struct {
	bytes.Buffer
	ended chan struct{}
}

func (b *endedBuffer) OutputEnd() { close(b.ended) }

// TestRunnerOutputEnd runs a program that closes its output and then waits for
// the end of its input. The writer learns of the end before the program ends.
func TestRunnerOutputEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	stdin, input := io.Pipe()
	stdout := &endedBuffer{ended: make(chan struct{})}
	inv := &applet.Invocation{
		Stdin: stdin, Stdout: stdout, Stderr: io.Discard,
		FS: vfs.OS(), Dir: t.TempDir(), Env: applet.Environ(syscall.Environ()), Umask: 0o022, Host: applet.SystemHost(),
	}
	go func() {
		select {
		case <-stdout.ended:
		case <-ctx.Done():
			t.Error("the writer never learned of the end")
		}
		_ = input.Close()
	}()
	r := &applet.ProcessRunner{Umask: 0o022}
	res, err := r.Run(ctx, inv, []string{"sh", "-c", `echo out; exec >&-; cat >/dev/null; exit 3`})
	if err != nil || res.Status != 3 || stdout.String() != "out\n" {
		t.Errorf("the result is %+v, %v, and the output %q", res, err, stdout.String())
	}
}
