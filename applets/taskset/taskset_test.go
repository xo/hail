package taskset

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

// TestGolden runs the cases of taskset and compares the answers with
// taskset of util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Taskset, "taskset", runner)
}

// sched is a part Sched with the affinity of each process. A process
// that it lacks does not exist, and the process 1 refuses a change.
type sched map[int][]uint64

func (s sched) Affinity(pid int) ([]uint64, error) {
	c, ok := s[pid]
	if !ok {
		return nil, syscall.ESRCH
	}
	return c, nil
}

func (s sched) SetAffinity(pid int, cpus []uint64) error {
	if pid == 1 {
		return syscall.EPERM
	}
	s[pid] = cpus
	return nil
}

func (sched) Policy(int) (proc.Sched, error)  { return proc.Sched{}, errors.ErrUnsupported }
func (sched) SetPolicy(int, proc.Sched) error { return errors.ErrUnsupported }
func (sched) IOPrio(int, int) (int, error)    { return 0, errors.ErrUnsupported }
func (sched) SetIOPrio(int, int, int) error   { return errors.ErrUnsupported }

// TestPid shows and sets the affinity of a process on a fake host, and
// expects what taskset of util-linux 2.42.4 wrote for the same masks.
func TestPid(t *testing.T) {
	tests := []struct {
		args     []string
		out, err string
		status   int
		after    []uint64
	}{
		{[]string{"-p", "7"}, "pid 7's current affinity mask: ffffffff\n", "", 0, nil},
		{[]string{"-cp", "7"}, "pid 7's current affinity list: 0-31\n", "", 0, nil},
		{[]string{"-p", "0x3", "7"}, "pid 7's current affinity mask: ffffffff\npid 7's new affinity mask: 3\n", "", 0, []uint64{3}},
		{[]string{"-pc", "0-1,4-6", "7"}, "pid 7's current affinity list: 0-31\npid 7's new affinity list: 0,1,4-6\n", "", 0, []uint64{0x73}},
		{[]string{"-p", "1", "1"}, "pid 1's current affinity mask: ffffffff\npid 1's new affinity mask: ffffffff\n", "taskset: failed to set pid 1's affinity: Operation not permitted\n", 1, nil},
		{[]string{"-p", "8"}, "", "taskset: failed to get pid 8's affinity: No such process\n", 1, nil},
	}
	for _, test := range tests {
		s := sched{1: {0xffffffff}, 7: {0xffffffff}}
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"taskset"}, test.args...), Stdout: &out, Stderr: &errOut,
			Env: applet.Environ{"LC_ALL=C"}, Host: applet.Host{Sched: s},
		}
		res := Taskset.Run(context.Background(), inv)
		if res.Status != test.status || out.String() != test.out || errOut.String() != test.err {
			t.Errorf("%q: got %d, %q, %q; want %d, %q, %q", test.args, res.Status, out.String(), errOut.String(), test.status, test.out, test.err)
		}
		if test.after != nil && Mask(s[7]) != Mask(test.after) {
			t.Errorf("%q: the affinity is %s", test.args, Mask(s[7]))
		}
	}
}

// TestSetFails names the process ID of the error of the runner.
func TestSetFails(t *testing.T) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"taskset", "0", "true"}, Stdout: &out, Stderr: &out,
		Env: applet.Environ{"LC_ALL=C"}, Runner: wraptest.User{Programs: runner.Programs, Pid: 42},
	}
	if res := Taskset.Run(context.Background(), inv); res.Status != 1 || out.String() != "taskset: failed to set pid 42's affinity: Invalid argument\n" {
		t.Errorf("got %d, %q", res.Status, out.String())
	}
}

// TestMaskList writes masks and lists as util-linux writes them.
func TestMaskList(t *testing.T) {
	for _, test := range []struct {
		cpus       []uint64
		mask, list string
	}{
		{[]uint64{0}, "0", ""},
		{[]uint64{1}, "1", "0"},
		{[]uint64{0x73}, "73", "0,1,4-6"},
		{[]uint64{1, 1}, "10000000000000001", "0,64"},
		{[]uint64{0x5}, "5", "0,2"},
	} {
		if got := Mask(test.cpus); got != test.mask {
			t.Errorf("Mask(%x) = %q, want %q", test.cpus, got, test.mask)
		}
		if got := List(test.cpus); got != test.list {
			t.Errorf("List(%x) = %q, want %q", test.cpus, got, test.list)
		}
	}
}
