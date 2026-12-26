package termcap

import (
	"flag"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// update writes builtin.txt again, from the database of this system:
//
//	go test ./internal/termcap -run TestBuiltin -update
var update = flag.Bool("update", false, "write builtin.txt from the database of this system")

// builtinNames are the terminals in the program: the ones that a pane has, and
// those of common terminal programs and consoles.
var builtinNames = strings.Fields(`
	alacritty ansi cons25 contour cygwin foot ghostty gnome-256color iterm2
	konsole-256color linux mlterm ms-terminal pccon putty-256color rxvt
	rxvt-256color screen screen-256color st-256color tmux tmux-256color
	tmux-direct vt100 vt220 vte-256color wezterm wsvt25 xterm xterm-256color
	xterm-color xterm-direct`)

func TestBuiltin(t *testing.T) {
	if *update {
		var b strings.Builder
		for _, name := range builtinNames {
			caps, err := Read(name, os.Getenv)
			if err != nil {
				t.Fatal(err)
			}
			b.WriteString(name + "\n")
			for _, c := range caps {
				b.WriteString("\t" + strconv.QuoteToASCII(c) + "\n")
			}
		}
		if err := os.WriteFile("builtin.txt", []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, name := range builtinNames {
		caps := readBuiltin(name)
		if len(caps) < 30 {
			t.Errorf("%s has %d capabilities", name, len(caps))
		}
		if !slices.ContainsFunc(caps, func(c string) bool { return strings.HasPrefix(c, "clear=") }) {
			t.Errorf("%s cannot clear its screen", name)
		}
	}
	if caps := readBuiltin("no-such-terminal"); caps != nil {
		t.Errorf("a terminal that does not exist has %q", caps)
	}
	// A server finds these when no database has them.
	caps, err := Read("xterm-256color", func(string) string { return "" })
	if err != nil || len(caps) == 0 {
		t.Errorf("reading xterm-256color: %v", err)
	}
}
