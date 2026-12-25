package ln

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

// TestGolden runs the cases of ln and compares the answers with GNU ln.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ln)
}

// TestBackupLink checks a backup whose old file is a hard link of the target,
// against what GNU ln 9.13 gave on 2026-12-25.
func TestBackupLink(t *testing.T) {
	for _, flag := range []string{"-b", "-bf", "-bs"} {
		mem := vfs.NewMem()
		if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "a", Data: "a"}, {Path: "b", Data: "b"}}, 0o022); err != nil {
			t.Fatal(err)
		}
		if err := mem.Link("b", "b~"); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		res := Ln.Run(context.Background(), &applet.Invocation{
			Args:   []string{"ln", flag, "a", "b"},
			Stdin:  strings.NewReader(""),
			Stdout: &bytes.Buffer{},
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/",
			Host:   applet.SystemHost(),
			Applet: "ln",
		})
		if stderr.Len() > 0 || res.Status != 0 {
			t.Errorf("ln %s = %q, %d", flag, stderr.String(), res.Status)
		}
		for name, want := range map[string]string{"b": "a", "b~": "b"} {
			if got, err := fs.ReadFile(mem, name); err != nil || string(got) != want {
				t.Errorf("ln %s: %s = %q, %v, want %q", flag, name, got, err, want)
			}
		}
	}
}
