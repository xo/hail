package chrt

import (
	"bytes"
	"context"
	"errors"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
)

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf,
}}

// TestGolden runs the cases of chrt and compares the answers with chrt of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Chrt, "chrt", runner)
}

// sched is a part Sched with the policy of each process. A process that
// it lacks does not exist.
type sched map[int]proc.Sched

func (sched) Affinity(int) ([]uint64, error)  { return nil, errors.ErrUnsupported }
func (sched) SetAffinity(int, []uint64) error { return errors.ErrUnsupported }
func (sched) IOPrio(int, int) (int, error)    { return 0, errors.ErrUnsupported }
func (sched) SetIOPrio(int, int, int) error   { return errors.ErrUnsupported }

func (s sched) Policy(pid int) (proc.Sched, error) {
	p, ok := s[pid]
	if !ok {
		return proc.Sched{}, syscall.ESRCH
	}
	return p, nil
}

func (s sched) SetPolicy(pid int, p proc.Sched) error {
	if p.Policy == schedFIFO {
		return syscall.EPERM
	}
	s[pid] = p
	return nil
}

// TestPid shows and sets policies on a fake host, and expects what chrt of
// util-linux 2.42.4 wrote for the same policies.
func TestPid(t *testing.T) {
	const other = "pid 7's current scheduling policy: SCHED_OTHER\npid 7's current scheduling priority: 0\npid 7's current runtime parameter: 2800000\n"
	tests := []struct {
		args     []string
		out, err string
		status   int
	}{
		{[]string{"-p", "7"}, other, "", 0},
		{[]string{"-b", "-p", "0", "7"}, "", "", 0},
		{[]string{"-v", "-i", "-p", "0", "7"}, other + "pid 7's new scheduling policy: SCHED_IDLE\npid 7's new scheduling priority: 0\n", "", 0},
		{[]string{"-v", "-R", "-b", "-p", "0", "7"}, other + "pid 7's new scheduling policy: SCHED_BATCH|SCHED_RESET_ON_FORK\npid 7's new scheduling priority: 0\npid 7's new runtime parameter: 0\n", "", 0},
		{[]string{"-f", "-p", "5", "7"}, "", "chrt: failed to set pid 7's policy: Operation not permitted\n", 1},
		{[]string{"-p", "8"}, "", "chrt: failed to get pid 8's policy: No such process\n", 1},
	}
	for _, test := range tests {
		s := sched{7: {Policy: schedOther, Runtime: 2800000}}
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"chrt"}, test.args...), Stdout: &out, Stderr: &errOut,
			Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Sched: s},
		}
		res := Chrt.Run(context.Background(), inv)
		if res.Status != test.status || out.String() != test.out || errOut.String() != test.err {
			t.Errorf("%q: got %d, %q, %q; want %d, %q, %q", test.args, res.Status, out.String(), errOut.String(), test.status, test.out, test.err)
		}
	}
}
