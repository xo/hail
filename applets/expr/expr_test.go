package expr

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of expr and compares the answers with GNU expr.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Expr)
}

// TestRun checks what the cases cannot hold: the help, and bytes that are
// not UTF-8 in a locale of UTF-8, which GNU expr answers as below.
func TestRun(t *testing.T) {
	for _, tt := range []struct {
		args   []string
		utf8   bool
		status int
		out    string
	}{
		{[]string{"--help"}, false, 0, "Usage"},
		{[]string{"--vers"}, false, 0, "expr (GNU coreutils)"},
		{[]string{"length", "\xff\xfe"}, true, 0, "2\n"},
		{[]string{"h\xffllo", ":", "h.l"}, true, 1, "0\n"},
		{[]string{"h\xffllo", ":", "h[^a]"}, true, 1, "0\n"},
		{[]string{"h\xffllo", ":", "h\xff"}, true, 0, "2\n"},
		{[]string{"\xff", ":", `\(.\)`}, true, 1, "\n"},
		{[]string{"index", "a\xffb", "\xff"}, true, 0, "2\n"},
		{[]string{"substr", "a\xc3b", "2", "1"}, true, 0, "\xc3\n"},
	} {
		var out bytes.Buffer
		env := applet.Environ{"LC_ALL=C"}
		if tt.utf8 {
			env = applet.Environ{"LC_ALL=C.UTF-8"}
		}
		inv := &applet.Invocation{Args: append([]string{"expr"}, tt.args...), Stdout: &out, Stderr: &out, Stdin: strings.NewReader(""), Env: env, Applet: "expr", Direct: true}
		res := Expr.Run(context.Background(), inv)
		if res.Status != tt.status || !strings.Contains(out.String(), tt.out) {
			t.Errorf("%q: status %d, output %q, want %d, %q", tt.args, res.Status, out.String(), tt.status, tt.out)
		}
	}
}
