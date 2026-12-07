package applet

import (
	"context"
	"errors"
	"io/fs"
	"runtime"
	"syscall"
	"testing"
)

// TestRunUsage runs a program as Run does, and checks that it gives the
// resources of the program.
func TestRunUsage(t *testing.T) {
	inv, out, errOut := runnerInv(t, "in\n")
	r := &ProcessRunner{Umask: 0o022}
	res, u, err := r.RunUsage(context.Background(), inv, []string{"sh", "-c", `read v; echo "$v $X"; echo e >&2; exit 3`})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != 3 || out.String() != "in 1\n" || errOut.String() != "e\n" {
		t.Errorf("status %d, out %q, err %q", res.Status, out.String(), errOut.String())
	}
	if runtime.GOOS == "linux" && u.MaxRSS <= 0 {
		t.Errorf("no maximum resident set size: %+v", u)
	}
	res, _, err = r.RunUsage(context.Background(), inv, []string{"sh", "-c", "kill -TERM $$"})
	if err != nil || res.Signal != syscall.SIGTERM || res.Status != 143 {
		t.Errorf("killed: %+v %v", res, err)
	}
	if _, _, err := r.RunUsage(context.Background(), inv, []string{"no-such-program-x"}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("run missing: %v", err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&SignalCause{Signal: syscall.SIGINT})
	res, _, err = r.RunUsage(ctx, inv, []string{"sleep", "10"})
	if err != nil || res.Signal != syscall.SIGINT {
		t.Errorf("canceled: %+v %v", res, err)
	}
}
