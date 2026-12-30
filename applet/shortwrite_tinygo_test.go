//go:build tinygo && linux && !wasip2

package applet

import (
	"io"
	"os"
	"strings"
	"testing"
)

// TestLostReader checks the result after a write that a pipe took in part.
func TestLostReader(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var stderr strings.Builder
	inv := &Invocation{Args: []string{"x"}, Stdout: w, Stderr: &stderr}
	if res := inv.WriteError(io.ErrShortWrite); res.Signal != 0 {
		t.Errorf("with a reader, the result is %v", res)
	}
	stderr.Reset()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if res := inv.WriteError(io.ErrShortWrite); res != Killed(SIGPIPE) {
		t.Errorf("without a reader, the result is %v, want SIGPIPE", res)
	}
	if stderr.Len() != 0 {
		t.Errorf("without a reader, the applet wrote %q", stderr.String())
	}
}
