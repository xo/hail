package pwdx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of pwdx and compares the answers with pwdx of
// procps-ng.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pwdx)
}

// TestProcs holds what pwdx of procps-ng 4.0.7 printed for processes with
// the same working folders, with the standard output and the standard
// error apart.
func TestProcs(t *testing.T) {
	mem := vfs.NewMem()
	for _, d := range []string{"proc", "proc/10", "proc/20"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := mem.Symlink("/tmp", "proc/10/cwd"); err != nil {
		t.Fatal(err)
	}
	if err := mem.Symlink("/home/a b", "proc/20/cwd"); err != nil {
		t.Fatal(err)
	}
	host := applet.Host{Procs: &applet.FileProcs{FS: mem}}
	tests := []struct {
		args         []string
		out, errText string
		status       int
	}{
		{[]string{"10"}, "10: /tmp\n", "", 0},
		{[]string{"10", "30", "20"}, "10: /tmp\n20: /home/a b\n", "30: No such process\n", 1},
		{[]string{"/proc/20", " 10"}, "/proc/20: /home/a b\n 10: /tmp\n", "", 0},
		{[]string{"10", "x", "20"}, "10: /tmp\n", "pwdx: invalid process id: x\n", 1},
	}
	for _, test := range tests {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"pwdx"}, test.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &errOut, Env: applet.Environ{"LC_ALL=C"}, Host: host,
		}
		st := Pwdx.Run(context.Background(), inv).Status
		if out.String() != test.out || errOut.String() != test.errText || st != test.status {
			t.Errorf("%v: got %q, %q, %d; want %q, %q, %d", test.args, out.String(), errOut.String(), st, test.out, test.errText, test.status)
		}
	}
}

// TestNoProcs checks the message on a host without the part Procs.
func TestNoProcs(t *testing.T) {
	var out bytes.Buffer
	inv := &applet.Invocation{Args: []string{"pwdx", "1"}, Stdout: &out, Stderr: &out}
	if st := Pwdx.Run(context.Background(), inv).Status; st != 1 || !strings.HasPrefix(out.String(), "1: ") {
		t.Errorf("got %q, %d", out.String(), st)
	}
}
