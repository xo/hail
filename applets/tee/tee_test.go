package tee

import (
	"context"
	"github.com/xo/hail/applet"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of tee and compares the answers with GNU tee.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Tee)
}

// pipeWriter fails each write as a pipe with no reader.
type pipeWriter struct{}

func (pipeWriter) Write([]byte) (int, error) {
	return 0, syscall.EPIPE
}

// TestPipe checks what each mode of --output-error does when the standard
// output is a pipe with no reader, as GNU tee 9.12 did.
func TestPipe(t *testing.T) {
	tests := []struct {
		flags  []string
		want   applet.Result
		stderr string
	}{
		{nil, applet.Killed(applet.SIGPIPE), ""},
		{[]string{"-p"}, applet.Exit(0), ""},
		{[]string{"--output-error=exit-nopipe"}, applet.Exit(0), ""},
		{[]string{"--output-error"}, applet.Exit(1), "tee: 'standard output': Broken pipe\n"},
		{[]string{"--output-error=exit"}, applet.Exit(1), "tee: 'standard output': Broken pipe\n"},
	}
	for _, test := range tests {
		var stderr strings.Builder
		inv := &applet.Invocation{
			Args:   append([]string{"tee"}, test.flags...),
			Stdin:  strings.NewReader("y\ny\n"),
			Stdout: pipeWriter{},
			Stderr: &stderr,
			Applet: "tee",
		}
		if res := Tee.Run(context.Background(), inv); res != test.want {
			t.Errorf("%v: result %v, want %v", test.flags, res, test.want)
		}
		if stderr.String() != test.stderr {
			t.Errorf("%v: stderr %q, want %q", test.flags, stderr.String(), test.stderr)
		}
	}
}
