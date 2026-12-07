package cp

import (
	"bytes"
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of cp and compares the answers with GNU cp.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Cp)
}

// TestArchive checks that -a keeps the times and the hard links of a tree,
// and that -u leaves a newer target. The YAML cases cannot hold times or
// hard links.
func TestArchive(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	files := []applettest.File{{Path: "d", Dir: true}, {Path: "d/a", Data: "a"}, {Path: "n", Data: "n"}}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	if err := mem.Link("w/d/a", "w/d/h"); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2000, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, p := range []string{"w/d/a", "w/d"} {
		if err := mem.Chtimes(p, old, old, true); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (string, int) {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   append([]string{"cp"}, args...),
			Stdin:  strings.NewReader(""),
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/w",
			Env:    applet.Environ(nil),
			Umask:  0o022,
			Host:   applet.SystemHost(),
			Applet: "cp",
		}
		res := Cp.Run(context.Background(), inv)
		return stdout.String() + stderr.String(), res.Status
	}
	if out, status := run("-a", "d", "x"); out != "" || status != 0 {
		t.Fatalf("-a: %q, %d", out, status)
	}
	a, _ := fs.Stat(mem, "w/x/a")
	h, _ := fs.Stat(mem, "w/x/h")
	d, _ := fs.Stat(mem, "w/x")
	if !sameFile(a, h) {
		t.Error("x/a and x/h are not one file")
	}
	if !a.ModTime().Equal(old) || !d.ModTime().Equal(old) {
		t.Errorf("times: x/a %v, x %v", a.ModTime(), d.ModTime())
	}
	if out, status := run("-uv", "d/a", "n"); out != "" || status != 0 {
		t.Errorf("-u over a newer file: %q, %d", out, status)
	}
	if out, status := run("-uv", "n", "d/a"); out != "'n' -> 'd/a'\n" || status != 0 {
		t.Errorf("-u over an older file: %q, %d", out, status)
	}
}
