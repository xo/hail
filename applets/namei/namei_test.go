package namei

import (
	"fmt"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of namei and compares the answers with namei of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Namei)
}

// call runs namei in the file system mem.
func call(t *testing.T, mem *vfs.Mem, terminal bool, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errs strings.Builder
	host := applet.Host{Users: applettest.Users()}
	if terminal {
		host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &out, &errs)
	}
	res := Namei.Run(t.Context(), &applet.Invocation{
		Args: append([]string{"namei"}, args...), Applet: "namei", FS: mem, Dir: "/", Env: applet.Environ{"LC_ALL=C.UTF-8"},
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Host: host,
	})
	return out.String(), errs.String(), res.Status
}

// must fails the test when err is not nil.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestOwners shows the names of owners, and the ID of an owner without a name.
func TestOwners(t *testing.T) {
	mem := vfs.NewMemAs(0, 0, nil)
	must(t, mem.Mkdir("d", 0o750))
	must(t, mem.Symlink("d", "l"))
	must(t, mem.Lchown("d", 0, 0))
	must(t, mem.Lchown("l", 1234567, 0))
	for _, tt := range []struct{ flag, want string }{
		{"-o", "f: l\n l 1234567 root l -> d\n   d root    root d\n"},
		{"-l", "f: l\nlrwxrwxrwx 1234567 root l -> d\ndrwxr-x--- root    root   d\n"},
	} {
		if stdout, stderr, status := call(t, mem, false, tt.flag, "l"); stdout != tt.want || stderr != "" || status != 0 {
			t.Errorf("namei %s = %d, %q, %q, want %q", tt.flag, status, stdout, stderr, tt.want)
		}
	}
}

// TestLoops ends for each loop of links, also for one that grows.
func TestLoops(t *testing.T) {
	mem := vfs.NewMem()
	must(t, mem.Symlink("loop", "loop"))
	must(t, mem.Symlink("b", "a"))
	must(t, mem.Symlink("a", "b"))
	must(t, mem.Mkdir("d", 0o755))
	must(t, mem.Symlink("../d/grow/x", "d/grow"))
	must(t, mem.Symlink("fan1/fan1", "fan0"))
	for i := range 30 {
		// Each of these links has the next one twice.
		must(t, mem.Symlink(fmt.Sprintf("fan%d/../fan%d", i+2, i+2), fmt.Sprintf("fan%d", i+1)))
	}
	must(t, mem.Mkdir("fan31", 0o755))
	for _, name := range []string{"loop", "a", "d/grow", "fan0", "fan1", "loop/loop/loop"} {
		stdout, stderr, status := call(t, mem, false, name)
		if want := "namei: " + name + ": exceeded limit of symlinks\n"; stderr != want || status != 1 {
			t.Errorf("namei %s = %d, %q, want %q", name, status, stderr, want)
		}
		if n := strings.Count(stdout, "\n"); n > 100 {
			t.Errorf("namei %s wrote %d lines", name, n)
		}
	}
}

// TestNoAccess shows what a folder without the permission to search hides.
func TestNoAccess(t *testing.T) {
	mem := vfs.NewMemAs(0, 0, nil)
	must(t, mem.Mkdir("d", 0o755))
	must(t, mem.Mkdir("d/e", 0o755))
	must(t, mem.Chmod("d", 0o600))
	must(t, mem.Lchown("d", 0, 0))
	for _, name := range []string{"d/e", "d/.", "d/../d"} {
		stdout, _, status := call(t, mem.As(1000, 1000, nil), false, name)
		if !strings.Contains(stdout, " - Permission denied\n") || status != 1 {
			t.Errorf("namei %s = %d, %q", name, status, stdout)
		}
	}
}

// TestTerminal shows no control character on a terminal, and every byte
// elsewhere.
func TestTerminal(t *testing.T) {
	const bad = "x\x1b[31m\ny"
	mem := vfs.NewMem()
	must(t, mem.Mkdir(bad, 0o755))
	must(t, mem.Symlink(bad, "l"))
	must(t, mem.Symlink("no"+bad, "gone"))
	for _, args := range [][]string{{bad}, {"l"}, {"gone"}, {"-l", "l"}, {bad + bad}, {"-n", "l"}} {
		stdout, stderr, _ := call(t, mem, true, args...)
		if text := stdout + stderr; strings.Contains(text, "\x1b") || strings.Contains(text, "m\ny") {
			t.Errorf("namei %q wrote a control character to a terminal: %q", args, text)
		}
		if stdout, _, _ = call(t, mem, false, args...); !strings.Contains(stdout, bad) {
			t.Errorf("namei %q changed the name: %q", args, stdout)
		}
	}
}

// TestLong walks a path of many parts, near the longest one of Linux.
func TestLong(t *testing.T) {
	mem := vfs.NewMem()
	must(t, mem.Mkdir("d", 0o755))
	stdout, stderr, status := call(t, mem, false, "/"+strings.Repeat("d/../", 600)+"d")
	if n := strings.Count(stdout, "\n"); n != 1203 || stderr != "" || status != 0 {
		t.Errorf("namei = %d, %q, and %d lines", status, stderr, n)
	}
}
