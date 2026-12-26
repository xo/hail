//go:build unix

package server

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/feature"
)

// referenceDir is the folder with the source and the program of C tmux. It
// skips the test when they are not there.
func referenceDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "test", ".oracle", "current"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tmux")); err != nil {
		t.Skip("C tmux is not built, see test/oracle/build.sh")
	}
	return dir
}

// sourceNames returns what the first group of a pattern finds in the text of a
// C file between start and end.
func sourceNames(t *testing.T, file, start, end, pattern string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if start != "" {
		_, text, _ = strings.Cut(text, start)
		text, _, _ = strings.Cut(text, end)
	}
	matches := regexp.MustCompile(pattern).FindAllStringSubmatch(text, -1)
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		names = append(names, m[1])
	}
	return names
}

func compareNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(want) == 0 {
		t.Fatalf("no %s in the source of C tmux", what)
	}
	for _, name := range want {
		if !slices.Contains(got, name) {
			t.Errorf("the %s %q is missing", what, name)
		}
	}
	for _, name := range got {
		if !slices.Contains(want, name) {
			t.Errorf("C tmux has no %s %q", what, name)
		}
	}
}

// TestVariables compares the names of the variables with the table of C tmux.
func TestVariables(t *testing.T) {
	t.Parallel()
	table := formatVariables()
	names := make([]string, 0, len(table))
	for _, v := range table {
		names = append(names, v.name)
	}
	if !slices.IsSorted(names) {
		t.Error("the variables are not in the order of their names")
	}
	file := filepath.Join(referenceDir(t), "format.c")
	compareNames(t, "variable", names, sourceNames(t, file, "format_table[] = {", "\n};", `\{ "(\w+)",`))
}

// TestCopyCommandNames does the same for the names of the commands of the copy mode.
func TestCopyCommandNames(t *testing.T) {
	t.Parallel()
	names := make([]string, 0, len(copyCommands))
	for _, c := range copyCommands {
		names = append(names, c.name)
	}
	file := filepath.Join(referenceDir(t), "window-copy.c")
	compareNames(t, "command", names, sourceNames(t, file, "window_copy_cmd_table[] = {", "\n};", `\.command = "([^"]+)"`))
}

// TestFeatureNames does the same for the features of a terminal.
func TestFeatureNames(t *testing.T) {
	t.Parallel()
	var names []string
	for _, f := range feature.Set(-1).All() {
		names = append(names, f.Name)
	}
	file := filepath.Join(referenceDir(t), "tty-features.c")
	compareNames(t, "feature", names, sourceNames(t, file, "", "", `struct tty_feature tty_feature_\w+ = \{\s*"(\w+)"`))
}

// TestAddedVariables looks for the variables that C tmux adds to the formats of
// one command, one mode or one event. The port must name each of them.
func TestAddedVariables(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(referenceDir(t), "*.c"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		names = append(names, sourceNames(t, file, "", "", `format_add(?:_tv|_cb)?\(\w+,\s*"(\w+)"`)...)
	}
	if len(names) == 0 {
		t.Fatal("no variable in the source of C tmux")
	}
	ours, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var source strings.Builder
	for _, file := range append(ours, "../format/loop.go") {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		source.Write(b)
	}
	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		// The variables of a popup get their prefix from one function.
		if !strings.Contains(source.String(), `"`+strings.TrimPrefix(name, "popup_")+`"`) {
			t.Errorf("the variable %q is missing", name)
		}
	}
}

// onlyHere matches what this tmux has and the reference has not, because the
// reference is built without utempter (D112).
var onlyHere = regexp.MustCompile(`(?m)^utmp on\n`) //nolint:gochecknoglobals // a table of a test

// TestNames compares everything that a user can name: the commands, the keys,
// the options and the hooks, each with what tmux says about it.
func TestNames(t *testing.T) {
	t.Parallel()
	reference, port := filepath.Join(referenceDir(t), "tmux"), build(t)
	for _, test := range []struct {
		name string
		env  []string
	}{
		{"plain", nil},
		{"an editor", []string{"EDITOR=emacs"}},
		{"vi", []string{"EDITOR=emacs", "VISUAL=/usr/bin/vi"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			both := [2]*oneTmux{newTmux(t, reference), newTmux(t, port)}
			for _, o := range both {
				o.env = append(o.env, test.env...)
				if out := o.run(t, "new-session", "-d", "-x", "80", "-y", "24", "exec sleep 100"); out != "" {
					t.Fatalf("%s: %s", o.path, out)
				}
			}
			compare := func(args ...string) string {
				t.Helper()
				want := changing.ReplaceAllString(both[0].run(t, args...), "$1")
				got := changing.ReplaceAllString(both[1].run(t, args...), "$1")
				if got = onlyHere.ReplaceAllString(got, ""); got != want {
					w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
					i := 0
					for i < min(len(w), len(g))-1 && w[i] == g[i] {
						i++
					}
					t.Errorf("%q: line %d is %q, C tmux has %q", args, i+1, g[i], w[i])
				}
				return want
			}
			for _, args := range nameLists {
				compare(args...)
			}
			if test.env != nil {
				return
			}
			// Each command says by its name and its alias how to use it.
			for line := range strings.Lines(compare("list-commands", "-F", "#{command_list_name} #{command_list_alias}")) {
				for _, name := range strings.Fields(line) {
					compare("list-commands", name)
					compare(name, "-!")
				}
			}
		})
	}
}

// nameLists are the commands that list names.
var nameLists = [][]string{ //nolint:gochecknoglobals // a table of a test
	{"list-commands"},
	{"list-keys"}, {"list-keys", "-a"}, {"list-keys", "-N"}, {"list-keys", "-N", "-a"},
	{"list-keys", "-F", "#{key_table} #{key_string} #{key_repeat} #{key_note} #{key_command}"},
	{"list-keys", "-T", "root"}, {"list-keys", "-T", "prefix"}, {"list-keys", "-T", "copy-mode"}, {"list-keys", "-T", "copy-mode-vi"},
	{"list-keys", "-N", "-T", "root"}, {"list-keys", "-N", "-T", "prefix"},
	{"list-keys", "-N", "-T", "copy-mode"}, {"list-keys", "-N", "-T", "copy-mode-vi"},
	{"show-options", "-s"}, {"show-options", "-g"}, {"show-options", "-g", "-w"}, {"show-options", "-g", "-p"},
	{"show-options", "-s", "-H"}, {"show-options", "-g", "-H"}, {"show-options", "-g", "-w", "-H"},
	{"show-options", "-A"}, {"show-options", "-w", "-A"}, {"show-options", "-p", "-A"},
	{"show-window-options", "-g"}, {"show-hooks"}, {"show-hooks", "-g"}, {"show-hooks", "-g", "-w"},
}
