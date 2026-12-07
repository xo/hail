package renice

import (
	"bytes"
	"context"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of renice and compares the answers with renice
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Renice)
}

// fakePriority holds the nice values of processes, groups and users.
type fakePriority map[[2]int]int

func (f fakePriority) Priority(which, who int) (int, error) {
	p, ok := f[[2]int{which, who}]
	if !ok {
		return 0, syscall.ESRCH
	}
	return p, nil
}

func (f fakePriority) SetPriority(which, who, prio int) error {
	if who == 1 {
		return syscall.EACCES
	}
	f[[2]int{which, who}] = max(-20, min(19, prio))
	return nil
}

// TestChange changes the nice values of a fake host.
func TestChange(t *testing.T) {
	tests := []struct {
		args   []string
		want   string
		status int
	}{
		{[]string{"5", "10"}, "10 (process ID) old priority 0, new priority 5\n", 0},
		{[]string{"--relative", "3", "10", "-g", "20"}, "10 (process ID) old priority 5, new priority 8\n" +
			"20 (process group ID) old priority 2, new priority 5\n", 0},
		{[]string{"-n", "100", "-u", "1000"}, "1000 (user ID) old priority 0, new priority 19\n", 0},
		{[]string{"-5", "1"}, "renice: failed to set priority for 1 (process ID): Permission denied\n", 1},
	}
	f := fakePriority{{applet.PrioProcess, 10}: 0, {applet.PrioGroup, 20}: 2, {applet.PrioUser, 1000}: 0, {applet.PrioProcess, 1}: 0}
	for _, test := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"renice"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{Priority: f},
		}
		st := Renice.Run(context.Background(), inv).Status
		if out.String() != test.want || st != test.status {
			t.Errorf("%v: got\n%s, %d; want\n%s, %d", test.args, out.String(), st, test.want, test.status)
		}
	}
}
