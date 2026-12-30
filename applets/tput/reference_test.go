package tput

import (
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
)

// load reads the entry of the terminal name from the database of this host.
func load(t *testing.T, name string) *terminfo.Terminfo {
	t.Helper()
	ti, err := tinfo.Load(&applet.Invocation{FS: vfs.OS(), Dir: "/"}, name)
	if err != nil {
		t.Fatal(err)
	}
	return ti
}

// names returns the names of the capabilities that ti can have: the standard
// ones and its extended ones.
func names(ti *terminfo.Terminfo) (list, strs []string) {
	for i := range terminfo.CapCountBool {
		list = append(list, terminfo.BoolCapNameShort(i))
	}
	for i := range terminfo.CapCountNum {
		list = append(list, terminfo.NumCapNameShort(i))
	}
	for i := range terminfo.CapCountString {
		list = append(list, terminfo.StringCapNameShort(i))
		if strings.Contains(string(ti.Strings[i]), "%") {
			strs = append(strs, terminfo.StringCapNameShort(i))
		}
	}
	for _, n := range ti.ExtBoolNames {
		list = append(list, string(n))
	}
	for _, n := range ti.ExtNumNames {
		list = append(list, string(n))
	}
	for i, n := range ti.ExtStringNames {
		list = append(list, string(n))
		if strings.Contains(string(ti.ExtStrings[i]), "%") {
			strs = append(strs, string(n))
		}
	}
	return list, strs
}

// TestCapabilities compares tput with its reference on each capability of the
// terminals. The first run asks for all of them at once, and only a run that
// differs asks for each one.
func TestCapabilities(t *testing.T) {
	tinfotest.Need(t)
	for _, term := range tinfotest.Terminals() {
		t.Run(term, func(t *testing.T) {
			t.Parallel()
			tinfotest.Need(t, term)
			all, strs := names(load(t, term))
			in := strings.Join(all, "\n") + "\n"
			if !tinfotest.Compare(t, Tput, nil, in, "-T", term, "-S") {
				for _, name := range all {
					tinfotest.Compare(t, Tput, nil, "", "-T", term, name)
				}
			}
			for _, name := range strs {
				for _, params := range [][]string{{"1"}, {"2", "7"}, {"12", "200", "3", "4", "5", "6", "7", "8", "9"}, {"5", "red", "text"}} {
					tinfotest.Compare(t, Tput, nil, "", append([]string{"-v", "-T", term, name}, params...)...)
				}
			}
		})
	}
}

// TestRuns compares tput with its reference on single runs.
func TestRuns(t *testing.T) {
	tinfotest.Need(t, "xterm", "vt100", "dumb", "lpr", "unknown")
	xterm := []string{"TERM=xterm"}
	tests := []struct {
		env   []string
		stdin string
		args  []string
	}{
		{nil, "", []string{"cols"}},
		{nil, "", nil},
		{xterm, "", nil},
		{[]string{"TERM="}, "", []string{"cols"}},
		{[]string{"TERM=bogus"}, "", []string{"cols"}},
		{xterm, "", []string{"-T", "bogus", "cols"}},
		{xterm, "", []string{"-T", "unknown", "cols"}},
		{xterm, "", []string{"-T", "lpr", "cols"}},
		{xterm, "", []string{"-T", "dumb", "clear"}},
		{xterm, "", []string{"nosuchcap"}},
		{xterm, "", []string{"bold", "nosuchcap", "sgr0"}},
		{xterm, "", []string{"bold", "setaf", "1", "sgr0"}},
		{xterm, "", []string{"cols", "lines", "longname"}},
		{xterm, "", []string{"hc", "cols"}},
		{xterm, "", []string{"am", "cols"}},
		{xterm, "", []string{"clear"}},
		{xterm, "", []string{"-x", "clear"}},
		{xterm, "", []string{"cup", "0x10", "010"}},
		{xterm, "", []string{"cup", "-1", "5"}},
		{xterm, "", []string{"cup", "5"}},
		{xterm, "", []string{"-v", "cup", "5"}},
		{xterm, "", []string{"-v", "bold", "5"}},
		{xterm, "", []string{"cup"}},
		{append(xterm, "LINES=10", "COLUMNS=33"), "", []string{"lines", "cols"}},
		{append(xterm, "LINES=0", "COLUMNS=x"), "", []string{"lines", "cols"}},
		{append(xterm, "LINES=9999", "COLUMNS=0x20"), "", []string{"lines", "cols"}},
		{append(xterm, "LINES=10", "COLUMNS=33"), "", []string{"-T", "vt100", "lines", "cols"}},
		{xterm, "bold\ncup 5 6\n\n  setaf 3 sgr0\ncols", []string{"-S"}},
		{xterm, "hc\nhc\nbold\nhc\n", []string{"-S"}},
		{xterm, "bold\nnosuchcap\nsgr0\n", []string{"-S"}},
		{xterm, "", []string{"-S"}},
		{xterm, strings.Repeat("bold ", 4000) + "\n", []string{"-S"}},
		{[]string{"TERM=vt100", "CC=x"}, "", []string{"bold"}},
	}
	for _, test := range tests {
		tinfotest.Compare(t, Tput, test.env, test.stdin, test.args...)
	}
}

// TestRunVariables compares runs whose strings share a variable, as the colors
// and the attributes of a Wyse 350 do.
func TestRunVariables(t *testing.T) {
	tinfotest.Need(t, "wy350")
	env := []string{"TERM=wy350"}
	tinfotest.Compare(t, Tput, env, "setf 4\nsgr 0 0 0 0 0 0 0 0 0\nsgr 0 0 0 1 0 0 0 0 0\nsetf 2\n", "-S")
	tinfotest.Compare(t, Tput, env, "", strings.Fields("setf 4 sgr 0 0 0 0 0 0 0 0 0 setf 2")...)
}
