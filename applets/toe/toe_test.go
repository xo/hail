package toe

import (
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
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

// TestMissing asks for the parts that hail leaves out.
func TestMissing(t *testing.T) {
	for _, flag := range []string{"-u", "-U"} {
		if got := tinfotest.RunBare(Toe, nil, "", flag, "x"); got.Status != 1 || !strings.Contains(got.Stderr, "does not support "+flag) {
			t.Errorf("%s: got %s", flag, got)
		}
	}
}

// TestSystemSource runs toe on FreeBSD and NetBSD, whose database is one text
// file. toe cannot list it, and says so.
func TestSystemSource(t *testing.T) {
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/"}
	files := tinfo.Sources(inv)
	if len(files) == 0 || len(tinfo.Databases(inv)) != 0 {
		t.Skip("the database of this system is not one text file")
	}
	got := tinfotest.Run(Toe, nil, "", "-h")
	if got.Status != 0 || !strings.HasPrefix(got.Stdout, "#\n#$HAIL:\n#\n") || !strings.Contains(got.Stderr, files[0]) {
		t.Errorf("got %s, want the list in hail and a message about %s", got, files[0])
	}
}
