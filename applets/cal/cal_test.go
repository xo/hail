package cal

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of cal and compares the answers with cal of
// util-linux. Each case names its month or year, so that the answers do
// not depend on the clock.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Cal)
}

// fakeClock is a clock that stays at one time.
type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

func (c fakeClock) Sleep(context.Context, time.Duration) error { return nil }

// TestToday checks that cal marks today on a terminal, as util-linux does.
func TestToday(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		args []string
		env  []string
		want string
	}{
		{[]string{"cal"}, []string{"TERM=xterm"}, "\x1b[7m 6\x1b[0m  7  8"},
		{[]string{"cal", "12", "2026"}, []string{"TERM=xterm"}, "\x1b[7m 6\x1b[0m  7  8"},
		{[]string{"cal", "-j"}, []string{"TERM=xterm"}, "\x1b[7m340\x1b[0m 341"},
		{[]string{"cal", "-y"}, []string{"TERM=xterm"}, "\x1b[7m 6\x1b[0m  7  8"},
		// A week of --week with no operands marks the week and not the day.
		{[]string{"cal", "--week=50"}, []string{"TERM=xterm"}, "\x1b[7m50\x1b[0m  6  7"},
		{[]string{"cal", "--week=50", "12", "2026"}, []string{"TERM=xterm"}, "\x1b[7m50\x1b[0m \x1b[7m 6\x1b[0m  7"},
		{[]string{"cal"}, []string{"TERM=xterm", "NO_COLOR="}, " 6  7  8"},
		{[]string{"cal"}, []string{"TERM=dumb"}, " 6  7  8"},
		{[]string{"cal"}, nil, " 6  7  8"},
		// TZ moves today.
		{[]string{"cal"}, []string{"TERM=xterm", "TZ=UTC-13"}, " 6 \x1b[7m 7\x1b[0m  8"},
	}
	for _, test := range tests {
		var out, errText bytes.Buffer
		inv := &applet.Invocation{
			Args:   test.args,
			Stdin:  strings.NewReader(""),
			Stdout: &out,
			Stderr: &errText,
			FS:     applettest.System(vfs.NewMem()),
			Dir:    "/",
			Env:    applet.Environ(append([]string{"LC_ALL=C", "TZ=UTC"}, test.env...)),
			Host:   applet.Host{Clock: fakeClock{now}},
			Applet: "cal",
		}
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, inv.Stdout)
		res := Cal.Run(context.Background(), inv)
		if res.Status != 0 || errText.Len() > 0 {
			t.Errorf("%q %q: status %d: %s", test.env, test.args, res.Status, errText.String())
		}
		if !strings.Contains(out.String(), test.want) || strings.Count(out.String(), "\x1b[0m") != strings.Count(test.want, "\x1b[0m") {
			t.Errorf("%q %q:\n%q\nwant a line with %q", test.env, test.args, out.String(), test.want)
		}
	}
}
