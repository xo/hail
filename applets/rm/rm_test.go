package rm

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of rm and compares the answers with GNU rm.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Rm)
}

// TestProtected removes trees that hold a folder that the user cannot
// write or read. The tree of a golden case cannot hold them, since the
// recorder makes its files in order.
func TestProtected(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		chmod  map[string]fs.FileMode
		stderr string
		status int
		// left holds the files that stay, sorted.
		left []string
	}{
		{
			name:   "a folder without write permission",
			args:   []string{"rm", "-r", "t"},
			chmod:  map[string]fs.FileMode{"t/e": 0o555},
			stderr: "rm: cannot remove 't/e/x': Permission denied\n",
			status: 1,
			left:   []string{"t", "t/e", "t/e/x"},
		},
		{
			name:   "force does not hide it",
			args:   []string{"rm", "-rf", "t", "nowhere"},
			chmod:  map[string]fs.FileMode{"t/e": 0o555},
			stderr: "rm: cannot remove 't/e/x': Permission denied\n",
			status: 1,
			left:   []string{"t", "t/e", "t/e/x"},
		},
		{
			name:  "an empty folder without permissions",
			args:  []string{"rm", "-r", "t/g"},
			chmod: map[string]fs.FileMode{"t/g": 0},
			left:  []string{"t", "t/a", "t/e", "t/e/x"},
		},
		{
			name:   "a folder without read permission",
			args:   []string{"rm", "-r", "t"},
			chmod:  map[string]fs.FileMode{"t/e": 0o300},
			stderr: "rm: cannot remove 't/e': Permission denied\n",
			status: 1,
			left:   []string{"t", "t/e", "t/e/x"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMemAs(1000, 1000, nil)
			if err := mem.Mkdir("w", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := mem.Chown("w", 1000, 1000); err != nil {
				t.Fatal(err)
			}
			files := []applettest.File{
				{Path: "t", Dir: true},
				{Path: "t/e", Dir: true},
				{Path: "t/e/x", Data: "x"},
				{Path: "t/g", Dir: true},
				{Path: "t/a", Data: "y"},
			}
			if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
				t.Fatal(err)
			}
			for p, m := range test.chmod {
				if err := mem.Chmod("w/"+p, m); err != nil {
					t.Fatal(err)
				}
			}
			var stdout, stderr bytes.Buffer
			inv := &applet.Invocation{
				Args:   test.args,
				Stdin:  strings.NewReader(""),
				Stdout: &stdout,
				Stderr: &stderr,
				FS:     mem,
				Dir:    "/w",
				Env:    applet.Environ(nil),
				Umask:  0o022,
				Host:   applet.SystemHost(),
				Applet: "rm",
			}
			res := Rm.Run(context.Background(), inv)
			if stderr.String() != test.stderr || res.Status != test.status {
				t.Errorf("got %q, %d, want %q, %d", stderr.String(), res.Status, test.stderr, test.status)
			}
			for p := range test.chmod {
				_ = mem.Chmod("w/"+p, 0o755)
			}
			var left []string
			err := fs.WalkDir(mem, "w", func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if p != "w" {
					left = append(left, strings.TrimPrefix(p, "w/"))
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(left, " ") != strings.Join(test.left, " ") {
				t.Errorf("left %q, want %q", left, test.left)
			}
		})
	}
}
