package tabs

import (
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
)

// maxOutput is the most that tabs writes on a terminal of 80 columns.
const maxOutput = 1 << 16

// FuzzTabs gives tabs random arguments. It must end with the status 0 or 1, and
// write a bounded output.
func FuzzTabs(f *testing.F) {
	for _, s := range []string{"-8", "1,10,+16", "-a", "-d -n 5", "+m5 -c", "1 9 17", "-99999999999999999999", "+m-1", "5,3"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, args string) {
		got := tinfotest.RunBare(Tabs, []string{"TERM=xterm"}, "", strings.Fields(args)...)
		if got.Status != 0 && got.Status != 1 || len(got.Stdout) > maxOutput+len(args)*16 {
			t.Errorf("%q gives the status %d and %d bytes", args, got.Status, len(got.Stdout))
		}
	})
}
