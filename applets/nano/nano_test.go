package nano

import (
	"context"
	"io/fs"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// These tests run the whole editor on a terminal in memory, type keys, and
// check the screen through the model of the terminal and the files in
// memory. Each wait has the bound wait (rule 15 of AGENTS.md).

// wait is the bound of each wait of a test.
const wait = 5 * time.Second

// session is one run of the editor in a test.
type session struct {
	t      *testing.T
	tty    *applettest.Console
	mem    *vfs.Mem
	vt     *vt
	cancel context.CancelCauseFunc
	done   chan applet.Result
}

// config changes the options of a run before the editor starts.
type config struct {
	rows, cols int
	uid        int
	opts       func(o *options)
	// env holds more variables of the environment.
	env []string
}

// start runs the editor with the arguments args, in a working directory
// that holds files, on a console of 10 rows of 40 columns.
func start(t *testing.T, args []string, files []applettest.File) *session {
	t.Helper()
	return startWith(t, args, files, config{})
}

// startWith is start with the configuration c.
func startWith(t *testing.T, args []string, files []applettest.File, c config) *session {
	t.Helper()
	if c.rows == 0 {
		c.rows, c.cols = 10, 40
	}
	mem := vfs.NewMemAs(c.uid, c.uid, nil)
	if err := mem.Mkdir("w", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	tty := applettest.NewConsole(applet.WinSize{Rows: uint16(c.rows), Cols: uint16(c.cols)})
	inv := &applet.Invocation{
		Args:   append([]string{"nano"}, args...),
		Stdin:  tty,
		Stdout: tty,
		Stderr: tty,
		FS:     applettest.System(mem),
		Dir:    applettest.Dir,
		Env:    applet.Environ(append([]string{"LC_ALL=C.UTF-8", "TERM=xterm"}, c.env...)),
		Host:   applet.SystemHost(),
		Applet: "nano",
		Direct: true,
	}
	inv.Host.Terms = tty.Terms
	ctx, cancel := context.WithCancelCause(context.Background())
	r := &session{t: t, tty: tty, mem: mem, vt: newVT(c.rows, c.cols), cancel: cancel, done: make(chan applet.Result, 1)}
	go func() {
		o, res, ok := parseAll(inv)
		if !ok {
			r.done <- res
			return
		}
		o.limit, o.budget = shellLimit, shellBudget
		if c.opts != nil {
			c.opts(o)
		}
		r.done <- edit(ctx, inv, o)
	}()
	t.Cleanup(func() {
		cancel(nil)
		tty.Hangup()
		select {
		case res := <-r.done:
			r.done <- res
		case <-time.After(wait):
			t.Error("the editor did not end at the end of the test")
		}
	})
	if err := tty.WaitOpened(wait); err != nil {
		t.Fatalf("%v: %q", err, tty.Output())
	}
	r.idle()
	return r
}

// idle waits until the editor waits for a key, and reads its output into
// the model.
func (r *session) idle() {
	r.t.Helper()
	if err := r.tty.WaitIdle(wait); err != nil {
		r.t.Fatalf("%v\n%s", err, r.screen())
	}
	r.vt.feed(r.tty.Output())
}

// keys types each key, and waits until the editor waits for the next key
// after each one.
func (r *session) keys(keys ...string) {
	r.t.Helper()
	for _, k := range keys {
		r.tty.Type(k)
		r.idle()
	}
}

// screen returns the screen of the model.
func (r *session) screen() string {
	r.vt.feed(r.tty.Output())
	return r.vt.String()
}

// row returns the row i of the screen.
func (r *session) row(i int) string {
	r.vt.feed(r.tty.Output())
	return r.vt.line(i)
}

// wantRow fails when the row i of the screen is not want.
func (r *session) wantRow(i int, want string) {
	r.t.Helper()
	if got := r.row(i); got != want {
		r.t.Errorf("row %d = %q, want %q\n%s", i, got, want, r.screen())
	}
}

// wantScreen fails when the screen does not hold want.
func (r *session) wantScreen(want string) {
	r.t.Helper()
	if s := r.screen(); !strings.Contains(s, want) {
		r.t.Errorf("the screen does not show %q:\n%s", want, s)
	}
}

// wantCursor fails when the cursor is not at the row row and the column
// col.
func (r *session) wantCursor(row, col int) {
	r.t.Helper()
	r.vt.feed(r.tty.Output())
	if r.vt.row != row || r.vt.col != col {
		r.t.Errorf("the cursor is at %d,%d, want %d,%d\n%s", r.vt.row, r.vt.col, row, col, r.screen())
	}
}

// result waits for the end of the editor.
func (r *session) result() applet.Result {
	r.t.Helper()
	select {
	case res := <-r.done:
		r.done <- res
		return res
	case <-time.After(wait):
		r.t.Fatalf("the editor did not end\n%s", r.screen())
	}
	return applet.Result{}
}

// file returns the content of the file name in the working directory, and
// false when it does not exist.
func (r *session) file(name string) (string, bool) {
	r.t.Helper()
	b, err := fs.ReadFile(r.mem, path.Join("w", name))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// wantFile fails when the file name does not hold want.
func (r *session) wantFile(name, want string) {
	r.t.Helper()
	got, ok := r.file(name)
	if !ok {
		r.t.Errorf("no file %s", name)
		return
	}
	if got != want {
		r.t.Errorf("%s holds %q, want %q", name, got, want)
	}
}

// The tests draw the title bar of a build without a version, so that it
// does not depend on the version of the build, which is long in CI.
func init() {
	version = func() string { return "(devel)" }
}

// TestTitleVersion checks that the title bar shows the version of hail
// when it has room, and leaves it out when it has not.
func TestTitleVersion(t *testing.T) {
	version = func() string { return "v1.2.3" }
	t.Cleanup(func() { version = func() string { return "(devel)" } })
	wide := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}}, config{rows: 10, cols: 60})
	wide.wantRow(0, "  hail nano v1.2.3           f")
	narrow := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}}, config{rows: 10, cols: 16})
	narrow.wantRow(0, "  hail nano f")
}

