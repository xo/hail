package runparts

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of run-parts and compares the answers with
// run-parts of debianutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, RunParts)
}

// fakeRunner runs the programs of the test in memory. Each program writes
// its name and arguments, and ends with the status in its table.
type fakeRunner struct {
	status map[string]applet.Result
	umask  []fs.FileMode
	input  []string
}

func (r *fakeRunner) Run(_ context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	r.umask = append(r.umask, inv.Umask)
	in, _ := io.ReadAll(inv.Stdin)
	r.input = append(r.input, string(in))
	res := r.status[argv[0]]
	if res.Signal == 0 && res.Status != 3 {
		fmt.Fprintf(inv.Stdout, "run %s\n", strings.Join(argv, " "))
	}
	if res.Status != 0 && res.Signal == 0 {
		fmt.Fprintf(inv.Stderr, "err %s\n", argv[0])
	}
	return res, nil
}

// TestRun holds what run-parts 5.24 printed for programs that act the
// same, with the standard output and the standard error together.
func TestRun(t *testing.T) {
	mem := vfs.NewMem()
	for _, d := range []string{"e", "f"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"e/a", "e/b", "e/c", "f/0", "f/b", "f/z", "f/k"} {
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o755)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		_ = mem.Chmod(name, fs.FileMode(0o755))
	}
	status := map[string]applet.Result{
		"e/b": {Status: 3}, "f/b": {Status: 5}, "f/z": {Status: 4},
		"f/k": applet.Killed(syscall.SIGKILL),
	}
	tests := []struct {
		args   []string
		want   string
		status int
	}{
		{[]string{"--regex=^[abc]$", "e"}, "run e/a\nerr e/b\nrun-parts: e/b exited with return code 3\nrun e/c\n", 3},
		{[]string{"-v", "--regex=^[ab]$", "e"}, "run-parts: executing e/a\nrun e/a\nrun-parts: executing e/b\nerr e/b\nrun-parts: e/b exited with return code 3\n", 3},
		{[]string{"--report", "--regex=^[abc]$", "e"}, "e/a:\nrun e/a\ne/b:\nerr e/b\nrun-parts: e/b exited with return code 3\ne/c:\nrun e/c\n", 3},
		{[]string{"--exit-on-error", "--regex=^[abc]$", "e"}, "run e/a\nerr e/b\nrun-parts: e/b exited with return code 3\n", 3},
		{[]string{"--regex=^[0bz]$", "f", "e"}, "run f/0\nrun f/b\nerr f/b\nrun-parts: f/b exited with return code 5\nrun f/z\nerr f/z\nrun-parts: f/z exited with return code 4\n", 4},
		{[]string{"--regex=^k$", "f"}, "run-parts: f/k exited because of uncaught signal 9\n", 1},
		{[]string{"-a", "x", "-a", "y", "--regex=^a$", "e"}, "run e/a x y\n", 0},
		{[]string{"-B", "e/c", "-A", "e/c", "--regex=^a$", "e"}, "run e/c e/a\nrun e/a\nrun e/c e/a\n", 0},
	}
	for _, test := range tests {
		var out bytes.Buffer
		r := &fakeRunner{status: status}
		inv := &applet.Invocation{
			Args: append([]string{"run-parts"}, test.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &out, FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C"},
			Runner: r, Umask: 0o002,
		}
		st := RunParts.Run(context.Background(), inv).Status
		if got := out.String(); got != test.want || st != test.status {
			t.Errorf("%v:\ngot  %q, %d\nwant %q, %d", test.args, got, st, test.want, test.status)
		}
	}
}

// TestUmaskAndStdin checks that each program gets the umask of -u, 022 by
// default, and with --stdin a whole copy of the standard input.
func TestUmaskAndStdin(t *testing.T) {
	mem := vfs.NewMem()
	_ = mem.Mkdir("e", 0o755)
	for _, name := range []string{"e/a", "e/c"} {
		f, _ := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o755)
		f.Close()
		_ = mem.Chmod(name, fs.FileMode(0o755))
	}
	for _, test := range []struct {
		args  []string
		umask fs.FileMode
		input string
	}{
		{[]string{"e"}, 0o022, "in"},
		{[]string{"-u", "077", "--stdin", "e"}, 0o077, "in"},
	} {
		r := &fakeRunner{}
		inv := &applet.Invocation{
			Args: append([]string{"run-parts"}, test.args...), Stdin: strings.NewReader("in"),
			Stdout: io.Discard, Stderr: io.Discard, FS: mem, Dir: "/", Runner: r,
		}
		RunParts.Run(context.Background(), inv)
		if len(r.umask) != 2 || r.umask[0] != test.umask || r.umask[1] != test.umask {
			t.Errorf("%v: umasks %o, want %o", test.args, r.umask, test.umask)
		}
		stdin := slicesContainsAll(r.input, test.input)
		if strings.Contains(strings.Join(test.args, " "), "--stdin") && !stdin {
			t.Errorf("%v: inputs %q, want %q in each", test.args, r.input, test.input)
		}
	}
}

// slicesContainsAll reports whether every element of list is s.
func slicesContainsAll(list []string, s string) bool {
	for _, v := range list {
		if v != s {
			return false
		}
	}
	return len(list) > 0
}

// TestWholeUmask runs a real program as a standalone binary of run-parts
// does: a whole process without a starter. The program gets the umask of
// -u, which proc sets on the process around the start (D57).
func TestWholeUmask(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the platform has no umask")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "show"), []byte("#!/bin/sh\numask\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-u", "077", dir}, "0077\n"},
		{[]string{"--umask=027", dir}, "0027\n"},
		{[]string{dir}, "0022\n"},
	} {
		var out, errs bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"run-parts"}, test.args...), Stdin: strings.NewReader(""),
			Stdout: &out, Stderr: &errs, FS: vfs.OS(), Dir: dir, Env: applet.Environ{"PATH=/usr/bin:/bin"},
			Umask: 0o002, Host: applet.SystemHost(), Whole: true,
			Runner: &applet.ProcessRunner{Umask: 0o002, Replace: true},
		}
		res := RunParts.Run(context.Background(), inv)
		if res.Status != 0 || out.String() != test.want || errs.String() != "" {
			t.Errorf("%q: got %d, %q, %q; want %q", test.args, res.Status, out.String(), errs.String(), test.want)
		}
	}
}
