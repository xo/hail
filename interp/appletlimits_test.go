//go:build unix && !wasip2

package interp

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/getconf"
	"github.com/xo/hail/applets/prlimit"
)

// TestAppletLimits makes sure that an applet in the shell sees the limits that
// ulimit set, which the process of the shell does not have (D7).
func TestAppletLimits(t *testing.T) {
	for _, tt := range []struct{ script, want string }{
		{"ulimit -Sn 61; getconf OPEN_MAX; (ulimit -Sn 60; getconf OPEN_MAX); getconf OPEN_MAX", "61\n60\n61\n"},
		// prlimit shows both limits, and names the shell by its ID too.
		{"ulimit -n 61; ulimit -Sn 60; prlimit $show; prlimit $show -p $$", "NOFILE 60 61\nNOFILE 60 61\n"},
		// A limit that ulimit set belongs to the shell, and not to its process.
		{"ulimit -n 61; prlimit -p $$ -n=50 || prlimit $show", "prlimit: failed to set the NOFILE resource limit: Only ulimit can change a limit that it set in the shell\nNOFILE 61 61\n"},
	} {
		if got := appletOutput(t, "show='--raw --noheadings -o RESOURCE,SOFT,HARD -n'; "+tt.script); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.script, got, tt.want)
		}
	}
}

// appletOutput runs script in a shell with the applets of the test.
func appletOutput(t *testing.T, script string) string {
	t.Helper()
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
			switch name {
			case "getconf":
				return getconf.Getconf
			case "prlimit":
				return prlimit.Prlimit
			}
			return nil
		},
		AsHail: true,
	})
	t.Cleanup(sh.close)
	if status := sh.RunString(script); status != 0 {
		t.Errorf("%s: the status is %d", script, status)
	}
	return out.String()
}
