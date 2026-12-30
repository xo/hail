package mispipe

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestGolden runs the cases of mispipe and compares the answers with mispipe of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Mispipe, "mispipe", moretest.Runner{})
}

// TestEnds checks the ends that a case cannot give in the same way on each
// system.
func TestEnds(t *testing.T) {
	yes := &applet.Command{Name: "endless", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		// The bound stops a pipe that never closes.
		for range 1 << 20 {
			if _, err := io.WriteString(inv.Stdout, "y\n"); err != nil {
				return inv.WriteError(err)
			}
		}
		return applet.Exit(0)
	}}
	for _, tt := range []struct {
		first, second string
		status        int
		out           string
	}{
		{"endless", "head -n 1", 141, "y\n"},
		{"killed", "cat", 143, ""},
		{"echo x", "killed", 0, ""},
	} {
		inv := moretest.Tree(t)
		inv.Runner = moretest.Runner{Extra: applettest.Programs{"endless": yes}}
		if res, out, errOut := moretest.Run(context.Background(), Mispipe, inv, tt.first, tt.second); res != (applet.Result{Status: tt.status}) || out != tt.out {
			t.Errorf("%s | %s: %v, %q, %q", tt.first, tt.second, res, out, errOut)
		}
	}
	inv := moretest.Tree(t)
	inv.Runner = nil
	if res, _, errOut := moretest.Run(context.Background(), Mispipe, inv, "true", "true"); res.Status != 127 || strings.Count(errOut, "cannot run a program") != 2 {
		t.Errorf("without a runner: %v, %q", res, errOut)
	}
}