// TestOpen checks the layout of the screen after the editor opens a file:
// the title bar, the text, the status line and the help keys.
func TestOpen(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "one\ntwo\n"}})
	r.wantRow(0, "  hail nano        f")
	if !r.vt.revAt(0, 0) || !r.vt.revAt(0, 39) {
		t.Error("the title bar is not in reverse video")
	}
	r.wantRow(1, "one")
	r.wantRow(2, "two")
	r.wantRow(7, "            [ Read 2 lines ]")
	r.wantRow(8, "^G Help      ^O Write Out ^W Where Is")
	r.wantRow(9, "^X Exit      ^R Read File ^\\ Replace")
	r.wantCursor(1, 0)
	if m, raw := r.tty.Mode(); !raw || m != (applet.Mode{Suspend: true}) {
		t.Errorf("the mode of the terminal is %+v, want Suspend and no flow control", m)
	}
	if !r.vt.alt || !r.vt.shown || !r.vt.paste {
		t.Errorf("alt %v, cursor shown %v, paste %v: want all true", r.vt.alt, r.vt.shown, r.vt.paste)
	}
	r.tty.Type("\x18")
	if res := r.result(); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
	r.vt.feed(r.tty.Output())
	if r.vt.alt || r.vt.paste || !r.vt.shown {
		t.Error("the editor did not give the terminal back its screen")
	}
	if _, raw := r.tty.Mode(); raw {
		t.Error("the terminal kept the raw mode")
	}
}

// TestNewFile checks a name that does not exist, and the empty buffer.
func TestNewFile(t *testing.T) {
	r := start(t, []string{"new"}, nil)
	r.wantScreen("[ New File ]")
	r.keys("hi\r", "\x0f")
	r.wantScreen("File Name to Write: new")
	r.keys("\r")
	r.wantScreen("[ Wrote 1 line ]")
	r.wantFile("new", "hi\n")

	r2 := start(t, nil, nil)
	r2.wantRow(0, "  hail nano    New Buffer")
}

