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

// TestHardLinks checks the copies of files with more than one name, which
// the YAML cases cannot hold. The answers are those of cp 9.13.
func TestHardLinks(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// links holds pairs of names of one file: the old and the new.
		links [][2]string
		out   string
		// data holds the data of files after the run, and same two names
		// that are one file.
		data map[string]string
		same [2]string
	}{
		{"the other name keeps its data", []string{"--preserve=links", "c", "a"}, [][2]string{{"a", "h"}}, "", map[string]string{"a": "c", "h": "a"}, [2]string{}},
		{"a backup of the other name", []string{"-b", "a", "h"}, [][2]string{{"a", "h"}}, "", map[string]string{"a": "a", "h": "a", "h~": "a"}, [2]string{"a", "h~"}},
		{"no backup", []string{"a", "h"}, [][2]string{{"a", "h"}}, "cp: 'a' and 'h' are the same file\n", map[string]string{"a": "a", "h": "a"}, [2]string{"a", "h"}},
		{"a hard link that is there", []string{"-bl", "a", "h"}, [][2]string{{"a", "h"}}, "", map[string]string{"a": "a", "h": "a"}, [2]string{"a", "h"}},
		{"two links to one file", []string{"-RH", "--preserve=links", "s", "t", "d"}, nil, "", map[string]string{"d/s": "a", "d/t": "a"}, [2]string{"d/s", "d/t"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mem := vfs.NewMem()
			if err := mem.Mkdir("w", 0o755); err != nil {
				t.Fatal(err)
			}
			files := []applettest.File{{Path: "a", Data: "a"}, {Path: "c", Data: "c"}, {Path: "s", Link: "a"}, {Path: "t", Link: "a"}, {Path: "d", Dir: true}}
			if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
				t.Fatal(err)
			}
			for _, l := range test.links {
				if err := mem.Link("w/"+l[0], "w/"+l[1]); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			Cp.Run(context.Background(), &applet.Invocation{
				Args:   append([]string{"cp"}, test.args...),
				Stdin:  strings.NewReader(""),
				Stdout: &out,
				Stderr: &out,
				FS:     mem,
				Dir:    "/w",
				Env:    applet.Environ(nil),
				Umask:  0o022,
				Host:   applet.SystemHost(),
				Applet: "cp",
			})
			if out.String() != test.out {
				t.Errorf("cp %q = %q, want %q", test.args, out.String(), test.out)
			}
			for name, want := range test.data {
				if b, err := fs.ReadFile(mem, "w/"+name); err != nil || string(b) != want {
					t.Errorf("%s = %q, %v, want %q", name, b, err, want)
				}
			}
			if test.same[0] == "" {
				return
			}
			a, aerr := mem.Lstat("w/" + test.same[0])
			b, berr := mem.Lstat("w/" + test.same[1])
			if aerr != nil || berr != nil || !vfs.SameFile(a, b) {
				t.Errorf("%s and %s are two files", test.same[0], test.same[1])
			}
		})
	}
}
