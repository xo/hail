package yes

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of yes and compares the answers with GNU yes.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Yes)
}

// limitWriter takes n bytes, and then fails as a pipe with no reader.
type limitWriter struct {
	b strings.Builder
	n int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.b.Len()+len(p) > w.n {
		p = p[:w.n-w.b.Len()]
		w.b.Write(p)
		return len(p), syscall.EPIPE
	}
	return w.b.Write(p)
}

// TestOutput checks the lines that yes writes, and that it ends by SIGPIPE.
func TestOutput(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"yes"}, "y\n"},
		{[]string{"yes", "a", "b"}, "a b\n"},
		{[]string{"yes", "--", "-x"}, "-x\n"},
		{[]string{"yes", ""}, "\n"},
		{[]string{"yes", strings.Repeat("long", 5000)}, strings.Repeat("long", 5000) + "\n"},
	}
	for _, test := range tests {
		w := &limitWriter{n: 100000}
		inv := &applet.Invocation{Args: test.args, Stdin: strings.NewReader(""), Stdout: w, Stderr: w, Applet: "yes"}
		res := Yes.Run(context.Background(), inv)
		if res != applet.Killed(applet.SIGPIPE) {
			t.Errorf("%v: result %v, want SIGPIPE", test.args, res)
		}
		got := w.b.String()
		if len(got) != w.n {
			t.Errorf("%v: wrote %d bytes, want %d", test.args, len(got), w.n)
		}
		want := strings.Repeat(test.want, w.n/len(test.want)+1)[:w.n]
		if got != want {
			t.Errorf("%v: wrote %q..., want %q...", test.args, got[:min(len(got), 40)], want[:min(len(want), 40)])
		}
	}
}

// TestCanceled checks that yes stops when its context ends.
func TestCanceled(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	w := &cancelWriter{cancel: cancel}
	inv := &applet.Invocation{Args: []string{"yes"}, Stdin: strings.NewReader(""), Stdout: w, Stderr: w, Applet: "yes"}
	res := Yes.Run(ctx, inv)
	if want := applet.Killed(syscall.SIGINT); res != want {
		t.Errorf("result %v, want %v", res, want)
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Errorf("context not canceled")
	}
}

// cancelWriter cancels a context at its third write.
type cancelWriter struct {
	cancel context.CancelCauseFunc
	n      int
}

func (w *cancelWriter) Write(p []byte) (int, error) {
	w.n++
	if w.n == 3 {
		w.cancel(&applet.SignalCause{Signal: syscall.SIGINT})
	}
	return len(p), nil
}
