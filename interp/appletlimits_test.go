//go:build unix && !wasip2

package interp

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/getconf"
)

// TestAppletLimits makes sure that an applet in the shell sees the limits that
// ulimit set, which the process of the shell does not have (D7).
func TestAppletLimits(t *testing.T) {
	var out bytes.Buffer
	sh := New(Config{
		Name:   "hail",
		Env:    []string{"PATH=", "LC_ALL=C"},
		Dir:    t.TempDir(),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &out,
		Umask:  0o022,
		Applets: func(name string) *applet.Command {
			if name == "getconf" {
				return getconf.Getconf
			}
			return nil
		},
		AsHail: true,
	})
	t.Cleanup(sh.close)
	if status := sh.RunString("ulimit -Sn 61; getconf OPEN_MAX; (ulimit -Sn 60; getconf OPEN_MAX); getconf OPEN_MAX"); status != 0 {
		t.Errorf("the status is %d", status)
	}
	if got, want := out.String(), "61\n60\n61\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
