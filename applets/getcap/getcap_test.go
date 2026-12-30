package getcap

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/caps"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of getcap and compares the answers with those of
// the reference.
func TestGolden(t *testing.T) { applettest.Golden(t, Getcap) }

// TestGoldenSetcap runs the cases of setcap and compares the answers with those
// of the reference.
func TestGoldenSetcap(t *testing.T) { applettest.Golden(t, Setcap) }

// answer is what one run of an applet gave.
type answer struct {
	stdout, stderr string
	status         int
}

// String returns the answer for a message.
func (a answer) String() string {
	return fmt.Sprintf("stdout %.2000q, stderr %.2000q, status %d", a.stdout, a.stderr, a.status)
}

// terminals is a part Terms whose terminals are the writers in it.
type terminals struct {
	applet.Terminals
	tty []any
}

// IsTerminal reports whether f is in t.
func (t terminals) IsTerminal(f any) bool { return slices.Contains(t.tty, f) }

// runIn runs cmd with the input stdin and the arguments args in the folder dir
// of fsys.
func runIn(t *testing.T, cmd *applet.Command, fsys vfs.Namespace, dir, stdin string, args ...string) answer {
	t.Helper()
	return run(t, cmd, fsys, dir, stdin, false, args...)
}

// run is runIn, and with tty the output and the messages go to a terminal.
func run(t *testing.T, cmd *applet.Command, fsys vfs.Namespace, dir, stdin string, tty bool, args ...string) answer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: fsys, Dir: dir, Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Applet: cmd.Name,
	}
	if tty {
		inv.Host.Terms = terminals{tty: []any{&stdout, &stderr}}
	}
	res := cmd.Run(ctx, inv)
	if ctx.Err() != nil {
		t.Fatalf("%q did not end", args)
	}
	return answer{stdout.String(), stderr.String(), res.Status}
}

// memTree returns a file system in memory of root with the files files in /w.
func memTree(t *testing.T, files ...applettest.File) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return mem
}

// attr returns the attribute that holds c.
func attr(t *testing.T, c caps.Caps) []applettest.Xattr {
	t.Helper()
	b, ok := c.Marshal()
	if !ok {
		t.Fatalf("no attribute holds %+v", c)
	}
	return []applettest.Xattr{{Name: caps.Attr, Value: string(b)}}
}

// TestTerminal checks that no control character of a name or of a text
// reaches a terminal (D82), and that a pipe gets each byte.
func TestTerminal(t *testing.T) {
	const name, shown = "e\x1b[2J", `e\033[2J`
	mem := memTree(t, applettest.File{Path: name, Data: "x", Xattrs: attr(t, caps.Caps{Permitted: 1})})
	usage := setSynopsis + "\n" + setHint + "\n"
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		// want has the byte 1 for the name.
		want answer
	}{
		{Getcap, []string{name}, answer{stdout: "\x01 cap_chown=p\n"}},
		{Getcap, []string{"-rv", "."}, answer{stdout: ". (Not a regular file)\n./\x01 cap_chown=p\n"}},
		{Getcap, []string{"no" + name}, answer{stderr: "no\x01 (No such file or directory)\n"}},
		{Setcap, []string{"-v", "cap_chown=p", name}, answer{stdout: "\x01: OK\n"}},
		{Setcap, []string{"-v", "cap_kill=p", name}, answer{stdout: "\x01 differs in [p]\n", status: 1}},
		{Setcap, []string{"cap_kill=p", "no" + name}, answer{stderr: "Failed to set capabilities on file 'no\x01': No such file or directory\n", status: 1}},
		{Setcap, []string{"cap_" + name, name}, answer{stdout: "argument: cap_\x01\n", stderr: "fatal error: Invalid argument\n" + usage, status: 1}},
		{Setcap, []string{"-n", name, name}, answer{stderr: "bad ns rootid: want positive integer, got \"\x01\"\n", status: 1}},
		{Setcap, []string{"-v", "-r", "no" + name}, answer{stderr: "Failed to get capabilities of file 'no\x01' (No such file or directory)\n", status: 1}},
	} {
		for _, tty := range []bool{false, true} {
			to := name
			if tty {
				to = shown
			}
			want := test.want
			want.stdout, want.stderr = strings.ReplaceAll(want.stdout, "\x01", to), strings.ReplaceAll(want.stderr, "\x01", to)
			if got := run(t, test.cmd, mem, "/w", "", tty, test.args...); got != want {
				t.Errorf("%s %q, terminal %v = %v\nwant %v", test.cmd.Name, test.args, tty, got, want)
			}
		}
	}
}

// TestUsage checks the usage errors of setcap. The reference writes its help
// after them, and hail does not.
func TestUsage(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f"})
	usage := setSynopsis + "\n" + setHint + "\n"
	for _, test := range []struct {
		args []string
		want answer
	}{
		{nil, answer{stderr: usage, status: 1}},
		{[]string{"-q"}, answer{}},
		{[]string{"cap_chown=p"}, answer{stderr: usage, status: 1}},
		{[]string{"-q", "-", "f"}, answer{stderr: usage, status: 1}},
		{[]string{"-qv", "f"}, answer{stdout: "argument: -qv\n", stderr: "fatal error: Invalid argument\n" + usage, status: 1}},
	} {
		if got := runIn(t, Setcap, mem, "/w", "", test.args...); got != test.want {
			t.Errorf("%q = %v, want %v", test.args, got, test.want)
		}
	}
	for _, args := range [][]string{{"-h"}, {"--help"}, {"--license"}} {
		if got := runIn(t, Setcap, mem, "/w", "", args...); got.status != 0 || got.stdout == "" || got.stderr != "" {
			t.Errorf("%q = %v", args, got)
		}
	}
}

