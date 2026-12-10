package nano

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// errFault is the error of a step of a save that a test makes fail.
var errFault = errors.New("fault")

// faultNS is a namespace whose files fail at one step of a save.
type faultNS struct {
	fs   *faultFS
	root vfs.Namespace
}

// Resolve gives the file system that fails.
func (n *faultNS) Resolve(p string) (fs.FS, string, error) {
	_, name, err := n.root.Resolve(p)
	return n.fs, name, err
}

// faultFS is a file system in memory whose files fail at the step step:
// "open", "write", "truncate", "sync" or "close".
type faultFS struct {
	*vfs.Mem
	step string
}

// OpenFile opens a file that fails at the step of fs.
func (f *faultFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	if f.step == "open" && flag&(vfs.O_WRONLY|vfs.O_RDWR) != 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errFault}
	}
	file, err := f.Mem.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return &faultFile{File: file, step: f.step}, nil
}

// faultFile is a file that fails at the step step.
type faultFile struct {
	vfs.File
	step string
}

func (f *faultFile) Write(p []byte) (int, error) {
	if f.step == "write" {
		// A short write, as on a full disk.
		n, _ := f.File.Write(p[:len(p)/2])
		return n, errFault
	}
	return f.File.Write(p)
}

func (f *faultFile) Truncate(size int64) error {
	if f.step == "truncate" {
		return errFault
	}
	return f.File.(truncater).Truncate(size)
}

func (f *faultFile) Sync() error {
	if f.step == "sync" {
		return errFault
	}
	return nil
}

func (f *faultFile) Close() error {
	err := f.File.Close()
	if f.step == "close" {
		return errFault
	}
	return err
}

// TestSaveSteps makes each step of a save fail, and checks that the save
// reports the error and that the text stays changed.
func TestSaveSteps(t *testing.T) {
	for _, step := range []string{"", "open", "write", "truncate", "sync", "close"} {
		mem := vfs.NewMem()
		if err := mem.Mkdir("w", 0o777); err != nil {
			t.Fatal(err)
		}
		if err := writeMemNew(mem, "w/f", "old text\n"); err != nil {
			t.Fatal(err)
		}
		ns := &faultNS{fs: &faultFS{Mem: mem, step: step}, root: mem}
		inv := &applet.Invocation{Args: []string{"nano"}, FS: ns, Dir: "/w", Host: applet.SystemHost()}
		e := &editor{ctx: context.Background(), inv: inv, o: &options{tab: 8, file: "f"}, mark: -1}
		if err := e.load(); err != nil {
			t.Fatal(err)
		}
		e.t.Replace(0, 4, nil, false, 0, 0)
		ok := e.writeOut(false)
		if ok != (step == "") {
			t.Errorf("step %q: the save gave %v, %q", step, ok, e.msg)
		}
		if step != "" && (!strings.Contains(e.msg, "Error writing f") || !e.modified()) {
			t.Errorf("step %q: message %q, modified %v", step, e.msg, e.modified())
		}
		data, _ := fs.ReadFile(mem, "w/f")
		switch step {
		case "", "sync", "close":
			if string(data) != "text\n" {
				t.Errorf("step %q: the file holds %q", step, data)
			}
		case "open":
			if string(data) != "old text\n" {
				t.Errorf("step %q: the file holds %q", step, data)
			}
		}
	}
}

// writeMemNew makes the file name of mem with data.
func writeMemNew(mem *vfs.Mem, name, data string) error {
	f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write([]byte(data)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// TestLineEnd checks how the editor finds the line end of a file.
func TestLineEnd(t *testing.T) {
	for _, test := range []struct {
		in, eol, format string
	}{
		{"", "\n", ""}, {"a\nb\r\n", "\n", ""}, {"a\r\nb\n", "\r\n", "DOS"},
		{"a\rb", "\r", "Mac"}, {"abc", "\n", ""},
	} {
		_, eol, format := lineEnd([]byte(test.in))
		if string(eol) != test.eol || format != test.format {
			t.Errorf("lineEnd(%q) = %q %q, want %q %q", test.in, eol, format, test.eol, test.format)
		}
	}
}

// TestParsePlace checks +LINE,COLUMN and the prompt of ^_.
func TestParsePlace(t *testing.T) {
	for _, test := range []struct {
		in        string
		line, col int
		bad       bool
	}{
		{"3", 3, 0, false}, {"3,4", 3, 4, false}, {",4", 0, 4, false}, {"-1", -1, 0, false},
		{"x", 0, 0, true}, {"1,y", 0, 0, true}, {",", 0, 0, true}, {"99999999999", 0, 0, true},
	} {
		line, col, err := parsePlace(test.in)
		if (err != nil) != test.bad || !test.bad && (line != test.line || col != test.col) {
			t.Errorf("parsePlace(%q) = %d %d %v", test.in, line, col, err)
		}
	}
}
