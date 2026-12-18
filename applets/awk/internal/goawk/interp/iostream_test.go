package interp

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

const (
	outputStreamBufferSize = 1024
)

func TestStreamDoubleClose(t *testing.T) {
	dir := t.TempDir()
	t.Run("InFile", func(t *testing.T) {
		f, err := os.Create(filepath.Join(dir, "infile"))
		if err != nil {
			t.Fatal(err)
		}
		in := newInFileStream(f)
		checkDoubleClose(t, in)
	})
	t.Run("OutFile", func(t *testing.T) {
		f, err := os.Create(filepath.Join(dir, "outfile"))
		if err != nil {
			t.Fatal(err)
		}
		out := newOutFileStream(f, outputStreamBufferSize)
		checkDoubleClose(t, out)
	})
	// hail: the copy has no os/exec, so the commands run through Exec.
	t.Run("InExec", func(t *testing.T) {
		// The stream closes before the command writes, so the command
		// writes nothing.
		in := newInExecStream(func(stdout io.Writer) (int, error) {
			return 0, nil
		})
		checkDoubleClose(t, in)
	})
	t.Run("OutExec", func(t *testing.T) {
		out := newOutExecStream(func(stdin io.Reader) (int, error) {
			_, err := io.Copy(io.Discard, stdin)
			return 0, err
		})
		checkDoubleClose(t, out)
	})
}

type streamCloser interface {
	ExitCode() int
	Close() error
}

func checkDoubleClose(t *testing.T, sc streamCloser) {
	t.Helper()
	if err := sc.Close(); err != nil {
		t.Fatal(err)
	}
	exitCode := sc.ExitCode()
	if err := sc.Close(); !errors.Is(err, errDoubleClose) {
		t.Error("expected stream.Close() to return error on double close")
	}
	if sc.ExitCode() != exitCode {
		t.Error("expected stream.ExitCode() to stay the same")
	}
}