// TestEditSave edits, saves with ^O and leaves with ^X.
func TestEditSave(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "one\ntwo\n"}})
	r.keys("X", "\x1b[B", "\x05", "!", "\r", "new")
	r.wantRow(0, "  hail nano        f          Modified")
	r.wantRow(1, "Xone")
	r.wantRow(2, "two!")
	r.wantRow(3, "new")
	r.keys("\x0f", "\r")
	r.wantScreen("[ Wrote 3 lines ]")
	r.wantFile("f", "Xone\ntwo!\nnew\n")
	r.wantRow(0, "  hail nano        f")
	r.tty.Type("\x18")
	if res := r.result(); res.Status != 0 {
		t.Errorf("status = %d, want 0", res.Status)
	}
}

// TestExitAsks checks that ^X asks to save a changed text, and that N
// leaves it as it was.
func TestExitAsks(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.keys("b", "\x18")
	r.wantScreen("Save modified buffer?")
	r.tty.Type("n")
	r.result()
	r.wantFile("f", "a\n")

	r = start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.keys("b", "\x18", "y")
	r.wantScreen("File Name to Write: f")
	r.tty.Type("\r")
	r.result()
	r.wantFile("f", "ba\n")
}

// TestBackspaceJoin checks the delete keys and the join of lines.
func TestBackspaceJoin(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "ab\ncd\n"}})
	r.keys("\x1b[B", "\x7f")
	r.wantRow(1, "abcd")
	r.wantCursor(1, 2)
	r.keys("\x05", "\x08", "\x01", "\x04")
	r.wantRow(1, "bc")
	r.keys("\x1b[3~", "\x05", "\x04", "\x0f", "\r")
	r.wantFile("f", "c")
}

// TestCutPaste checks ^K, ^U, M-6 and the mark.
func TestCutPaste(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "1\n2\n3\n4\n"}})
	r.keys("\x0b", "\x0b")
	r.wantRow(1, "3")
	r.keys("\x1b[B", "\x15")
	r.wantRow(1, "3")
	r.wantRow(2, "1")
	r.wantRow(3, "2")
	r.wantRow(4, "4")
	// M-6 copies a line and moves down.
	r.keys("\x1b\\", "\x1b6", "\x1b/", "\x15")
	r.wantRow(5, "3")
	// The mark cuts part of a line.
	r.keys("\x1b\\", "\x1e")
	r.wantScreen("[ Mark Set ]")
	r.keys("\x1b[C", "\x0b", "\x0f", "\r")
	r.wantFile("f", "\n1\n2\n4\n3\n")
}

// TestMarkShows checks that the marked text is in reverse video.
func TestMarkShows(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "abcd\n"}})
	r.keys("\x1ba", "\x1b[C", "\x1b[C")
	if !r.vt.revAt(1, 0) || !r.vt.revAt(1, 1) || r.vt.revAt(1, 2) {
		t.Errorf("the marked text is not in reverse video\n%s", r.screen())
	}
	r.keys("\x1ba")
	r.wantScreen("[ Mark Unset ]")
	if r.vt.revAt(1, 0) {
		t.Error("the text stays in reverse video after the mark goes")
	}
}

// TestSearch checks ^W, M-W, ^Q, the modes of the prompt, and a text that
// is not there.
func TestSearch(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "foo\nbar\nFoo\nbaz\n"}})
	r.keys("\x17")
	r.wantScreen("Search:")
	r.keys("foo", "\r")
	r.wantCursor(3, 0)
	r.keys("\x1bw")
	r.wantCursor(1, 0)
	r.wantScreen("[ Search Wrapped ]")
	r.keys("\x17", "\x1bc")
	r.wantScreen("Search [Case Sensitive] [foo]:")
	r.keys("Foo\r")
	r.wantCursor(3, 0)
	r.keys("\x17", "\x1bc", "\x1br", "ba[rz]\r")
	r.wantCursor(4, 0)
	r.keys("\x11", "\r")
	r.wantCursor(2, 0)
	r.keys("\x17", "nothing\r")
	r.wantScreen(`[ "nothing" not found ]`)
	r.keys("\x17", "\x03")
	r.wantScreen("[ Cancelled ]")
}

