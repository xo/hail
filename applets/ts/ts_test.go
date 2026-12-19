package ts

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of ts and compares the answers with ts of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ts)
}

// stepClock is a clock that moves on by step at each read.
type stepClock struct {
	now  time.Time
	step time.Duration
}

func (c *stepClock) Now() time.Time {
	t := c.now
	c.now = c.now.Add(c.step)
	return t
}

func (c *stepClock) Sleep(context.Context, time.Duration) error { return nil }

// runTs runs ts with the arguments args and the input stdin, on a clock that
// starts at now and moves on by step at each read.
func runTs(t *testing.T, now time.Time, step time.Duration, stdin string, args ...string) string {
	t.Helper()
	var out, errText strings.Builder
	inv := &applet.Invocation{
		Args:   append([]string{"ts"}, args...),
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &errText,
		FS:     applettest.System(nil),
		Dir:    "/",
		Env:    applet.Environ{"TZ=UTC"},
		Host:   applet.Host{Clock: &stepClock{now: now, step: step}},
		Applet: "ts",
	}
	res := Ts.Run(context.Background(), inv)
	if res.Status != 0 || errText.Len() > 0 {
		t.Fatalf("%q: status %d: %s", args, res.Status, errText.String())
	}
	return out.String()
}

// TestStamps checks the timestamps that ts puts in front of the lines, on
// a fixed clock.
func TestStamps(t *testing.T) {
	now := time.Date(2026, 12, 19, 6, 28, 46, 123456789, time.UTC)
	tests := []struct {
		args []string
		step time.Duration
		want string
	}{
		{nil, 0, "Dec 19 06:28:46 a\nDec 19 06:28:46 b\n"},
		{[]string{"%.S %.s %.T"}, 0, "46.123456 1797661726.123456 06:28:46.123456 a\n46.123456 1797661726.123456 06:28:46.123456 b\n"},
		{[]string{"%%.S"}, 0, "%S.123456 a\n%S.123456 b\n"},
		{[]string{"%Y-%m-%d"}, 0, "2026-12-19 a\n2026-12-19 b\n"},
		{[]string{"-i"}, 90 * time.Second, "00:01:30 a\n00:01:30 b\n"},
		{[]string{"-s"}, 90 * time.Second, "00:01:30 a\n00:03:00 b\n"},
		{[]string{"-s", "%.S"}, 1500 * time.Millisecond, "01.500000 a\n03.000000 b\n"},
		{[]string{"-m", "-i", "%.s"}, 2500 * time.Millisecond, "2.500000 a\n2.500000 b\n"},
	}
	for _, test := range tests {
		if got := runTs(t, now, test.step, "a\nb\n", test.args...); got != test.want {
			t.Errorf("%q:\n%q\nwant\n%q", test.args, got, test.want)
		}
	}
}

// TestRelative checks ts -r without a format against the answers that ts
// of moreutils gave at the same time of the clock.
func TestRelative(t *testing.T) {
	now := time.Date(2026, 12, 19, 6, 28, 46, 0, time.UTC)
	in := "Dec 19 10:00:00 a\nDec 20 05:00:00 b\nSat Jun 16 07:29 c\n21 dec 17:05 d\n2026-12-19T06:00:00.9Z e\n31 Feb 94 07:29:35 f\n"
	want := "3h31m from now a\n364d1h ago b\n185d23h ago c\n362d13h ago d\n28m45s ago e\n57y1d ago f\n"
	if got := runTs(t, now, 0, in, "-r"); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// TestAgo checks the durations against concise(ago(N, 2)) of the module
// Time::Duration of Perl.
func TestAgo(t *testing.T) {
	tests := []struct {
		secs float64
		want string
	}{
		{0, "right now"},
		{1, "1s ago"},
		{59.9, "59s ago"},
		{60, "1m ago"},
		{61, "1m1s ago"},
		{3599, "59m59s ago"},
		{3601, "1h1s ago"},
		{3661, "1h1m ago"},
		{3690, "1h2m ago"},
		{5429, "1h30m ago"},
		{86369, "23h59m ago"},
		{86399, "1d ago"},
		{88240, "1d31m ago"},
		{90061, "1d1h ago"},
		{215999, "2d12h ago"},
		{31535999, "1y ago"},
		{31536061, "1y1m ago"},
		{31536100, "1y2m ago"},
		{40000000, "1y98d ago"},
		{47300400, "1y182d ago"},
		{47304000, "1y183d ago"},
		{63028800, "2y ago"},
		{-5, "5s from now"},
		{-3700, "1h2m from now"},
	}
	for _, test := range tests {
		if got := ago(time.Duration(test.secs * float64(time.Second))); got != test.want {
			t.Errorf("ago(%v) = %q, want %q", test.secs, got, test.want)
		}
	}
}
