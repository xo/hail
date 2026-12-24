package fuser

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// noFiles is a part Procs that cannot list the open files of a process, as
// on NetBSD.
type noFiles struct{ applet.Procs }

func (noFiles) ReadDir(int, string) ([]string, error) { return nil, errors.ErrUnsupported }

// usersOf is a part Procs that finds the users of a file, as on Windows.
type usersOf struct{ noFiles }

func (usersOf) FileUsers(name string) ([]int, error) {
	if name != "/w/f" {
		return nil, errors.ErrUnsupported
	}
	return []int{3100}, nil
}

// TestOtherSystems checks fuser over the parts Procs of the systems that do
// not list the open files of a process.
func TestOtherSystems(t *testing.T) {
	const partial = "Cannot read the open files of the processes on this system.\n"
	for _, test := range []struct {
		name        string
		procs       applet.Procs
		args        string
		out, errOut string
		status      int
	}{
		{"no files", noFiles{fakeProcs(t)}, "fuser f", "", partial, 1},
		{"a folder without files", noFiles{fakeProcs(t)}, "fuser .", "  2400", partial + "/w:                 c\n", 0},
		{"silent", noFiles{fakeProcs(t)}, "fuser -s f", "", "", 1},
		{"users of a file", usersOf{noFiles{fakeProcs(t)}}, "fuser f", "  3100", "/w/f:               \n", 0},
		{"users that fail", usersOf{noFiles{fakeProcs(t)}}, "fuser .", "  2400",
			"Cannot read the users of /w: Unsupported operation\n/w:                 c\n", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMem()
			if err := mem.Mkdir("w", 0o755); err != nil {
				t.Fatal(err)
			}
			f, err := vfs.OpenFile(mem, "w/f", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			f.Close()
			var out, errOut bytes.Buffer
			inv := &applet.Invocation{
				Args: strings.Fields(test.args), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
				FS: mem, Dir: "/w", Host: applet.Host{Procs: test.procs, Users: users{}, Signals: &signals{}},
			}
			if st := Fuser.Run(context.Background(), inv).Status; st != test.status || out.String() != test.out || errOut.String() != test.errOut {
				t.Errorf("got %q, %q, %d; want %q, %q, %d", out.String(), errOut.String(), st, test.out, test.errOut, test.status)
			}
		})
	}
}