// TestSearchLimit checks that a search that takes too many steps says so, and
// not that the text holds no match (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	const msg = "the regular expression takes too many st"
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "foo\nbar\nfoo\n"}})
	r.keys("\x17", "\x1br", "(.)\\1\r")
	r.wantScreen(msg)
	r.wantCursor(1, 0)
}

// TestReplace checks ^\ with Y, N and A, and the groups of a regular
// expression.
func TestReplace(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a1 a2\na3\n"}})
	r.keys("\x1c", "a\r", "b\r")
	r.wantScreen("Replace this instance?")
	r.keys("y", "n", "a")
	r.wantScreen("[ Replaced 2 occurrences ]")
	r.keys("\x0f", "\r")
	r.wantFile("f", "b1 a2\nb3\n")

	r = start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "x=1 y=2\n"}})
	r.keys("\x1c", "\x1br", "([a-z])=([0-9])\r", `\2:\1`+"\r", "a", "\x0f", "\r")
	r.wantFile("f", "1:x 2:y\n")
}

// TestUndoRedo checks that M-U takes back a run of typed keys at once, and
// a cut, and that M-E makes them again.
func TestUndoRedo(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "one\n"}})
	r.keys("a", "b", "c")
	r.wantRow(1, "abcone")
	r.keys("\x1bu")
	r.wantRow(1, "one")
	r.wantRow(0, "  hail nano        f")
	r.keys("\x1be")
	r.wantRow(1, "abcone")
	r.keys("\x0b", "\x1bu")
	r.wantRow(1, "abcone")
	r.keys("\x1bu", "\x1bu")
	r.wantScreen("[ Nothing to undo ]")
	r.keys("\x1be", "\x1be", "\x1be")
	r.wantScreen("[ Nothing to redo ]")
}

// TestPaste checks that a bracketed paste is text, with its line ends
// made those of the file, and one change for the undo.
func TestPaste(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "x\r\n"}})
	r.keys("\x1b[200~a\rb\x1b[201~")
	r.wantRow(1, "a")
	r.wantRow(2, "bx")
	r.keys("\x1bu")
	r.wantRow(1, "x")
	r.keys("\x1be", "\x0f", "\r")
	r.wantFile("f", "a\r\nbx\r\n")
}

// TestPasteInParts checks a paste whose end comes in a later read.
func TestPasteInParts(t *testing.T) {
	r := start(t, nil, nil)
	r.tty.Type("\x1b[200~one", "two\x1b[20", "1~!")
	r.idle()
	r.wantRow(1, "onetwo!")
	// The ! after the paste is a change of its own.
	r.keys("\x1bu")
	r.wantRow(1, "onetwo")
	r.keys("\x1bu")
	r.wantRow(1, "")
}

// TestGoTo checks ^_ and +LINE,COLUMN.
func TestGoTo(t *testing.T) {
	data := "a\nbb\nccc\n\tx\n"
	r := start(t, []string{"+3,2", "f"}, []applettest.File{{Path: "f", Data: data}})
	r.wantCursor(3, 1)
	r.keys("\x1f", "2\r")
	r.wantCursor(2, 0)
	r.keys("\x1f", "4,9\r")
	r.wantCursor(4, 8)
	r.keys("\x1f", "-1\r")
	r.wantCursor(5, 0)
	r.keys("\x1f", "x\r")
	r.wantScreen("[ Invalid line or column number ]")
}

