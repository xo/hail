package ionice

import (
	"context"
	"errors"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/proc"
)

// sched is a part Sched where the process of hail has the I/O priority
// prio, and the process given by attrs has its own. It knows no other
// process.
type sched struct {
	prio int
}

func (sched) Affinity(int) ([]uint64, error)  { return nil, errors.ErrUnsupported }
func (sched) SetAffinity(int, []uint64) error { return errors.ErrUnsupported }
func (sched) Policy(int) (proc.Sched, error)  { return proc.Sched{}, errors.ErrUnsupported }
func (sched) SetPolicy(int, proc.Sched) error { return errors.ErrUnsupported }

func (s sched) IOPrio(which, who int) (int, error) {
	if which == applet.IOPrioProcess && who == 0 {
		return s.prio, nil
	}
	return 0, syscall.ESRCH
}

func (sched) SetIOPrio(int, int, int) error { return syscall.ESRCH }

// runner runs the programs of the cases as a user that is not root. The
// I/O priority that ionice gives its program is the priority that the
// program reads.
type runner struct {
	user wraptest.User
}

func (r runner) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r runner) RunAttr(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	child := *inv
	child.Host = applet.Host{Sched: sched{}}
	if attr.Settings.SetIOPrio {
		child.Host.Sched = sched{attr.Settings.IOPrio}
	}
	return r.user.RunAttr(ctx, &child, argv, attr)
}

// TestGolden runs the cases of ionice and compares the answers with ionice
// of util-linux.
func TestGolden(t *testing.T) {
	programs := applettest.Programs{"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf}
	programs["ionice"] = Ionice
	applettest.GoldenRunner(t, Ionice, "ionice", runner{wraptest.User{Programs: programs}})
}

// TestFormat writes I/O priorities as ionice writes them.
func TestFormat(t *testing.T) {
	for v, want := range map[int]string{
		0: "none: prio 0", 2<<13 | 4: "best-effort: prio 4", 1<<13 | 7: "realtime: prio 7", 3 << 13: "idle", 5 << 13: "unknown: prio 0",
	} {
		if got := Format(v); got != want {
			t.Errorf("Format(%#x) = %q, want %q", v, got, want)
		}
	}
}
