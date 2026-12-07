package truefalse

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of true and false and compares the answers
// with GNU coreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, True)
	applettest.Golden(t, False)
}

// TestHelp checks that a sole --help or --version writes text and keeps
// the status of the command, and that any other use of them is ignored.
func TestHelp(t *testing.T) {
	for _, tt := range []struct {
		cmd    *applet.Command
		args   []string
		status int
		out    string
	}{
		{True, []string{"true", "--help"}, 0, "Usage"},
		{False, []string{"false", "--help"}, 1, "Usage"},
		{False, []string{"false", "--version"}, 1, "false (GNU coreutils)"},
		{True, []string{"true", "--version", "x"}, 0, ""},
		{True, []string{"true", "--vers"}, 0, ""},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{Args: tt.args, Stdout: &out, Stderr: &out, Stdin: strings.NewReader(""), Applet: tt.cmd.Name, Direct: true}
		res := tt.cmd.Run(context.Background(), inv)
		if res.Status != tt.status {
			t.Errorf("%v: status %d, want %d", tt.args, res.Status, tt.status)
		}
		if tt.out == "" && out.Len() != 0 || !strings.Contains(out.String(), tt.out) {
			t.Errorf("%v: output %q, want %q", tt.args, out.String(), tt.out)
		}
	}
}
