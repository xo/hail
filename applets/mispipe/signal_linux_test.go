//go:build !tinygo

// TinyGo cannot give a signal to one thread.

package mispipe

import (
	"context"
	"os"
	"runtime"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestInterrupt checks that Ctrl-C does not end mispipe as a process of its
// own, and that it still gives the status of the first command. Without the
// watch, the signal ends the process of the test.
func TestInterrupt(t *testing.T) {
	inv := moretest.Tree(t)
	inv.Whole = true
	inv.Runner = moretest.Runner{Extra: applettest.Programs{"interrupt": &applet.Command{
		Name: "interrupt",
		Run: func(context.Context, *applet.Invocation) applet.Result {
			// The signal arrives before Tgkill of the own thread returns.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			if err := syscall.Tgkill(os.Getpid(), syscall.Gettid(), syscall.SIGINT); err != nil {
				t.Error(err)
			}
			return applet.Exit(7)
		},
	}}}
	if res, out, errOut := moretest.Run(context.Background(), Mispipe, inv, "interrupt", "cat"); res != applet.Exit(7) || out != "" || errOut != "" {
		t.Errorf("%v, %q, %q", res, out, errOut)
	}
}
