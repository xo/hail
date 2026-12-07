package sleep

import (
	"bytes"
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of sleep and compares the answers with GNU
// sleep.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Sleep)
}

// TestInterval holds what GNU sleep 9.12 took and refused.
func TestInterval(t *testing.T) {
	tests := []struct {
		s    string
		want float64
		ok   bool
	}{
		{"0", 0, true}, {"1.5", 1.5, true}, {".5", 0.5, true}, {"1e-2", 0.01, true},
		{"0x0.1p-4", 1.0 / 256, true}, {"0x10", 16, true}, {"0x1d", 29, true},
		{"2m", 120, true}, {"1h", 3600, true}, {"0.5d", 43200, true}, {"3s", 3, true},
		{" 1", 1, true}, {"+1", 1, true}, {"inf", math.Inf(1), true}, {"infinity", math.Inf(1), true},
		{"1e9999999", math.Inf(1), true},
		{"x", 0, false}, {"1x", 0, false}, {"1 ", 0, false}, {"nan", 0, false}, {"-1", 0, false},
		{"1S", 0, false}, {"1ss", 0, false}, {"1,5", 0, false}, {"", 0, false}, {"s", 0, false},
		{"1e", 0, false}, {"1_0", 0, false},
	}
	for _, tc := range tests {
		got, ok := Interval(tc.s)
		if ok != tc.ok || ok && got != tc.want {
			t.Errorf("Interval(%q) = %v, %v; want %v, %v", tc.s, got, ok, tc.want, tc.ok)
		}
	}
}

// clock records the sleep that it is asked for, and ends at once.
type clock struct {
	d time.Duration
}

func (c *clock) Now() time.Time { return time.Unix(0, 0) }

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.d = d
	return ctx.Err()
}

// TestSum checks the sum of the operands and the end by the context.
func TestSum(t *testing.T) {
	c := &clock{}
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"sleep", "1m", "0.5", "1d"}, Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: &out, Host: applet.Host{Clock: c}, Applet: "sleep",
	}
	if res := Sleep.Run(context.Background(), inv); res.Status != 0 || c.d != (86400+60)*time.Second+500*time.Millisecond {
		t.Errorf("got %v and %v", res, c.d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	inv.Args = []string{"sleep", "inf"}
	if res := Sleep.Run(ctx, inv); res.Status != 1 || c.d != math.MaxInt64 {
		t.Errorf("got %v and %v", res, c.d)
	}
}
