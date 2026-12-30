package termcap

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// update writes testdata/builtin.txt again, from the entries of the package
// terminals:
//
//	go test ./guests/tmux/internal/termcap -run TestBuiltin -update
var update = flag.Bool("update", false, "write testdata/builtin.txt from the entries in the program")

// TestBuiltin compares what a client reads without a database with
// testdata/builtin.txt. There, a line has the name of a terminal, or a capability
// after a tab, as a string of Go.
func TestBuiltin(t *testing.T) {
	var b strings.Builder
	for name := range strings.FieldsSeq(builtinNames) {
		caps := readBuiltin(name)
		if len(caps) < 30 {
			t.Errorf("%s has %d capabilities", name, len(caps))
		}
		if !slices.ContainsFunc(caps, func(c string) bool { return strings.HasPrefix(c, "clear=") }) {
			t.Errorf("%s cannot clear its screen", name)
		}
		b.WriteString(name + "\n")
		for _, c := range caps {
			b.WriteString("\t" + strconv.QuoteToASCII(c) + "\n")
		}
	}
	file := filepath.Join("testdata", "builtin.txt")
	if *update {
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got, lines := strings.Split(b.String(), "\n"), strings.Split(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n")
	for i := range min(len(got), len(lines)) {
		if got[i] != lines[i] {
			t.Fatalf("line %d: got %q, want %q", i+1, got[i], lines[i])
		}
	}
	if len(got) != len(lines) {
		t.Errorf("got %d lines, want %d", len(got), len(lines))
	}
	// The applets know more terminals and more names than a client of tmux.
	for _, name := range []string{"no-such-terminal", "", " ", "xterm xterm-256color", "dumb", "xterm-ghostty", "vt100-am"} {
		if caps := readBuiltin(name); caps != nil {
			t.Errorf("the terminal %q, which a client does not know, has %q", name, caps)
		}
	}
	// A server finds these when no database has them.
	caps, err := Read("xterm-256color", func(string) string { return "" })
	if err != nil || len(caps) == 0 {
		t.Errorf("reading xterm-256color: %v", err)
	}
}
