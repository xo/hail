package clear

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of clear and compares the answers with clear of
// ncurses.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Clear)
}

// hostFS returns a file system in memory with the terminfo entries names
// of the host, or skips the test.
func hostFS(t *testing.T, names ...string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for _, d := range []string{"usr", "usr/share", "usr/share/terminfo"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range names {
		var buf []byte
		for _, dir := range []string{"/usr/share/terminfo/", "/lib/terminfo/", "/etc/terminfo/"} {
			fsys, rel, err := vfs.OS().Resolve(dir + name[:1] + "/" + name)
			if err != nil {
				continue
			}
			f, err := fsys.Open(rel)
			if err != nil {
				continue
			}
			buf, err = io.ReadAll(f)
			f.Close()
			if err == nil {
				break
			}
		}
		if buf == nil {
			t.Skipf("the host has no terminfo entry %s", name)
		}
		sub := "usr/share/terminfo/" + name[:1]
		_ = mem.Mkdir(sub, 0o755)
		f, err := vfs.OpenFile(mem, sub+"/"+name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(buf)
		f.Close()
	}
	return mem
}

// TestTerminals clears terminals of the terminfo database of the host.
func TestTerminals(t *testing.T) {
	mem := hostFS(t, "vt100", "dumb")
	tests := []struct {
		env    string
		args   []string
		want   string
		status int
	}{
		{"TERM=vt100", nil, "\x1b[H\x1b[J", 0},
		{"TERM=vt100", []string{"-x"}, "\x1b[H\x1b[J", 0},
		{"TERM=bogus", []string{"-T", "vt100"}, "\x1b[H\x1b[J", 0},
		{"TERM=dumb", nil, "", 1},
		{"TERM=bogus", nil, "'bogus': unknown terminal type.\n", 1},
	}
	for _, test := range tests {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"clear"}, test.args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/", Env: applet.Environ{test.env},
		}
		st := Clear.Run(context.Background(), inv).Status
		if out.String() != test.want || st != test.status {
			t.Errorf("%s %v: got %q, %d; want %q, %d", test.env, test.args, out.String(), st, test.want, test.status)
		}
	}
}
