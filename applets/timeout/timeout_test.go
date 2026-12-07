package timeout

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
)

// sleep is a small sleep for the cases, until the applet sleep is written:
// it sleeps for its operand in seconds, and ends by the signal that ends its
// context.
var sleep = &applet.Command{Name: "sleep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	secs, err := strconv.ParseFloat(inv.Args[1], 64)
	if err != nil {
		return applet.Exit(1)
	}
	if err := inv.Sleep(ctx, time.Duration(secs*float64(time.Second))); err != nil {
		return applet.Canceled(ctx)
	}
	return applet.Exit(0)
}}

// programs are the programs that the cases of timeout run.
var programs = applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf, "sleep": sleep,
}

// TestGolden runs the cases of timeout and compares the answers with GNU
// timeout.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Timeout, "timeout", programs)
}

// TestDuration reads time intervals as GNU timeout reads them.
func TestDuration(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"1": time.Second, "1.5": 1500 * time.Millisecond, ".1s": 100 * time.Millisecond,
		"2m": 2 * time.Minute, "1h": time.Hour, "1d": 24 * time.Hour, "0x10": 16 * time.Second,
		" 1": time.Second, "1e-1": 100 * time.Millisecond, "0": 0,
	} {
		if got, ok := duration(s); !ok || got != want {
			t.Errorf("%q: %v %v, want %v", s, got, ok, want)
		}
	}
	for _, s := range []string{"x", "1x", "-1", "nan", "1,5", "1e", "", "1ss"} {
		if _, ok := duration(s); ok {
			t.Errorf("%q: ok", s)
		}
	}
}