// TestPosition checks ^C.
func TestPosition(t *testing.T) {
	r := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "ab\ncd\n"}}, config{rows: 10, cols: 80})
	r.keys("\x1b[B", "\x1b[C", "\x03")
	r.wantScreen("[ line 2/3 (66%), col 2/3 (66%), char 5/7 (71%) ]")
}

// TestMoves checks the keys that move the cursor.
func TestMoves(t *testing.T) {
	var lines []string
	for i := range 30 {
		lines = append(lines, "line "+string(rune('a'+i%26)))
	}
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: strings.Join(lines, "\n") + "\n"}})
	r.keys("\x16")
	// A page is the 6 rows of text less two.
	r.wantRow(1, "line e")
	r.wantCursor(1, 0)
	r.keys("\x19")
	r.wantRow(1, "line a")
	// A jump to a line off the screen puts it in the middle.
	r.keys("\x1b/")
	r.wantRow(1, "line b")
	r.wantCursor(4, 0)
	r.keys("\x1b\\", "\x05")
	r.wantCursor(1, 6)
	r.keys("\x01", "\x06", "\x06")
	r.wantCursor(1, 2)
	r.keys("\x02", "\x0e", "\x10", "\x1b[D", "\x1bOC", "\x1b[H", "\x1b[F")
	r.wantCursor(1, 6)
	r.keys("\x1b[6~", "\x1b[5~")
	r.wantCursor(1, 6)
}

// TestWide checks wide characters, combining marks, tabs, control
// characters and bytes that are not UTF-8: their columns, and that they
// stay in the file as they are.
func TestWide(t *testing.T) {
	data := "中文x\ne\u0301!\n\tT\n\x01\xff\n"
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: data}})
	r.wantRow(1, "中文x")
	r.wantRow(2, "e\u0301!")
	r.wantRow(3, "        T")
	r.wantRow(4, "^A\uFFFD")
	r.keys("\x05")
	r.wantCursor(1, 5)
	r.keys("\x1b[D")
	r.wantCursor(1, 4)
	r.keys("\x1b[B", "\x1b[D")
	r.wantCursor(2, 1)
	r.keys("\x1b[B")
	r.wantCursor(3, 0)
	r.keys("y", "\x0f", "\r")
	r.wantFile("f", "中文x\ne\u0301!\ny\tT\n\x01\xff\n")
}

// TestLineEnds checks that the line ends of DOS, of the old Mac and of a
// mix stay as they are, and that a file without a newline at its end keeps
// that state.
func TestLineEnds(t *testing.T) {
	for _, data := range []string{"a\r\nb\r\n", "a\rb\r", "a\nb\r\nc\n", "a\nb"} {
		r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: data}})
		r.keys("\x05", "!", "\r", "\x0f", "\r")
		eol := "\n"
		switch data[1] {
		case '\r':
			eol = "\r"
			if data[2] == '\n' {
				eol = "\r\n"
			}
		}
		want := "a!" + eol + data[1:]
		r.wantFile("f", want)
	}
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\r\n"}})
	r.wantScreen("[ Read 1 line (DOS format) ]")
}

// TestFinalNewline checks --finalnewline.
func TestFinalNewline(t *testing.T) {
	r := start(t, []string{"--finalnewline", "f"}, []applettest.File{{Path: "f", Data: "a"}})
	r.keys("\x0f", "\r")
	r.wantFile("f", "a\n")
}

// TestTabs checks -T and -E.
func TestTabs(t *testing.T) {
	r := start(t, []string{"-T", "4", "-E", "f"}, []applettest.File{{Path: "f", Data: "\tx\n"}})
	r.wantRow(1, "    x")
	r.keys("\x1b[B", "\t", "y", "\x0f", "\r")
	r.wantFile("f", "\tx\n    y")
}

