package env

import (
	"bufio"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/pwd"
	"github.com/xo/hail/applets/truefalse"
)

// printenv is a small printenv for the cases, until the applet printenv is
// written: it prints the environment, or the value of each name.
var printenv = &applet.Command{Name: "printenv", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	defer out.Flush()
	if len(inv.Args) == 1 {
		for _, kv := range inv.Env {
			out.WriteString(kv + "\n")
		}
		return applet.Exit(0)
	}
	status := 0
	for _, name := range inv.Args[1:] {
		v, ok := inv.Env.Lookup(name)
		if !ok {
			status = 1
			continue
		}
		out.WriteString(v + "\n")
	}
	return applet.Exit(status)
}}

// programs are the programs that the cases of env run.
var programs = applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "echo": echo.Echo,
	"printf": printf.Printf, "pwd": pwd.Pwd, "printenv": printenv,
}

// TestGolden runs the cases of env and compares the answers with GNU env.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Env, "env", programs)
}

// TestNoRunner checks that env without a runner fails as a program that
// cannot run.
func TestNoRunner(t *testing.T) {
	var errOut strings.Builder
	inv := &applet.Invocation{Args: []string{"env", "true"}, Stdin: strings.NewReader(""), Stdout: &errOut, Stderr: &errOut, Applet: "env"}
	if res := Env.Run(context.Background(), inv); res.Status != 126 {
		t.Errorf("status %d, want 126: %s", res.Status, errOut.String())
	}
}
