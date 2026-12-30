package tput

import (
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/internal/terminals"
)

// maxOutput is the most that a width in a short string can add. A string can ask
// for a field that is wider than its number.
const maxOutput = 1 << 20

// FuzzExpand puts parameters into a random string of an entry. It must end, and
// give a bounded string.
func FuzzExpand(f *testing.F) {
	ti := terminals.Load("xterm-256color")
	for _, s := range []string{"\x1b[%i%p1%d;%p2%dH", "%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%;m", "\x1b[%d;%dH", "%p1%s%PA%gA%d", "%9.9d"} {
		f.Add([]byte(s), "3 abc 7")
	}
	f.Fuzz(func(t *testing.T, s []byte, args string) {
		if len(s) > 4096 || strings.ContainsAny(string(s), "56789") && len(s) > 64 {
			return
		}
		out, _, _ := expand(ti, "x", capability{kind: text, str: s}, strings.Fields(args), new(variables))
		if len(out) > maxOutput+len(s)*(len(args)+1) {
			t.Errorf("%q gives %d bytes", s, len(out))
		}
	})
}

// FuzzLines gives tput random commands on its standard input. It must end with
// a status that ncurses can give.
func FuzzLines(f *testing.F) {
	f.Add("bold\ncup 1 2\n")
	f.Add("setaf 3 sgr0\nlongname\nclear\n")
	f.Fuzz(func(t *testing.T, in string) {
		if strings.Contains(in, "init") || strings.Contains(in, "reset") || len(in) > 1<<16 {
			return
		}
		if got := tinfotest.RunBare(Tput, []string{"TERM=xterm"}, in, "-S"); got.Status < 0 || got.Status > 255 {
			t.Errorf("got the status %d", got.Status)
		}
	})
}
