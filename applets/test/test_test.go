package test

import (
	"bytes"
	"context"
	"strings"

	"github.com/xo/hail/applet"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of test and [ and compares the answers with GNU
// coreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Test)
	applettest.GoldenFile(t, Bracket, "[")
}

// TestBracketName checks that the applet test acts as [ when the name that
// ran it is [, as a link named [ to the binary test does (D54), and that [
// alone answers --help.
func TestBracketName(t *testing.T) {
	for _, tt := range []struct {
		cmd    *applet.Command
		args   []string
		status int
		out    string
	}{
		{Test, []string{"/usr/bin/[", "a", "]"}, 0, ""},
		{Test, []string{"[", "a"}, 2, "[: missing ']'\n"},
		{Test, []string{"test", "a", "]"}, 2, "test: missing argument after ']'\n"},
		{Bracket, []string{"[", "--help"}, 0, "Usage"},
		{Test, []string{"test", "--help"}, 0, ""},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{Args: tt.args, Stdout: &out, Stderr: &out, Stdin: strings.NewReader(""), Applet: tt.cmd.Name}
		res := tt.cmd.Run(context.Background(), inv)
		if res.Status != tt.status || !strings.Contains(out.String(), tt.out) || tt.out == "" && out.Len() > 0 {
			t.Errorf("%v: status %d, output %q; want %d, %q", tt.args, res.Status, out.String(), tt.status, tt.out)
		}
	}
}
