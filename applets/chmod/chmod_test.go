package chmod

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of chmod and compares the answers with GNU
// chmod.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Chmod)
}

// TestRootLink runs chmod -R --preserve-root on symbolic links that lead to
// the root directory. GNU chmod refuses to go into the root through a link
// that -H or -L follows, and hail does the same.
func TestRootLink(t *testing.T) {
	const refused = "chmod: it is dangerous to operate recursively on '%s' (same as '/')\n" +
		"chmod: use --no-preserve-root to override this failsafe\n"
	for _, test := range []struct {
		name, want string
		args       []string
	}{
		{"the operand with -H", fmt.Sprintf(refused, "l"), []string{"-R", "-H", "--preserve-root", "@", "l"}},
		{"the operand with -L", fmt.Sprintf(refused, "l"), []string{"-R", "-L", "--preserve-root", "@", "l"}},
		{"a link in a folder with -L", fmt.Sprintf(refused, "d/r"), []string{"-R", "-L", "--preserve-root", "@", "d"}},
		{"a link in a folder with -H", "", []string{"-R", "-H", "--preserve-root", "@", "d"}},
		{"a loop with -L", "", []string{"-R", "-L", "--preserve-root", "@", "loop"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMem()
			tree := []applettest.File{
				{Path: "keep", Data: "k\n", Mode: "640"},
				{Path: "w", Dir: true},
				{Path: "w/l", Link: "/"},
				{Path: "w/d", Dir: true},
				{Path: "w/d/r", Link: "/"},
				{Path: "w/loop", Dir: true},
				{Path: "w/loop/up", Link: "."},
			}
			if err := applettest.MakeTree(mem, ".", tree, 0o022); err != nil {
				t.Fatal(err)
			}
			args := []string{"chmod"}
			for _, a := range test.args {
				if a == "@" {
					a = "700"
				}
				args = append(args, a)
			}
			var out bytes.Buffer
			inv := &applet.Invocation{
				Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
				FS: mem, Dir: "/w", Env: applet.Environ(nil), Umask: 0o022, Applet: "chmod",
			}
			res := Chmod.Run(context.Background(), inv)
			if want := min(len(test.want), 1); res.Status != want || out.String() != test.want {
				t.Errorf("status %d, output %q, want %d and %q", res.Status, out.String(), want, test.want)
			}
			info, err := fs.Stat(mem, "keep")
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o640 {
				t.Errorf("chmod changed a file under the root directory")
			}
		})
	}
}
