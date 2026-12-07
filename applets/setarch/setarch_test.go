package setarch

import (
	"bytes"
	"context"
	"path"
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
