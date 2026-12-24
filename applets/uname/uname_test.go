package uname

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of uname and compares the answers with GNU
// uname. The cases cover what is the same on every host.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Uname)
}

// fixed holds the fields of a host of Linux on amd64.
var fixed = &applet.FixedSystem{Info: applet.Uname{
	Sysname:  "Linux",
	Nodename: "box",
	Release:  "6.18.66-1-lts",
	Version:  "#1 SMP PREEMPT_DYNAMIC Mon, 30 Nov 2026 14:39:36 +0000",
	Machine:  "x86_64",
}}

// run runs cmd with the arguments args on the fixed host.
func run(t *testing.T, cmd *applet.Command, args ...string) (string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(""),
		Stdout: &out, Stderr: &errb, Env: applet.Environ{"LC_ALL=C"},
		Host: applet.Host{System: fixed}, Applet: cmd.Name,
	}
	res := cmd.Run(context.Background(), inv)
	return out.String() + errb.String(), res.Status
}

// TestFields holds what GNU uname 9.12 printed on Linux, with the fields of
// that host in place of these.
func TestFields(t *testing.T) {
	v := fixed.Info.Version
	tests := []struct {
		args []string
		want string
	}{
		{nil, "Linux\n"},
		{[]string{"-a"}, "Linux box 6.18.66-1-lts " + v + " x86_64 GNU/Linux\n"},
		{[]string{"-snrvmpio"}, "Linux box 6.18.66-1-lts " + v + " x86_64 unknown unknown GNU/Linux\n"},
		{[]string{"-ms"}, "Linux x86_64\n"},
		{[]string{"-p"}, "unknown\n"},
		{[]string{"-ap"}, "Linux box 6.18.66-1-lts " + v + " x86_64 GNU/Linux\n"},
		{[]string{"--operating-system", "-n"}, "box GNU/Linux\n"},
		{[]string{"-A", "-s"}, "Kernel name: Linux\nNode name: box\nKernel release: 6.18.66-1-lts\nKernel version: " + v + "\nMachine: x86_64\nOperating system: GNU/Linux\n"},
	}
	for _, tc := range tests {
		if got, st := run(t, Uname, tc.args...); got != tc.want || st != 0 {
			t.Errorf("uname %q: got %q (%d), want %q", tc.args, got, st, tc.want)
		}
	}
	if got, st := run(t, Arch); got != "x86_64\n" || st != 0 {
		t.Errorf("arch: got %q (%d)", got, st)
	}
	if got, st := run(t, Arch, "x"); got != "arch: extra operand 'x'\nTry 'arch --help' for more information.\n" || st != 1 {
		t.Errorf("arch x: got %q (%d)", got, st)
	}
}

// TestSystems runs uname on hosts that are not Linux. A name of the
// processor that the system knows prints with -p, and with -a too.
func TestSystems(t *testing.T) {
	freebsd := applet.Uname{Sysname: "FreeBSD", Nodename: "f", Release: "14.1-RELEASE", Version: "FreeBSD 14.1-RELEASE GENERIC", Machine: "amd64", Processor: "amd64"}
	windows := applet.Uname{Sysname: "MINGW64_NT-10.0-22631", Nodename: "w", Release: "10.0.22631", Version: "Build 22631.4602", Machine: "x86_64"}
	for _, tt := range []struct {
		info applet.Uname
		args []string
		want string
	}{
		{freebsd, []string{"-a"}, "FreeBSD f 14.1-RELEASE FreeBSD 14.1-RELEASE GENERIC amd64 amd64 FreeBSD\n"},
		{freebsd, []string{"-p"}, "amd64\n"},
		{freebsd, []string{"-i"}, "unknown\n"},
		{freebsd, []string{"-o"}, "FreeBSD\n"},
		{windows, nil, "MINGW64_NT-10.0-22631\n"},
		{windows, []string{"-a"}, "MINGW64_NT-10.0-22631 w 10.0.22631 Build 22631.4602 x86_64 Msys\n"},
		{windows, []string{"-or"}, "10.0.22631 Msys\n"},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"uname"}, tt.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, Host: applet.Host{System: &applet.FixedSystem{Info: tt.info}}, Applet: "uname",
		}
		if st := Uname.Run(context.Background(), inv).Status; st != 0 || out.String() != tt.want {
			t.Errorf("%s %q: got %q (%d), want %q", tt.info.Sysname, tt.args, out.String(), st, tt.want)
		}
	}
}
