package mesg

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of mesg and compares the answers with mesg of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Mesg)
}

// terms is a part Terms in which only the file tty is a terminal, named
// /dev/pts/1.
type terms struct {
	applet.Terminals
	tty any
}

func (tm terms) Name(f any) (string, error) {
	if f == tm.tty {
		return "/dev/pts/1", nil
	}
	return "", syscall.ENOTTY
}

// TestTerminal holds what mesg of util-linux 2.42.4 did on a terminal.
func TestTerminal(t *testing.T) {
	tests := []struct {
		args       []string
		mode, want fs.FileMode
		out        string
		status     int
	}{
		{nil, 0o620, 0o620, "is y\n", 0},
		{nil, 0o600, 0o600, "is n\n", 1},
		{[]string{"n"}, 0o622, 0o600, "", 1},
		{[]string{"-v", "n"}, 0o620, 0o600, "write access to your terminal is denied\n", 1},
		{[]string{"Y"}, 0o600, 0o620, "", 0},
		{[]string{"-v", "yes"}, 0o600, 0o620, "write access to your terminal is allowed\n", 0},
		{[]string{"nO"}, 0o620, 0o600, "", 1},
		{[]string{"1"}, 0o620, 0o620, "mesg: invalid argument: 1\nTry 'mesg --help' for more information.\n", 1},
		{[]string{"a", "b"}, 0o620, 0o620, "mesg: invalid argument: a\nTry 'mesg --help' for more information.\n", 1},
		{[]string{""}, 0o620, 0o620, "mesg: invalid argument: \nTry 'mesg --help' for more information.\n", 1},
	}
	for _, test := range tests {
		for _, fd := range []int{0, 2} {
			mem := vfs.NewMem()
			for _, d := range []string{"dev", "dev/pts"} {
				if err := mem.Mkdir(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			f, err := vfs.OpenFile(mem, "dev/pts/1", vfs.O_WRONLY|vfs.O_CREATE, test.mode)
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
			if err := vfs.Chmod(mem, "dev/pts/1", test.mode); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			stdin := strings.NewReader("")
			inv := &applet.Invocation{
				Args: append([]string{"mesg"}, test.args...), Stdin: stdin, Stdout: &out, Stderr: &out,
				FS: mem, Dir: "/",
			}
			if fd == 0 {
				inv.Host.Terms = terms{tty: stdin}
			} else {
				inv.Host.Terms = terms{tty: inv.Stderr}
			}
			st := Mesg.Run(context.Background(), inv).Status
			fi, err := fs.Stat(mem, "dev/pts/1")
			if err != nil {
				t.Fatal(err)
			}
			if out.String() != test.out || st != test.status || fi.Mode().Perm() != test.want {
				t.Errorf("%v on %d: got %q, %d, %v; want %q, %d, %v", test.args, fd, out.String(), st, fi.Mode().Perm(), test.out, test.status, test.want)
			}
		}
	}
}
