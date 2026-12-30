package ttyset

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/internal/terminals"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// start returns the strings that start or reset the terminal ti, on a
// terminal of 20 columns.
func start(t *testing.T, ti *terminfo.Terminfo, reset bool, mem *vfs.Mem) (string, error) {
	t.Helper()
	var out strings.Builder
	inv := &applet.Invocation{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, FS: mem, Dir: "/"}
	inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 5, Cols: 20}, &out)
	term, closer, err := Open(inv, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closer()
	term.SetSize(ti)
	_, _, err = term.Start(context.Background(), &Starter{Info: ti, Out: bufio.NewWriter(&out), Reset: reset}, term.Mode)
	return out.String(), err
}

// TestStart writes the strings of entries that ask for more than the usual
// strings: margins, tab stops and a file.
func TestStart(t *testing.T) {
	mem := vfs.NewMem()
	f, err := vfs.OpenFile(mem, "init", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("FILE")); err != nil {
		t.Fatal(err)
	}
	f.Close()
	tests := []struct {
		name  string
		strs  map[int]string
		nums  map[int]int
		reset bool
		want  string
	}{
		{"the first strings", map[int]string{terminfo.Init1string: "1", terminfo.Init2string: "2", terminfo.Init3string: "3"}, nil, false, "123"},
		{"a reset without its own strings", map[int]string{terminfo.Init1string: "1", terminfo.Reset2string: "r"}, nil, true, "1r"},
		{"margins", map[int]string{terminfo.SetLrMargin: "<%p1%d-%p2%d>"}, nil, false, "<0-19>"},
		{"two margins", map[int]string{terminfo.SetLeftMargin: "L", terminfo.SetRightMargin: "R", terminfo.ParmRightCursor: "+%p1%d"}, nil, false, "\rL+19R\r"},
		{"tab stops", map[int]string{terminfo.SetTab: "T", terminfo.ClearAllTabs: "C"}, map[int]int{terminfo.InitTabs: 7}, false, "\rC       T       T\r"},
		{"tab stops at each eighth column", map[int]string{terminfo.SetTab: "T", terminfo.ClearAllTabs: "C"}, map[int]int{terminfo.InitTabs: 8}, false, ""},
		{"a file", map[int]string{terminfo.InitFile: "init"}, nil, false, "FILE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ti := terminals.Load("dumb")
			ti.Nums = map[int]int{terminfo.Lines: 24, terminfo.Columns: 80}
			ti.Strings = map[int][]byte{}
			for i, s := range test.strs {
				ti.Strings[i] = []byte(s)
			}
			for i, n := range test.nums {
				ti.Nums[i] = n
			}
			if got, err := start(t, ti, test.reset, mem); err != nil || got != test.want {
				t.Errorf("got %q, %v; want %q", got, err, test.want)
			}
		})
	}
	ti := terminals.Load("dumb")
	ti.Strings[terminfo.ResetFile] = []byte("nosuch")
	var file *FileError
	if _, err := start(t, ti, true, mem); !errors.As(err, &file) || Status(file.Err) != 6 {
		t.Errorf("a file that is not there: got %v", err)
	}
}

// TestStatus gives the status of an error.
func TestStatus(t *testing.T) {
	for _, test := range []struct {
		err  error
		want int
	}{{fs.ErrNotExist, 6}, {errors.ErrUnsupported, 29}, {errors.New("x"), 29}, {syscall.Errno(5), 9}} {
		if got := Status(test.err); got != test.want {
			t.Errorf("%v: got %d, want %d", test.err, got, test.want)
		}
	}
}

// console is a terminal without modes, as the console of Windows.
type console struct{ *applettest.Terms }

func (console) Attr(any) (applet.Termios, error) { return applet.Termios{}, errors.ErrUnsupported }

func (console) SetAttr(any, int, applet.Termios) error { return errors.New("the modes must stay") }

// TestConsole opens a console that has no modes. The strings still reach it.
func TestConsole(t *testing.T) {
	var out strings.Builder
	inv := &applet.Invocation{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, FS: vfs.NewMem(), Dir: "/"}
	inv.Host.Terms = console{applettest.NewTerms(applet.WinSize{Rows: 30, Cols: 90}, &out)}
	term, closer, err := Open(inv, true)
	if err != nil {
		t.Fatal(err)
	}
	defer closer()
	if term.HasMode || !term.Found() || term.Size().Window.Cols != 90 {
		t.Errorf("got %+v", term)
	}
	if err := term.Set(term.Sane(term.Mode)); err != nil {
		t.Error(err)
	}
}
