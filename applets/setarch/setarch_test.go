package setarch

import (
	"bytes"
	"context"
	"path"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
)

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf,
}}

// TestGolden runs the cases of setarch, linux32 and linux64, and compares
// the answers with setarch of util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, &applet.Command{Name: "setarch", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
		switch path.Base(inv.Args[0]) {
		case "linux32":
			return Linux32.Run(ctx, inv)
		case "linux64":
			return Linux64.Run(ctx, inv)
		}
		return Setarch.Run(ctx, inv)
	}}, "setarch", runner)
}

// system is a part System of a machine.
type system string

func (s system) Uname() (applet.Uname, error) { return applet.Uname{Machine: string(s)}, nil }
func (system) NumCPU() (int, int, error)      { return 1, 1, nil }
func (system) HostID() (uint32, error)        { return 0, nil }

// TestList lists the architectures of each machine.
func TestList(t *testing.T) {
	for machine, want := range map[string]string{
		"x86_64":  "uname26\nlinux32\nlinux64\ni386\ni486\ni586\ni686\nathlon\nx86_64\n",
		"aarch64": "uname26\nlinux32\nlinux64\narmv7l\narmv8l\naarch64\n",
		"riscv64": "uname26\nlinux32\nlinux64\nriscv64\n",
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{Args: []string{"setarch", "--list"}, Stdout: &out, Stderr: &out, Host: applet.Host{System: system(machine)}}
		if res := Setarch.Run(context.Background(), inv); res.Status != 0 || out.String() != want {
			t.Errorf("%s: got %d, %q", machine, res.Status, out.String())
		}
	}
}

// recorder is a runner that keeps the program and its settings.
type recorder struct {
	argv []string
	attr applet.ProcAttr
}

func (r *recorder) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return r.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

func (r *recorder) RunAttr(_ context.Context, _ *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	r.argv, r.attr = argv, attr
	return applet.Exit(0), nil
}

// TestSystems runs setarch on systems without personality(2).
func TestSystems(t *testing.T) {
	freebsd := applet.Uname{Sysname: "FreeBSD", Machine: "amd64"}
	darwin := applet.Uname{Sysname: "Darwin", Machine: "arm64"}
	windows := applet.Uname{Sysname: "MINGW64_NT-10.0-22631", Machine: "x86_64"}
	for _, tt := range []struct {
		info    applet.Uname
		args    string
		want    string
		argv    string
		set     bool
		persona uint32
	}{
		{freebsd, "--list", "linux64\nx86_64\namd64\n", "", false, 0},
		{freebsd, "amd64 true", "", "true", false, 0},
		{freebsd, "x86_64 true", "", "true", false, 0},
		{freebsd, "-R true", "", "true", true, 0x0040000},
		{freebsd, "linux32 true", "", "true", true, 8},
		{darwin, "--list", "linux64\naarch64\narm64\nx86_64\n", "", false, 0},
		{darwin, "arm64 true", "", "true", false, 0},
		{darwin, "x86_64 true a", "", "/usr/bin/arch -x86_64 true a", false, 0},
		{windows, "x86_64 true", "", "true", false, 0},
	} {
		var out bytes.Buffer
		rec := &recorder{}
		inv := &applet.Invocation{
			Args: append([]string{"setarch"}, strings.Fields(tt.args)...), Stdout: &out, Stderr: &out,
			Host: applet.Host{System: &applet.FixedSystem{Info: tt.info}}, Runner: rec,
		}
		st := Setarch.Run(context.Background(), inv).Status
		s := rec.attr.Settings
		if st != 0 || out.String() != tt.want || strings.Join(rec.argv, " ") != tt.argv || s.SetPersonality != tt.set || s.Personality != tt.persona {
			t.Errorf("%s %s: got %d %q %q %v %#x", tt.info.Sysname, tt.args, st, out.String(), rec.argv, s.SetPersonality, s.Personality)
		}
	}
}
