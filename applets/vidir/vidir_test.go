package vidir

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of vidir and compares the answers with vidir of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Vidir, "vidir", moretest.Runner{})
}

// edit returns an editor that gives its file the text text.
func edit(t *testing.T, text string) *applet.Command {
	return &applet.Command{Name: "edit", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		w, err := inv.OpenFile(inv.Args[1], vfs.O_WRONLY|vfs.O_TRUNC, 0)
		if err != nil {
			t.Error(err)
			return applet.Exit(1)
		}
		defer w.Close()
		if _, err := io.WriteString(w, text); err != nil {
			t.Error(err)
		}
		return applet.Exit(0)
	}}
}

// runEdit runs vidir on the files of inv with an editor that writes text.
func runEdit(t *testing.T, inv *applet.Invocation, text string, args ...string) (applet.Result, string, string) {
	t.Helper()
	inv.Env = append(inv.Env, "EDITOR=edit")
	inv.Runner = moretest.Runner{Extra: applettest.Programs{"edit": edit(t, text)}}
	return moretest.Run(context.Background(), Vidir, inv, args...)
}

// TestOwnAnswers checks where vidir is more careful than the reference.
func TestOwnAnswers(t *testing.T) {
	file := func(p, data string) applettest.File { return applettest.File{Path: p, Data: data} }
	dir := func(p string) applettest.File { return applettest.File{Path: p, Dir: true} }
	ab := []applettest.File{file("a", "A"), file("b", "B")}
	for _, tt := range []struct {
		name   string
		files  []applettest.File
		args   []string
		text   string
		status int
		out    string
		errOut string
		want   string
	}{
		{"spaces in place of the tab change nothing", ab, []string{"a", "b"}, "1\tz\n2    b\n", 25, "", "vidir: unable to parse line \"2    b\", aborting\n", "a=A b=B"},
		{"a line without a number changes nothing", ab, []string{"a", "b"}, "1\tz\nb\n", 25, "", "vidir: unable to parse line \"b\", aborting\n", "a=A b=B"},
		{"a number twice changes nothing", ab, []string{"a", "b"}, "1\tz\n1\ty\n", 25, "", "vidir: unknown item number 1\n", "a=A b=B"},
		{"a number that is too large changes nothing", ab, []string{"a", "b"}, "1\tz\n3\ty\n", 25, "", "vidir: unknown item number 3\n", "a=A b=B"},
		{"a number past every integer changes nothing", ab, []string{"a", "b"}, "99999999999999999999\ty\n", 25, "", "vidir: unknown item number 99999999999999999999\n", "a=A b=B"},
		{"the number zero changes nothing", ab, []string{"a", "b"}, "0\ty\n", 25, "", "vidir: unknown item number 0\n", "a=A b=B"},
		{"a control character in a new name changes nothing", ab, []string{"a", "b"}, "2\ty\n1\tz\x1b\n", 25, "", "vidir: the new name of item 1 has a control character\n", "a=A b=B"},
		{"another path of the same name", ab, []string{"-v", "./a"}, "1\ta\n", 0, "", "", "a=A b=B"},
		{"one file with two names in the list", ab, []string{"a", "./a"}, "1\ta\n", 1, "", "vidir: ./a stays, because it is a\n", "a=A b=B"},
		{"one name twice in the list", ab, []string{"a", "a"}, "1\ta\n", 0, "", "", "a=A b=B"},
		{"the target has another path in the list", ab, []string{"-v", "a", "./b"}, "1\tb\n", 0, "'b' -> 'b~'\n'a' => 'b'\nremoved 'b~'\n", "", "b=A"},
		{"a directory that is not empty", []applettest.File{dir("d"), file("d/x", "X")}, []string{"-v", "."}, "", 1, "removed './tmp'\n", "vidir: failed to remove ./d: Directory not empty\n", "d/ d/x=X"},
		{"a file does not become a directory", ab, []string{"a"}, "1\tb/\n", 1, "", "vidir: failed to rename a to b/: Not a directory\n", "a=A b=B"},
		{"a file as a directory of a new name", ab, []string{"-v", "a", "b"}, "1\tb/x\n2\tc\n", 1, "'b' => 'c'\n", "vidir: failed to rename a to b/x: Not a directory\n", "a=A c=B"},
		{"a file in a directory that moves away", []applettest.File{dir("d"), file("d/x", "X"), file("d/y", "Y")}, []string{"-v", "d"}, "1\td\n2\td/y\n", 1, "'d' -> 'd~'\n'd~/x' => 'd'\n", "vidir: failed to rename d~/y to d/y: Not a directory\n", "d=X d~/ d~/y=Y"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				// Windows has one error for both.
				tt.errOut = strings.ReplaceAll(tt.errOut, "Not a directory", "No such file or directory")
			}
			inv := moretest.Tree(t, tt.files...)
			res, out, errOut := runEdit(t, inv, tt.text, tt.args...)
			if res != applet.Exit(tt.status) || out != tt.out || errOut != tt.errOut {
				t.Errorf("%v, %q, %q, want %d, %q, %q", res, out, errOut, tt.status, tt.out, tt.errOut)
			}
			if got := moretest.Names(t, inv); got != tt.want {
				t.Errorf("files %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLosesNothing gives vidir random names, and checks that each file whose
// line stays keeps its data under some name.
func TestLosesNothing(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "d/a", "d/b", "d/e", "d/e/a", "n/a", "n/m/b", "a~", "b~", "a~1", "./a", "./d", ".//b", "d/", "d/../a", "l", "l/a", "l/b", "h", "x/a", "x"}
	files := []applettest.File{
		{Path: "a", Data: "1"}, {Path: "b", Data: "2"}, {Path: "c", Data: "3"}, {Path: "a~", Data: "4"},
		{Path: "d", Dir: true}, {Path: "d/a", Data: "5"}, {Path: "d/b", Data: "6"}, {Path: "d/e", Dir: true}, {Path: "d/e/a", Data: "7"},
		{Path: "l", Link: "d"}, {Path: "x", Dir: true}, {Path: "x/a", Link: "../a"},
	}
	places := []string{"a", "b", "c", "a~", "d", "d/a", "d/b", "d/e", "d/e/a", "l", "l/a", "l/b", "./a", "d/../b", "x/a", "x", "nosuch"}
	rnd := rand.New(rand.NewPCG(1, 2))
	for run := range 4000 {
		inv := moretest.Tree(t, files...)
		var out, errOut strings.Builder
		inv.Args, inv.Applet, inv.Stdout, inv.Stderr = []string{"vidir"}, "vidir", &out, &errOut
		v := &vidir{ctx: context.Background(), inv: inv, verbose: true}
		for _, i := range rnd.Perm(len(places))[:1+rnd.IntN(len(places))] {
			v.add(places[i])
		}
		// gone holds the data of the files whose line goes.
		gone := make(map[string]bool)
		var lines []string
		for i, it := range v.items {
			name := it.name
			switch rnd.IntN(5) {
			case 0:
				data, err := fs.ReadFile(inv.FS.(fs.FS), rooted(t, inv, name))
				if fi, lerr := inv.Lstat(name); err == nil && lerr == nil && fi.Mode().IsRegular() {
					gone[string(data)] = true
				}
				continue
			case 1, 2:
				name = names[rnd.IntN(len(names))]
			}
			lines = append(lines, fmt.Sprintf("%d\t%s", i+1, name))
		}
		rnd.Shuffle(len(lines), func(i, j int) { lines[i], lines[j] = lines[j], lines[i] })
		changes, err := v.parse(lines)
		if err != nil {
			t.Fatal(err)
		}
		if !v.apply(changes) {
			t.Fatal("the context ended")
		}
		after := moretest.Names(t, inv)
		for _, data := range []string{"1", "2", "3", "4", "5", "6", "7"} {
			if !strings.Contains(after+" ", "="+data+" ") && !gone[data] {
				t.Fatalf("run %d: the data %s is lost\nitems %v\nlines %q\nfiles %s\noutput\n%s%s", run, data, v.items, lines, after, out.String(), errOut.String())
			}
		}
	}
}

// rooted returns the name of the file system for the path p of inv.
func rooted(t *testing.T, inv *applet.Invocation, p string) string {
	t.Helper()
	_, name, err := inv.Resolve(p)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

// TestCaseOfAName renames a file of the system to its name in capitals. The
// file systems of macOS and Windows find the file under both names.
func TestCaseOfAName(t *testing.T) {
	ns := vfs.OS()
	inv := &applet.Invocation{FS: ns, Dir: filepath.ToSlash(t.TempDir()), Umask: 0o022}
	w, err := inv.OpenFile("name", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	inv.Args, inv.Applet, inv.Stdout, inv.Stderr = []string{"vidir"}, "vidir", &out, &errOut
	v := &vidir{ctx: context.Background(), inv: inv, verbose: true}
	if err := v.collect("."); err != nil {
		t.Fatal(err)
	}
	v.apply([]change{{0, "./NAME"}})
	if out.String() != "'./name' => './NAME'\n" || errOut.String() != "" || v.status != 0 {
		t.Errorf("status %d, %q, %q", v.status, out.String(), errOut.String())
	}
	fsys, rel, err := inv.Resolve(".")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(fsys, rel)
	if err != nil || len(entries) != 1 || entries[0].Name() != "NAME" {
		t.Errorf("the folder holds %v, %v", entries, err)
	}
}

// TestHardLink checks that two hard links are two names.
func TestHardLink(t *testing.T) {
	inv := moretest.Tree(t, applettest.File{Path: "a", Data: "A"})
	if err := vfs.Link(inv.FS.(fs.FS), "w/a", "w/b"); err != nil {
		t.Fatal(err)
	}
	res, out, errOut := runEdit(t, inv, "1\tb\n", "-v", "a")
	if res != applet.Exit(0) || out != "'b' -> 'b~'\n'a' => 'b'\n" || errOut != "" || moretest.Names(t, inv) != "b=A b~=A" {
		t.Errorf("%v, %q, %q, %s", res, out, errOut, moretest.Names(t, inv))
	}
}

// TestNamesOfTheInput checks the operand "-": the editor gets the terminal,
// and without one vidir changes nothing.
func TestNamesOfTheInput(t *testing.T) {
	inv := moretest.Tree(t, applettest.File{Path: "a", Data: "A"})
	inv.Stdin = strings.NewReader("a\n\n")
	res, _, errOut := runEdit(t, inv, "", "-")
	// The rest of the message is the error of the system for its terminal.
	if res != applet.Exit(6) || !strings.HasPrefix(errOut, "vidir: no terminal for the editor: ") || moretest.Names(t, inv) != "a=A" {
		t.Errorf("without a terminal: %v, %q, %s", res, errOut, moretest.Names(t, inv))
	}
	if err := vfs.Mkdir(inv.FS.(fs.FS), "dev", 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := inv.OpenFile("/dev/tty", vfs.O_WRONLY|vfs.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	inv.Stdin = strings.NewReader("a\n\n")
	res, _, errOut = runEdit(t, inv, "1\tz\n", "-")
	if res != applet.Exit(0) || errOut != "" || moretest.Names(t, inv) != "z=A" {
		t.Errorf("with a terminal: %v, %q, %s", res, errOut, moretest.Names(t, inv))
	}
}

// TestCancel checks that vidir changes nothing when its context ends while
// the editor runs.
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(&applet.SignalCause{Signal: applet.SIGINT})
	inv := moretest.Tree(t, applettest.File{Path: "a", Data: "A"})
	inv.Env = append(inv.Env, "EDITOR=edit")
	inv.Runner = moretest.Runner{Extra: applettest.Programs{"edit": edit(t, "")}}
	if res, _, _ := moretest.Run(ctx, Vidir, inv, "a"); res.Signal != applet.SIGINT || moretest.Names(t, inv) != "a=A" {
		t.Errorf("%v, %s", res, moretest.Names(t, inv))
	}
}