// TestResize checks that the editor draws its screen again in a new size.
func TestResize(t *testing.T) {
	var lines []string
	for i := range 20 {
		lines = append(lines, "line "+string(rune('a'+i)))
	}
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: strings.Join(lines, "\n")}})
	r.wantScreen("line f")
	if strings.Contains(r.screen(), "line l") {
		t.Fatal("the screen of 10 rows shows line l")
	}
	r.tty.Resize(applet.WinSize{Rows: 16, Cols: 30})
	r.idle()
	r.vt = newVT(16, 30)
	r.vt.feed(r.tty.Output())
	r.wantRow(12, "line l")
	r.wantRow(14, "^G Help        ^O Write Out")
}

// TestLongLine checks that a long line moves sideways with the cursor.
func TestLongLine(t *testing.T) {
	long := strings.Repeat("0123456789", 6)
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: long + "\nshort\n"}})
	r.wantRow(1, long[:39]+">")
	r.keys("\x05")
	r.wantRow(1, "<"+long[39:])
	r.wantCursor(1, 22)
	r.wantRow(2, "short")
}

// TestStop checks that Ctrl-Z leaves the screen and gives the terminal
// back its mode, and that the editor takes them again when it goes on.
func TestStop(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.tty.Type("\x1a")
	if err := r.tty.WaitStopped(wait); err != nil {
		t.Fatal(err)
	}
	r.vt.feed(r.tty.Output())
	if r.vt.alt {
		t.Error("the editor did not leave the alternate screen before the stop")
	}
	if _, raw := r.tty.Mode(); raw {
		t.Error("the terminal kept the raw mode while the editor is stopped")
	}
	r.tty.Continue()
	r.idle()
	if !r.vt.alt {
		t.Error("the editor did not take the screen again")
	}
	r.wantRow(1, "a")
	if _, raw := r.tty.Mode(); !raw {
		t.Error("the editor did not set its mode again")
	}
}

// TestRestricted checks -R: ^R is off, ^O saves under the name of the
// command line only, and Ctrl-Z is a key that does not stop the editor.
func TestRestricted(t *testing.T) {
	r := startWith(t, []string{"-R", "f"}, []applettest.File{{Path: "f", Data: "a\n"}, {Path: "g", Data: "g\n"}}, config{rows: 10, cols: 60})
	r.keys("\x12")
	r.wantScreen("[ This function is disabled in restricted mode ]")
	r.keys("\x1a")
	r.wantScreen("[ Suspension is not allowed ]")
	r.keys("b", "\x0f")
	r.wantScreen("[ Wrote 1 line ]")
	r.wantFile("f", "ba\n")
}

// TestView checks -v: the text does not change, and ^O does nothing.
func TestView(t *testing.T) {
	r := start(t, []string{"-v", "f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.wantRow(0, "  hail nano        f              View")
	r.keys("b")
	r.wantScreen("[ Key is invalid in view mode ]")
	r.wantRow(1, "a")
	r.keys("\x0f")
	r.wantScreen("[ Key is invalid in view mode ]")
	r.tty.Type("\x18")
	r.result()
	r.wantFile("f", "a\n")
}

// TestInsertFile checks ^R.
func TestInsertFile(t *testing.T) {
	r := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}, {Path: "g", Data: "g1\ng2\n"}}, config{rows: 10, cols: 60})
	r.keys("\x12", "g\r")
	r.wantScreen("[ Read 2 lines ]")
	r.wantRow(1, "g1")
	r.wantRow(2, "g2")
	r.wantRow(3, "a")
	r.keys("\x12", "nothing\r")
	r.wantScreen("[ Error reading nothing: No such file or directory ]")
}

// TestHelp checks ^G.
func TestHelp(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.keys("\x07")
	r.wantRow(0, "             hail nano help")
	r.wantScreen("hail nano is a small editor")
	r.keys("\x16", "\x16")
	r.keys("\x18")
	r.wantRow(1, "a")
}