// TestRoot checks the capabilities for the root of a user namespace.
func TestRoot(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f"})
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		want answer
	}{
		{Setcap, []string{"-n", "1000", "cap_chown=ep", "f"}, answer{}},
		{Getcap, []string{"-n", "f"}, answer{stdout: "f cap_chown=ep [rootid=1000]\n"}},
		{Getcap, []string{"f"}, answer{stdout: "f cap_chown=ep\n"}},
		{Setcap, []string{"-n", "1000", "-v", "cap_chown=ep", "f"}, answer{stdout: "f: OK\n"}},
		{Setcap, []string{"-v", "cap_chown=ep", "f"}, answer{stdout: "nsowner[got=1000, want=0],f differs in []\n", status: 1}},
		{Setcap, []string{"-n", "4294967296", "cap_chown=ep", "f"}, answer{stderr: "bad ns rootid: want positive integer, got \"4294967296\"\n", status: 1}},
	} {
		if got := runIn(t, test.cmd, mem, "/w", "", test.args...); got != test.want {
			t.Errorf("%s %q = %v, want %v", test.cmd.Name, test.args, got, test.want)
		}
	}
}

// TestKernel checks that the kernel says which capabilities "all" names.
func TestKernel(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f"})
	for _, dir := range []string{"proc", "proc/sys", "proc/sys/kernel"} {
		if err := mem.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := applettest.MakeTree(mem, "proc/sys/kernel", []applettest.File{{Path: "cap_last_cap", Data: "2\n"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	if got := runIn(t, Setcap, mem, "/w", "", "all=p 5+p", "f"); got != (answer{}) {
		t.Fatal(got)
	}
	if got, want := runIn(t, Getcap, mem, "/w", "", "f"), (answer{stdout: "f =p cap_kill+p\n"}); got != want {
		t.Errorf("getcap = %v, want %v", got, want)
	}
}

// TestBad reads an attribute that holds no capabilities.
func TestBad(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f", Xattrs: []applettest.Xattr{{Name: caps.Attr, Value: "\x00\x00\x00\x02 short"}}})
	want := answer{stderr: "Failed to get capabilities of file 'f' (The attribute security.capability does not hold capabilities)\n"}
	if got := runIn(t, Getcap, mem, "/w", "", "f"); got != want {
		t.Errorf("getcap = %v, want %v", got, want)
	}
}

// plainFS is a file system of another system.
type plainFS struct{ fs.FS }

// Resolve returns the name of the file abs.
func (p plainFS) Resolve(abs string) (fs.FS, string, error) {
	return p, strings.TrimPrefix(path.Clean(abs), "/"), nil
}

// TestSystem checks the real file system. Another system than Linux has no
// capabilities of files, and the applets must say so. On Linux, a new file has
// none, and only root can give it some.
func TestSystem(t *testing.T) {
	dir := t.TempDir()
	fsys, rel, err := (&applet.Invocation{FS: vfs.OS(), Dir: dir}).Resolve(".")
	if err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(fsys, rel, []applettest.File{{Path: "d", Dir: true}, {Path: "d/f", Data: "x"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		for _, ns := range []vfs.Namespace{vfs.OS(), plainFS{fstest.MapFS{}}} {
			if got, want := runIn(t, Getcap, ns, dir, "", "-r", "d"), (answer{stderr: "getcap: Only the files of Linux have capabilities\n", status: 1}); got != want {
				t.Errorf("getcap = %v, want %v", got, want)
			}
			if got, want := runIn(t, Setcap, ns, dir, "", "cap_chown=p", "d/f"), (answer{stderr: "setcap: Only the files of Linux have capabilities\n", status: 1}); got != want {
				t.Errorf("setcap = %v, want %v", got, want)
			}
		}
		return
	}
	if got, want := runIn(t, Getcap, vfs.OS(), dir, "", "-r", "-v", "d"), (answer{stdout: "d (Not a regular file)\nd/f\n"}); got != want {
		t.Errorf("getcap = %v, want %v", got, want)
	}
	got := runIn(t, Setcap, vfs.OS(), dir, "", "cap_chown=ep", "d/f")
	if got.status != 0 {
		if want := (answer{stderr: "Failed to set capabilities on file 'd/f': Operation not permitted\n", status: 1}); got != want {
			t.Errorf("setcap = %v, want %v", got, want)
		}
		return
	}
	if got, want := runIn(t, Getcap, vfs.OS(), dir, "", "-r", "d"), (answer{stdout: "d/f cap_chown=ep\n"}); got != want {
		t.Errorf("getcap = %v, want %v", got, want)
	}
	if got := runIn(t, Setcap, vfs.OS(), dir, "", "-r", "d/f"); got != (answer{}) {
		t.Errorf("setcap -r = %v", got)
	}
}
