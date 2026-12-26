//go:build unix && !wasip2

package applet_test

import (
	"io"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
)

// TestRawDescriptor writes to one end of a pipe and reads the other one, by
// their numbers alone.
func TestRawDescriptor(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	in, out := applet.RawDescriptor(r.Fd()), applet.RawDescriptor(w.Fd())
	// The text is larger than most pipes, so that a write needs more than
	// one call.
	want := strings.Repeat("hail\n", 50000)
	failed := make(chan error, 1)
	go func() {
		_, err := io.WriteString(out, want)
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		failed <- err
	}()
	got, err := io.ReadAll(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-failed; err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("read %d bytes, want %d", len(got), len(want))
	}
	// A pipe of FreeBSD goes both ways, so this check needs a file.
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := applet.RawDescriptor(f.Fd()).Write([]byte("x")); err != syscall.EBADF {
		t.Errorf("a write to a descriptor that only reads gives %v, want %v", err, syscall.EBADF)
	}
}
