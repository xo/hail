package tset

import "testing"

// FuzzMapping reads a random argument of -m, and uses the mapping that it
// gives. The type must be the one of the argument or the one of TERM.
func FuzzMapping(f *testing.F) {
	for _, s := range []string{"vt100", "dialup>9600:vt100", "!=B134.5:x", ">=:x", "a@1200:?b", ":", "><1:x"} {
		f.Add(s, 9600)
	}
	f.Fuzz(func(t *testing.T, arg string, baud int) {
		m, err := parseMapping("", arg)
		if err != nil {
			return
		}
		if got := mapped([]mapping{m}, "xterm", baud); got != "xterm" && got != m.kind {
			t.Errorf("%q gives the type %q", arg, got)
		}
	})
}
