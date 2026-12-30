// Package sysdevtest runs the applets lspci, lsusb and lsscsi on trees of
// files that stand for a system. The script record.sh beside it writes the
// answers of the references to the same trees, and tells the form of a tree.
package sysdevtest

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Read returns a file system with the files of the tree in the file name.
func Read(t testing.TB, name string) *vfs.Mem {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return Parse(t, string(b))
}

// Parse returns a file system with the files of the tree text.
func Parse(t testing.TB, text string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	made := make(map[string]bool)
	folder := func(name string) {
		t.Helper()
		for i, c := range name + "/" {
			if c != '/' || made[name[:i]] {
				continue
			}
			made[name[:i]] = true
			if err := mem.Mkdir(name[:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				t.Fatal(err)
			}
		}
	}
	above := func(name string) string {
		t.Helper()
		i := strings.LastIndexByte(name, '/')
		if i < 0 {
			t.Fatalf("the file %q is in no folder", name)
		}
		folder(name[:i])
		return name
	}
	write := func(name string, data []byte) {
		t.Helper()
		f, err := vfs.OpenFile(mem, above(name), vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
		check(err)
		_, err = f.Write(data)
		check(err)
		check(f.Close())
	}
	block, data := "", ""
	for line := range strings.Lines(strings.ReplaceAll(text, "\r\n", "\n")) {
		line = strings.TrimSuffix(line, "\n")
		switch f := strings.Fields(line); {
		case line == "-- end --":
			write(block, []byte(data))
			block, data = "", ""
		case block != "":
			data += line + "\n"
		case line == "" || line[0] == '#':
		case len(f) == 3 && f[0] == "--" && f[2] == "--":
			block = f[1]
		case len(f) > 2 && f[1] == "->":
			_, target, _ := strings.Cut(line, " -> ")
			check(mem.Symlink(target, above(f[0])))
		case len(f) > 1 && f[1] == "=":
			b, err := hex.DecodeString(strings.Join(f[2:], ""))
			check(err)
			write(f[0], b)
		case strings.HasSuffix(line, "/"):
			folder(strings.TrimSuffix(line, "/"))
		default:
			name, text, ok := strings.Cut(line, ": ")
			if !ok {
				t.Fatalf("the line %q is not of a tree", line)
			}
			write(name, []byte(text+"\n"))
		}
	}
	if block != "" {
		t.Fatalf("the file %q has no end", block)
	}
	return mem
}

// Run runs cmd on the file system fsys, and returns what it writes and its
// status.
func Run(cmd *applet.Command, fsys vfs.Namespace, host applet.Host, args ...string) (stdout, stderr string, status int) {
	var out, errs bytes.Buffer
	st := cmd.Run(context.Background(), &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs,
		FS: fsys, Dir: "/", Env: applet.Environ{"LC_ALL=C.UTF-8"}, Host: host,
	}).Status
	return out.String(), errs.String(), st
}

// Golden compares the answers of cmd for each testdata/NAME.tree with those
// that record.sh wrote to testdata/golden/NAME.txt. least is the number of
// answers that there are at the least.
func Golden(t *testing.T, cmd *applet.Command, least int) {
	trees, err := filepath.Glob(filepath.Join("testdata", "*.tree"))
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, tree := range trees {
		name := strings.TrimSuffix(filepath.Base(tree), ".tree")
		b, err := os.ReadFile(filepath.Join("testdata", "golden", name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		mem := Read(t, tree)
		cases := strings.Split("\n"+strings.ReplaceAll(string(b), "\r\n", "\n"), "\n$ "+cmd.Name+" ")[1:]
		total += len(cases)
		for i, c := range cases {
			flags, want, ok := strings.Cut(c, "\n")
			if ok && i < len(cases)-1 {
				want += "\n"
			}
			t.Run(name+" "+flags, func(t *testing.T) {
				stdout, stderr, st := Run(cmd, mem, applet.Host{}, strings.Fields(flags)...)
				if st != 0 {
					stdout += "status " + string(rune('0'+st)) + "\n"
				}
				if stdout != want {
					t.Errorf("got the error %q and\n%s", stderr, Diff(want, stdout))
				}
			})
		}
	}
	if total < least {
		t.Errorf("got %d answers, want %d or more", total, least)
	}
}

// Diff returns the first lines of got that differ from want.
func Diff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range w {
		if i >= len(g) || w[i] != g[i] {
			return "want " + strings.Join(w[i:min(i+4, len(w))], "\n     ") +
				"\ngot  " + strings.Join(g[min(i, len(g)):min(i+4, len(g))], "\n     ")
		}
	}
	return "got more: " + strings.Join(g[len(w):], "\n")
}
