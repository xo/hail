package ifne

import (
	"context"
	"io"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestGolden runs the cases of ifne and compares the answers with ifne of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Ifne, "ifne", moretest.Runner{})
}

// lines gives a line without end, and counts them.
type lines struct{ left int }

// Read satisfies [io.Reader]. It fails the test of a reader that does not
// stop, because it ends after its lines.
func (l *lines) Read(p []byte) (int, error) {
	if l.left == 0 {
		return 0, io.EOF
	}
	l.left--
	return copy(p, "a line\n"), nil
}

// TestStopsReading checks that ifne ends by SIGPIPE when its program ends
// before the end of a large input, and with a message when SIGPIPE is
// ignored.
func TestStopsReading(t *testing.T) {
	for _, ignored := range []bool{false, true} {
		inv := moretest.Tree(t)
		in := &lines{left: 1 << 20}
		inv.Stdin, inv.PipeIgnored = in, ignored
		res, _, errOut := moretest.Run(context.Background(), Ifne, inv, "true")
		want, text := applet.Killed(applet.SIGPIPE), ""
		if ignored {
			want, text = applet.Exit(1), "ifne: write error: Broken pipe\n"
		}
		if res != want || errOut != text || in.left == 0 {
			t.Errorf("ignored %v: %v, %q, %d lines left", ignored, res, errOut, in.left)
		}
	}
}

// TestEnds checks the ends that a case cannot give.
func TestEnds(t *testing.T) {
	run := func(stdin io.Reader, args ...string) (applet.Result, string) {
		inv := moretest.Tree(t)
		inv.Stdin = stdin
		res, _, errOut := moretest.Run(context.Background(), Ifne, inv, args...)
		return res, errOut
	}
	if res, _ := run(strings.NewReader("x"), "killed"); res != applet.Killed(syscall.SIGTERM) {
		t.Errorf("a program that a signal ends: %v", res)
	}
	if res, _ := run(strings.NewReader(""), "-n", "killed"); res != applet.Killed(syscall.SIGTERM) {
		t.Errorf("a program that a signal ends with -n: %v", res)
	}
	if res, errOut := run(iotest.ErrReader(syscall.EISDIR), "true"); res != applet.Exit(1) || errOut != "read: Is a directory\n" {
		t.Errorf("an input that cannot be read: %v, %q", res, errOut)
	}
	if res, errOut := run(io.MultiReader(strings.NewReader("x"), iotest.ErrReader(syscall.EIO)), "cat"); res != applet.Exit(1) || errOut != "read: Input/output error\n" {
		t.Errorf("an input that fails later: %v, %q", res, errOut)
	}
}

// TestCancel checks that ifne ends with its context, while it waits for its
// input and while its program runs.
func TestCancel(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	for name, stdin := range map[string]io.Reader{"input": pr, "program": io.MultiReader(strings.NewReader("x"), pr)} {
		ctx, cancel := context.WithCancelCause(context.Background())
		inv := moretest.Tree(t)
		inv.Stdin = stdin
		done := applet.Go(func() {
			if res, _, _ := moretest.Run(ctx, Ifne, inv, "wait"); res.Signal != applet.SIGINT {
				t.Errorf("%s: %v", name, res)
			}
		})
		cancel(&applet.SignalCause{Signal: applet.SIGINT})
		if err := done.Wait(); err != nil {
			t.Error(err)
		}
	}
}