// TestHangupSave checks that a hang up with changes that are not saved
// writes NAME.save, never over a file that exists, and that a hang up
// with no change writes nothing.
func TestHangupSave(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}, {Path: "f.save", Data: "old\n"}})
	r.keys("b")
	r.tty.Hangup()
	if res := r.result(); res.Status != 1 {
		t.Errorf("status = %d, want 1", res.Status)
	}
	r.wantFile("f", "a\n")
	r.wantFile("f.save", "old\n")
	r.wantFile("f.save.1", "ba\n")
	if _, raw := r.tty.Mode(); raw {
		t.Error("the terminal kept the raw mode")
	}

	r = start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.tty.Hangup()
	r.result()
	if _, ok := r.file("f.save"); ok {
		t.Error("a hang up with no change wrote f.save")
	}

	r = start(t, nil, nil)
	r.keys("x")
	r.tty.Hangup()
	r.result()
	r.wantFile("nano.save", "x")
}

// TestSignalSave checks that the end of the context by a signal writes
// NAME.save and ends by that signal.
func TestSignalSave(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}})
	r.keys("b")
	r.cancel(&applet.SignalCause{Signal: 15})
	if res := r.result(); res.Signal != 15 {
		t.Errorf("result = %+v, want the signal 15", res)
	}
	r.wantFile("f.save", "ba\n")
}

// TestLimit checks that the editor in the process of the shell refuses a
// file over its limit, and an insert that passes it.
func TestLimit(t *testing.T) {
	small := func(o *options) { o.limit = 16 }
	r := startOpen(t, []string{"f"}, []applettest.File{{Path: "f", Data: strings.Repeat("x", 17)}}, small)
	if res := r.result(); res.Status != 1 {
		t.Errorf("status = %d, want 1", res.Status)
	}
	if out := r.tty.Output(); !strings.Contains(out, "larger than the limit") {
		t.Errorf("the editor said %q", out)
	}

	r = startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "0123456789"}, {Path: "g", Data: "0123456789"}}, config{opts: small})
	r.keys("\x12", "g\r")
	r.wantScreen("larger than the limit")
	r.keys("\x1b[200~0123456789\x1b[201~")
	r.wantScreen("would pass the limit")
}

// startOpen runs the editor with options that opts changes, for a run that
// can end before it opens its terminal.
func startOpen(t *testing.T, args []string, files []applettest.File, opts func(o *options)) *session {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	tty := applettest.NewConsole(applet.WinSize{Rows: 10, Cols: 40})
	inv := &applet.Invocation{
		Args: append([]string{"nano"}, args...), Stdin: tty, Stdout: tty, Stderr: tty,
		FS: applettest.System(mem), Dir: applettest.Dir, Env: applet.Environ([]string{"TERM=xterm"}),
		Host: applet.SystemHost(), Applet: "nano",
	}
	inv.Host.Terms = tty.Terms
	r := &session{t: t, tty: tty, mem: mem, vt: newVT(10, 40), done: make(chan applet.Result, 1)}
	go func() {
		o, res, ok := parseAll(inv)
		if !ok {
			r.done <- res
			return
		}
		opts(o)
		r.done <- edit(context.Background(), inv, o)
	}()
	return r
}

// TestReadOnly checks a file that the user cannot write: the editor warns
// when it reads it, and a save fails with the error of the system.
func TestReadOnly(t *testing.T) {
	r := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n", Mode: "444"}}, config{rows: 10, cols: 60, uid: 1000})
	r.wantScreen("(Warning: No write permission)")
	r.keys("b", "\x0f", "\r")
	r.wantScreen("[ Error writing f: Permission denied ]")
	r.wantFile("f", "a\n")
	r.wantRow(0, "  hail nano                  f                    Modified")
}

// TestChangedOnDisk checks that a save asks when another program changed
// the file after the editor read it.
func TestChangedOnDisk(t *testing.T) {
	r := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}}, config{rows: 10, cols: 60})
	if err := writeMem(r.mem, "w/f", "other\n"); err != nil {
		t.Fatal(err)
	}
	r.keys("b", "\x0f", "\r")
	r.wantScreen("File on disk has changed. Save anyway?")
	r.keys("n")
	r.wantScreen("[ Cancelled ]")
	r.wantFile("f", "other\n")
	r.keys("\x0f", "\r", "y")
	r.wantFile("f", "ba\n")
}

