package tput

import (
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of tput and compares the answers with tput of
// ncurses.
func TestGolden(t *testing.T) { applettest.Golden(t, Tput) }

// TestNoDatabase asks for the capabilities of terminals that the system does
// not know.
func TestNoDatabase(t *testing.T) {
	for _, test := range []struct{ term, args, want string }{
		{"xterm-256color", "colors", "256\n"},
		{"tmux-256color", "setaf 3", "\x1b[33m"},
		{"xterm", "cup 1 2", "\x1b[2;3H"},
		{"linux", "sgr0", "\x1b[m\x0f"},
	} {
		if got := tinfotest.RunBare(Tput, []string{"TERM=" + test.term}, "", strings.Fields(test.args)...); got.Stdout != test.want || got.Status != 0 {
			t.Errorf("%s: %s: got %s; want %q", test.term, test.args, got, test.want)
		}
	}
	// The names of termcap work as in tput of FreeBSD.
	for args, want := range map[string]string{
		"Co": "256\n", "co": "80\n", "ma": "-1\n", "cl": "\x1b[H\x1b[2J\x1b[3J", "cm 1 2": "\x1b[2;3H", "AF 3 me": "\x1b[33m\x1b(B\x1b[m",
		"am Co": "256\n",
	} {
		if got := tinfotest.RunBare(Tput, []string{"TERM=xterm-256color"}, "", strings.Fields(args)...); got.Stdout != want || got.Status != 0 {
			t.Errorf("tput %s gives %s; want %q", args, got, want)
		}
	}
	for args, want := range map[string]int{"hc": statusAbsent, "zz": statusCapability, "Colors": statusCapability} {
		if got := tinfotest.RunBare(Tput, []string{"TERM=xterm-256color"}, "", args); got.Status != want {
			t.Errorf("tput %s gives %s; want the status %d", args, got, want)
		}
	}
	if got := tinfotest.RunBare(Tput, []string{"TERM=bogus"}, "", "cols"); got.Status != statusTerminal {
		t.Errorf("an unknown terminal: got %s", got)
	}
}

// TestVariables sets a variable and reads it. The next string of the same run
// sees the value. Another run starts with variables that are 0, because the
// applet shares its process.
func TestVariables(t *testing.T) {
	set, get := []byte("%p1%PA"), []byte("%gA%d")
	var run, next variables
	print(set, analyze(set), []any{7}, &run)
	if got := print(get, analyze(get), make([]any, maxParams), &run); got != "7" {
		t.Errorf("in the same run, the variable is %q, want 7", got)
	}
	if got := print(get, analyze(get), make([]any, maxParams), &next); got != "0" {
		t.Errorf("in the next run, the variable is %q, want 0", got)
	}
}

// TestPadding writes strings with padding to a terminal of 38400 baud. tput of
// ncurses pads the string of clear, and drops the padding of a capability by
// its name, unless that is mandatory.
func TestPadding(t *testing.T) {
	for args, want := range map[string]string{
		"clear":   "\x1b[H\x1b[J" + strings.Repeat("\x00", 213),
		"bold":    "\x1b[1m",
		"cup 3 4": "\x1b[4;5H",
	} {
		var out strings.Builder
		inv := &applet.Invocation{
			Args: append([]string{"tput"}, strings.Fields(args)...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"TERM=vt100"},
		}
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &out)
		if res := Tput.Run(t.Context(), inv); res.Status != 0 || out.String() != want {
			t.Errorf("%s: got %q with the status %d, want %q", args, out.String(), res.Status, want)
		}
	}
}
