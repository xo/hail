package pee

import (
	"context"
	"io"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestGolden runs the cases of pee and compares the answers with pee of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Pee, "pee", moretest.Runner{})
}

// line is one line of the input.
var line = strings.Repeat("x", 999) + "\n"

// lines gives lines, and then the end.
type lines struct{ left int }

// Read satisfies [io.Reader].
func (l *lines) Read(p []byte) (int, error) {
	if l.left == 0 {
		return 0, io.EOF
	}
	l.left--
	return copy(p, line), nil
}

// TestBrokenPipe checks what pee does when a command stops reading.
func TestBrokenPipe(t *testing.T) {
	const count = 1000
	for _, tt := range []struct {
		options []string
		ignored bool
		want    applet.Result
		errOut  string
		all     bool
	}{
		{nil, false, applet.Exit(0), "", true},
		{[]string{"--no-ignore-sigpipe"}, false, applet.Killed(applet.SIGPIPE), "", false},
		{[]string{"--no-ignore-sigpipe"}, true, applet.Exit(0), "", true},
		{[]string{"--no-ignore-write-errors"}, false, applet.Exit(1), "Write error to `true'\n", false},
	} {
		inv := moretest.Tree(t)
		inv.Stdin, inv.PipeIgnored = &lines{left: count}, tt.ignored
		res, out, errOut := moretest.Run(context.Background(), Pee, inv, append(tt.options, "true", "cat")...)
		if all := len(out) == count*len(line); res != tt.want || errOut != tt.errOut || all != tt.all {
			t.Errorf("%q, SIGPIPE ignored %v: %v, %q, all of the input %v", tt.options, tt.ignored, res, errOut, all)
		}
	}
}

// TestEnds checks the ends that a case cannot give.
func TestEnds(t *testing.T) {
	inv := moretest.Tree(t)
	inv.Runner = nil
	if res, _, errOut := moretest.Run(context.Background(), Pee, inv, "true"); res != applet.Exit(127) || !strings.Contains(errOut, "cannot run a program") {
		t.Errorf("without a runner: %v, %q", res, errOut)
	}
	inv = moretest.Tree(t)
	inv.Runner = killer{}
	if res, _, _ := moretest.Run(context.Background(), Pee, inv, "a"); res != applet.Exit(1) {
		t.Errorf("a command that a signal ends: %v", res)
	}
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&applet.SignalCause{Signal: applet.SIGINT})
	inv = moretest.Tree(t)
	inv.Stdin = pr
	if res, _, _ := moretest.Run(ctx, Pee, inv, "cat"); res.Signal != applet.SIGINT {
		t.Errorf("the end of the context: %v", res)
	}
}

// killer is a runner whose programs all end by a signal.
type killer struct{}

// Run satisfies [applet.Runner].
func (killer) Run(context.Context, *applet.Invocation, []string) (applet.Result, error) {
	return applet.Killed(syscall.SIGTERM), nil
}