// TestOverwrite checks that ^O under the name of a file that exists asks
// first, and that the text then takes the new name.
func TestOverwrite(t *testing.T) {
	r := startWith(t, []string{"f"}, []applettest.File{{Path: "f", Data: "a\n"}, {Path: "g", Data: "g\n"}}, config{rows: 10, cols: 60})
	r.keys("\x0f", "\x15g\r")
	r.wantScreen(`File "g" exists; OVERWRITE?`)
	r.keys("y")
	r.wantFile("g", "a\n")
	// A build with a version shows it in a bar this wide.
	if row := r.row(0); !strings.HasPrefix(row, "  hail nano") || !strings.HasSuffix(row, " g") {
		t.Errorf("the title bar is %q, want the name g", row)
	}
}

// TestSaveInPlace checks that a save keeps the hard links and the mode of
// the file, and follows a symbolic link.
func TestSaveInPlace(t *testing.T) {
	files := []applettest.File{{Path: "f", Data: "a\n", Mode: "600"}, {Path: "l", Link: "f"}}
	r := start(t, []string{"l"}, files)
	if err := vfs.Link(r.mem, "w/f", "w/h"); err != nil {
		t.Fatal(err)
	}
	r.keys("b", "\x0f", "\r")
	r.wantFile("f", "ba\n")
	r.wantFile("h", "ba\n")
	fi, err := fs.Lstat(r.mem, "w/l")
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("l is no longer a symbolic link: %v", err)
	}
	if fi, err := fs.Stat(r.mem, "w/f"); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the mode of f changed: %v", fi.Mode())
	}
}

// TestShrink checks that a save of a shorter text truncates the file.
func TestShrink(t *testing.T) {
	r := start(t, []string{"f"}, []applettest.File{{Path: "f", Data: "long line\nmore\n"}})
	r.keys("\x0b", "\x0f", "\r")
	r.wantFile("f", "more\n")
}

// TestUsage checks the errors of the command line, --version and --help.
func TestUsage(t *testing.T) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"a", "b"}, "one file at a time"},
		{[]string{"-T", "0"}, `requested tab size "0" is invalid`},
		{[]string{"+x", "f"}, "invalid line or column number"},
		{[]string{"-"}, "does not read the standard input"},
		{[]string{"--version"}, "hail nano"},
		{[]string{"--help"}, "--tabsize"},
		{[]string{"--bogus"}, "unrecognized option"},
	} {
		var out strings.Builder
		inv := &applet.Invocation{
			Args: append([]string{"nano"}, test.args...), Stdout: &out, Stderr: &out,
			FS: applettest.System(vfs.NewMem()), Dir: "/", Host: applet.SystemHost(),
			Applet: "nano", Direct: true,
		}
		Nano.Run(context.Background(), inv)
		if !strings.Contains(out.String(), test.want) {
			t.Errorf("nano %q said %q, want %q", test.args, out.String(), test.want)
		}
	}
}

// TestNoTerminal checks that the editor needs a terminal.
func TestNoTerminal(t *testing.T) {
	var out strings.Builder
	inv := &applet.Invocation{
		Args: []string{"nano"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		FS: applettest.System(vfs.NewMem()), Dir: "/", Host: applet.SystemHost(), Applet: "nano",
	}
	res := Nano.Run(context.Background(), inv)
	if res.Status != 1 || !strings.Contains(out.String(), "not a terminal") {
		t.Errorf("status %d, output %q", res.Status, out.String())
	}
}

// writeMem writes data to the file name of mem, as another program writes
// it.
func writeMem(mem *vfs.Mem, name, data string) error {
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_TRUNC, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write([]byte(data)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
