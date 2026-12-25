//go:build !js && !wasip1

package interp

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/cmp"
	"github.com/xo/hail/applets/cp"
	"github.com/xo/hail/applets/dd"
	"github.com/xo/hail/applets/diff"
	"github.com/xo/hail/applets/grep"
	"github.com/xo/hail/applets/install"
	"github.com/xo/hail/applets/mv"
	"github.com/xo/hail/applets/rm"
	"github.com/xo/hail/applets/sort"
	"github.com/xo/hail/applets/tee"
	"github.com/xo/hail/applets/touch"
	"github.com/xo/hail/applets/wc"
)

// TestAppletsNullDevice runs applets on /dev/null in a shell on the files of
// the system. The answers are those of Linux on every system. On Windows,
// /dev/null is the device NUL (W245).
func TestAppletsNullDevice(t *testing.T) {
	applets := map[string]*applet.Command{}
	for _, c := range []*applet.Command{
		cat.Cat, cmp.Cmp, cp.Cp, dd.Dd, diff.Diff, grep.Grep, install.Install,
		mv.Mv, rm.Rm, sort.Sort, tee.Tee, touch.Touch, wc.Wc,
	} {
		applets[c.Name] = c
	}
	tests := []struct {
		script, want string
		// windows is true for a script that can replace or remove the
		// device of a Unix system, when root runs the tests.
		windows bool
	}{
		{script: "cat /dev/null", want: "0\n"},
		{script: "cat f /dev/null", want: "b\na\n0\n"},
		{script: "cat < /dev/null", want: "0\n"},
		{script: "echo x | tee /dev/null", want: "x\n0\n"},
		{script: "echo x | tee -a /dev/null", want: "x\n0\n"},
		{script: "cp f /dev/null", want: "0\n"},
		{script: "cp /dev/null new && wc -c new", want: "0 new\n0\n"},
		{script: "dd if=f of=/dev/null status=none", want: "0\n"},
		{script: "dd if=/dev/null status=none", want: "0\n"},
		{script: "diff /dev/null f", want: "0a1,2\n> b\n> a\n1\n"},
		{script: "cmp -s f /dev/null", want: "1\n"},
		{script: "sort -o /dev/null f", want: "0\n"},
		{script: "sort f /dev/null", want: "a\nb\n0\n"},
		{script: "grep a /dev/null f", want: "f:a\n0\n"},
		// On a Unix system, touch of hail fails for a user who does not own
		// the device (W246).
		{script: "touch /dev/null", want: "0\n", windows: true},
		{script: "[ -c /dev/null ] && [ ! -f /dev/null ] && [ ! -s /dev/null ]", want: "0\n"},
		{script: "rm -f /dev/null", want: "rm: cannot remove '/dev/null': Permission denied\n1\n", windows: true},
		{script: "mv f /dev/null; s=$?; cat f; (exit $s)", want: "mv: inter-device move failed: 'f' to '/dev/null'; unable to remove target: Permission denied\nb\na\n1\n", windows: true},
		{script: "install f /dev/null", want: "install: cannot remove '/dev/null': Permission denied\n1\n", windows: true},
	}
	for _, tt := range tests {
		t.Run(tt.script, func(t *testing.T) {
			if tt.windows && runtime.GOOS != "windows" {
				t.Skip("it can harm the device of this system")
			}
			var out bytes.Buffer
			sh := New(Config{
				Name:    "hail",
				Env:     []string{"PATH=", "LC_ALL=C"},
				Dir:     t.TempDir(),
				Stdin:   strings.NewReader(""),
				Stdout:  &out,
				Stderr:  &out,
				Umask:   0o022,
				Applets: func(name string) *applet.Command { return applets[name] },
				AsHail:  true,
			})
			t.Cleanup(sh.close)
			sh.RunString("printf 'b\\na\\n' > f; " + tt.script + "\necho $?; [ -c /dev/null ] || echo gone")
			if got := out.String(); got != tt.want {
				t.Errorf("the output is %q, want %q", got, tt.want)
			}
		})
	}
}
