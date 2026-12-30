package toe

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/internal/terminals"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of toe and compares the answers with toe of
// ncurses.
func TestGolden(t *testing.T) { applettest.Golden(t, Toe) }

// TestReference compares toe with its reference on the database of this host.
// Without -s, the reference lists the terminals in the order of the file system,
// and hail lists them in the order of their names.
func TestReference(t *testing.T) {
	tinfotest.Need(t)
	const db = "/usr/share/terminfo"
	for _, args := range []string{
		"-s", "-as", "-hs", "-ahs", "-s " + db, "-s " + db + " " + db, "-s " + db + " /nonexistent " + db + "/x", "/nonexistent", "-sv9 " + db,
	} {
		tinfotest.Compare(t, Toe, nil, "", strings.Fields(args)...)
	}
	got, want := tinfotest.Run(Toe, nil, ""), tinfotest.Reference(t, "toe", nil, "")
	a, b := strings.Split(got.Stdout, "\n"), strings.Split(want.Stdout, "\n")
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) || got.Status != want.Status {
		t.Errorf("toe lists %d terminals with the status %d, want %d and %d", len(a), got.Status, len(b), want.Status)
	}
}

// TestNoDatabase lists the terminals of the list in hail on a system without a
// database.
func TestNoDatabase(t *testing.T) {
	got := tinfotest.RunBare(Toe, nil, "", "-h")
	if got.Status != 0 || !strings.HasPrefix(got.Stdout, "#\n#$HAIL:\n#\n") {
		t.Fatalf("got %s", got)
	}
	for _, name := range []string{"xterm-256color", "vt100", "linux", "tmux-256color"} {
		if !strings.Contains(got.Stdout, "\n"+name) {
			t.Errorf("toe does not list %s", name)
		}
	}
	if got := tinfotest.RunBare(Toe, nil, "", "/usr/share/terminfo"); got != (tinfotest.Answer{}) {
		t.Errorf("a folder that is not there gives %s", got)
	}
}

// sourceText is a file of the source form.
const sourceText = `# A comment.
base|the common part, am, cols#80,
one|first|the first terminal, xenl, use=base,
two|the second terminal, use=first, use=base, use=elsewhere,
three, am,
`

// TestSource reads a file of the source form.
func TestSource(t *testing.T) {
	file := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(file, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}
	const list = "base      \tthe common part\none       \tthe first terminal\n" +
		"two       \tthe second terminal\nthree     \t(No description)\n"
	for _, test := range []struct {
		args   []string
		stdout string
	}{
		{[]string{"-u", file}, "one: base\ntwo: first base elsewhere\n"},
		{[]string{"-U", file}, "base: one two\none: two\n"},
		{[]string{file}, list},
		{[]string{"-h", file}, "#\n#" + file + ":\n#\n" + list},
	} {
		got := tinfotest.Run(Toe, nil, "", test.args...)
		if want := (tinfotest.Answer{Stdout: test.stdout}); got != want {
			t.Errorf("%q: got %s, want %s", test.args, got, want)
		}
	}
	for _, flag := range []string{"-u", "-U"} {
		got := tinfotest.Run(Toe, nil, "", flag, file+".missing")
		if got.Status != 1 || got.Stdout != "" || !strings.Contains(got.Stderr, "can't open") {
			t.Errorf("%s with a missing file gives %s", flag, got)
		}
	}
	t.Run("reference", func(t *testing.T) {
		tinfotest.Need(t)
		tinfotest.Compare(t, Toe, nil, "", "-u", file)
		tinfotest.Compare(t, Toe, nil, "", "-U", file)
	})
}

// TestCompiledFile gives toe a compiled entry, which is not a text file.
func TestCompiledFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "vt100")
	if err := os.WriteFile(file, terminals.Read("vt100"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{file}, {"-u", file}, {"-U", file}} {
		if got := tinfotest.Run(Toe, nil, "", args...); got != (tinfotest.Answer{}) {
			t.Errorf("%q gives %s", args, got)
		}
	}
}

// TestSystemSource runs toe on FreeBSD and NetBSD, whose database is one text
// file.
func TestSystemSource(t *testing.T) {
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/"}
	files := tinfo.Sources(inv)
	if len(files) == 0 || len(tinfo.Databases(inv)) != 0 {
		t.Skip("the database of this system is not one text file")
	}
	got := tinfotest.Run(Toe, nil, "", "-h")
	if got.Status != 0 || got.Stderr != "" || !strings.HasPrefix(got.Stdout, "#\n#"+files[0]+":\n#\n") {
		t.Fatalf("got %s, want the terminals of %s", got, files[0])
	}
	if n := strings.Count(got.Stdout, "\n"); n < 500 || !strings.Contains(got.Stdout, "\nvt100") {
		t.Errorf("toe lists %d lines", n)
	}
}
