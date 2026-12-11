package sdiff

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/diff"
	"github.com/xo/hail/vfs"
)

// editScript stands in for the script edit.sh of the cases, which adds the
// line "edited" to the file that it edits.
var editScript = &applet.Command{Name: "edit.sh", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	f, err := inv.OpenFile(inv.Args[1], vfs.O_WRONLY|vfs.O_APPEND, 0)
	if err != nil {
		inv.Error(err)
		return applet.Exit(1)
	}
	defer f.Close()
	if _, err := f.Write([]byte("edited\n")); err != nil {
		inv.Error(err)
		return applet.Exit(1)
	}
	return applet.Exit(0)
}}

// failScript stands in for the script fail.sh of the cases, which ends
// with the status 3.
var failScript = &applet.Command{Name: "fail.sh", Run: func(context.Context, *applet.Invocation) applet.Result {
	return applet.Exit(3)
}}

// programs are the programs that the cases of sdiff run.
var programs = applettest.Programs{"diff": diff.Diff, "edit.sh": editScript, "fail.sh": failScript}

// TestGolden runs the cases of sdiff and compares the answers with GNU
// sdiff.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Sdiff, "sdiff", programs)
}

// TestMerge runs a merge with each command, and checks the output file,
// the prompts and the file that the editor gets.
func TestMerge(t *testing.T) {
	var edited []string
	editor := &applet.Command{Name: "editor", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		f, err := inv.Open(inv.Args[1])
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		var b bytes.Buffer
		_, _ = b.ReadFrom(f)
		f.Close()
		edited = append(edited, b.String())
		w, err := inv.OpenFile(inv.Args[1], vfs.O_WRONLY|vfs.O_TRUNC, 0)
		if err != nil {
			inv.Error(err)
			return applet.Exit(1)
		}
		_, _ = w.Write([]byte("new\n"))
		w.Close()
		return applet.Exit(0)
	}}
	files := []applettest.File{
		{Path: "a", Data: "1\n2\n3\n4\n5\n6\n"},
		{Path: "b", Data: "1\nB\n3\n5\nX\nY\n"},
		{Path: "tmp", Dir: true},
	}
	tests := []struct {
		name   string
		stdin  string
		status int
		out    string
		edited []string
	}{
		{"left", "l\nl\nl\n", 1, "1\n2\n3\n4\n5\n6\n", nil},
		{"right", "r\nr\nr\n", 1, "1\nB\n3\n5\nX\nY\n", nil},
		{"mixed", "1\n2\nl\n", 1, "1\n2\n3\n5\n6\n", nil},
		{"quit", "l\nq\n", 2, "1\n2\n3\n", nil},
		{"end", "r\n", 2, "1\nB\n3\n", nil},
		{"edit", "ed\neb\ne\n", 1, "1\nnew\n3\nnew\n5\nnew\n", []string{"--- a 2\n2\n+++ b 2\nB\n", "4\n", ""}},
		{"edit one side", "el\ner\ne2\n", 1, "1\nnew\n3\nnew\n5\nnew\n", []string{"2\n", "", "X\nY\n"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			edited = nil
			c := &applettest.Case{
				Name:  test.name,
				Args:  []string{"sdiff", "-w", "40", "-o", "out", "a", "b"},
				Stdin: test.stdin,
				Env:   []string{"EDITOR=editor", "TMPDIR=/w/tmp"},
				Files: files,
			}
			ans, err := applettest.RunWith(Sdiff, c, applettest.Programs{"editor": editor})
			if err != nil {
				t.Fatal(err)
			}
			if ans.Status != test.status {
				t.Errorf("status %d, want %d: %s", ans.Status, test.status, ans.Stderr)
			}
			var out string
			for _, f := range ans.Files {
				switch {
				case f.Path == "out":
					out = f.Data
				case strings.HasPrefix(f.Path, "tmp/"):
					t.Errorf("the temporary file %s is left", f.Path)
				}
			}
			if out != test.out {
				t.Errorf("out %q, want %q", out, test.out)
			}
			if strings.Join(edited, "|") != strings.Join(test.edited, "|") {
				t.Errorf("edited %q, want %q", edited, test.edited)
			}
		})
	}
}

// TestCounts checks that the counts of a line of control read as
// strtoimax reads them.
func TestCounts(t *testing.T) {
	tests := []struct {
		line       string
		llen, rlen int64
		ok         bool
	}{
		{"c1,2", 1, 2, true},
		{"i10,0", 10, 0, true},
		{"c,3", 0, 3, true},
		{"c ,3", 0, 0, false},
		{"c +1, -0", 1, 0, true},
		{"c-1,2", 0, 0, false},
		{"c1,2x", 0, 0, false},
		{"c1;2", 0, 0, false},
		{"c99999999999999999999,1", 0, 0, false},
		{"", 0, 0, false},
	}
	for _, test := range tests {
		llen, rlen, ok := counts([]byte(test.line))
		if ok != test.ok || llen != test.llen || rlen != test.rlen {
			t.Errorf("counts(%q) = %d, %d, %v, want %d, %d, %v", test.line, llen, rlen, ok, test.llen, test.rlen, test.ok)
		}
	}
}

// TestExpand checks the name of the file in a directory operand.
func TestExpand(t *testing.T) {
	tests := []struct {
		name  string
		dir   bool
		other string
		want  string
	}{
		{"a", false, "b", "a"},
		{"d", true, "x/b", "d/b"},
		{"d/", true, "b//", "d/b"},
		{"d", true, "/", "d//"},
	}
	for _, test := range tests {
		if got := expand(test.name, test.dir, test.other); got != test.want {
			t.Errorf("expand(%q, %v, %q) = %q, want %q", test.name, test.dir, test.other, got, test.want)
		}
	}
}
