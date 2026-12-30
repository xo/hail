package getfacl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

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
// of fsys, with the users of the system.
func runIn(t *testing.T, cmd *applet.Command, fsys vfs.Namespace, dir, stdin string, args ...string) answer {
	t.Helper()
	return runWith(t, cmd, stdin, args, func(inv *applet.Invocation) {
		inv.FS, inv.Dir = fsys, dir
	})
}

// runWith runs cmd with the input stdin and the arguments args, after change
// set the rest of the invocation.
func runWith(t *testing.T, cmd *applet.Command, stdin string, args []string, change func(inv *applet.Invocation)) answer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Applet: cmd.Name,
	}
	inv.Host.Users = applet.SystemHost().Users
	change(inv)
	res := cmd.Run(ctx, inv)
	if ctx.Err() != nil {
		t.Fatalf("%q did not end", args)
	}
	return answer{stdout.String(), stderr.String(), res.Status}
}

// memTree returns a file system in memory with the files files in /w, for a
// user who is not 0.
func memTree(t *testing.T, files ...applettest.File) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(44000, 44000, []int{44005})
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return mem
}

// aclOf returns the access ACL of the file name of mem as text.
func aclOf(t *testing.T, mem *vfs.Mem, name string) string {
	t.Helper()
	a, err := mem.GetACL(name, vfs.AccessACL, true)
	if err != nil {
		t.Fatal(err)
	}
	return newNames(&applet.Invocation{}, true).aclText(a, "", true, false)
}

// userTable is a part Users that knows some odd names.
type userTable struct{ applet.Users }

// LookupUser finds the user 44001.
func (userTable) LookupUser(name string, id int, byID bool) (applet.User, error) {
	if byID && id == 44001 || !byID && name == "a b:\x1b[31m\\" {
		return applet.User{Name: "a b:\x1b[31m\\", UID: 44001}, nil
	}
	return applet.User{}, errors.New("no such user")
}

// LookupGroup finds no group.
func (userTable) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, errors.New("no such group")
}

// TestTerminal checks that no control character of a name reaches a terminal
// (D82), and that a pipe gets each byte.
func TestTerminal(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "e\x1b[2J\nx", Data: "x", Mode: "640"})
	in := func(tty bool, cmd *applet.Command, args ...string) answer {
		return runWith(t, cmd, "", args, func(inv *applet.Invocation) {
			inv.FS, inv.Dir, inv.Host.Users = mem, "/w", userTable{}
			if tty {
				inv.Host.Terms = terminals{tty: []any{inv.Stdout, inv.Stderr}}
			}
		})
	}
	if got := in(false, Setfacl, "-m", `u:a\040b\072\033[31m\\:rwx,m::r`, "e\x1b[2J\nx"); got != (answer{}) {
		t.Fatal(got)
	}
	const head = "\n# owner: 44000\n# group: 44000\nuser::rw-\n"
	const tail = "group::r--\nmask::r--\nother::---\n\n"
	for _, test := range []struct {
		tty  bool
		cmd  *applet.Command
		args []string
		want answer
	}{
		{false, Getfacl, []string{"e\x1b[2J\nx"}, answer{stdout: "# file: e\x1b[2J\\012x" + head + "user:a\\040b\\072\x1b[31m\\\\:rwx\t#effective:r--\n" + tail}},
		{true, Getfacl, []string{"e\x1b[2J\nx"}, answer{stdout: `# file: e\033[2J\012x` + head + `user:a\040b\072\033[31m\\:rwx` + "\t\t#effective:r--\n" + tail}},
		{true, Getfacl, []string{"no\x1b"}, answer{stderr: `getfacl: no\033: No such file or directory` + "\n", status: 1}},
		{true, Setfacl, []string{"-m", "u::r", "no\x1b"}, answer{stderr: `setfacl: no\033: No such file or directory` + "\n", status: 1}},
		{true, Setfacl, []string{"-M", "no\x1b", "f"}, answer{stderr: `setfacl: no\033: No such file or directory` + "\n", status: 2}},
		{true, Setfacl, []string{"--test", "-x", "m", "-n", "-m", "u::r", "e\x1b[2J\nx"}, answer{stderr: "setfacl: e\\033[2J\\012x: Malformed access ACL `user::r--,user:a\\040b\\072\\033[31m\\\\:rwx,group::r--,other::---': Missing or wrong entry at entry 4\n", status: 1}},
		{true, Setfacl, []string{"--test", "-m", "u::r", "e\x1b[2J\nx"}, answer{stdout: `e\033[2J\012x: u::r--,u:a\040b\072\033[31m\\:rwx,g::r--,m::rwx,o::---,*` + "\n"}},
		{true, Getfacl, []string{"-t", "e\x1b[2J\nx"}, answer{stdout: `# file: e\033[2J\012x` + "\nUSER   44000           rw-     \n" + `user   a b:\033[31m\\  rWX     ` + "\nGROUP  44000           r--     \nmask                   r--     \nother                  ---     \n\n"}},
	} {
		if got := in(test.tty, test.cmd, test.args...); got != test.want {
			t.Errorf("%s %q, terminal %v = %v\nwant %v", test.cmd.Name, test.args, test.tty, got, test.want)
		}
	}
}

// TestHeader checks the lines with the owner and the flags, and the slash at
// the start of a name.
func TestHeader(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "d", Dir: true}, applettest.File{Path: "f", Data: "x"})
	if err := vfs.Chmod(mem, "w/d", 0o755|fs.ModeSetgid|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	const strip = "getfacl: Removing leading '/' from absolute path names\n"
	owner := "# owner: 44000\n# group: 44000\n"
	const file, dir = "user::rw-\ngroup::r--\nother::r--\n\n", "# flags: -st\nuser::rwx\ngroup::r-x\nother::r-x\n\n"
	for _, test := range []struct {
		args []string
		want answer
	}{
		{[]string{"d", "f"}, answer{stdout: "# file: d\n" + owner + dir + "# file: f\n" + owner + file}},
		{[]string{"/w/d", "/w/f"}, answer{stdout: "# file: w/d\n" + owner + dir + "# file: w/f\n" + owner + file, stderr: strip}},
		{[]string{"-p", "/w/f"}, answer{stdout: "# file: /w/f\n" + owner + file}},
	} {
		if got := runIn(t, Getfacl, mem, "/w", "", test.args...); got != test.want {
			t.Errorf("%q = %v\nwant %v", test.args, got, test.want)
		}
	}
}

// plainFS is a file system without the ACLs of POSIX, as those of macOS,
// OpenBSD and Windows are.
type plainFS struct{ fs.FS }

// Resolve returns the name of the file abs.
func (p plainFS) Resolve(abs string) (fs.FS, string, error) {
	return p, strings.TrimPrefix(path.Clean(abs), "/"), nil
}

// TestNoACLs checks the message of a system whose ACLs hail does not read. On
// OpenBSD, which has none, the mode says all.
func TestNoACLs(t *testing.T) {
	fsys := plainFS{fstest.MapFS{"w/f": {Mode: 0o640}}}
	const text = "f: The ACLs of this system are not of POSIX, and hail does not read them\n"
	want := answer{stderr: "getfacl: " + text, status: 1}
	if runtime.GOOS == "openbsd" {
		want = answer{stdout: "user::rw-\ngroup::r--\nother::---\n\n"}
	}
	if got := runIn(t, Getfacl, fsys, "/w", "", "-c", "f"); got != want {
		t.Errorf("getfacl = %v, want %v", got, want)
	}
	want = answer{stderr: "setfacl: " + text, status: 1}
	if runtime.GOOS == "openbsd" {
		want = answer{stderr: "setfacl: f: Operation not supported\n", status: 1}
	}
	if got := runIn(t, Setfacl, fsys, "/w", "", "-m", "u:1:r", "f"); got != want {
		t.Errorf("setfacl = %v, want %v", got, want)
	}
}

// failFS is a file system in memory whose ACLs give the error err.
type failFS struct {
	*vfs.Mem
	err error
}

// Resolve returns the name of the file abs.
func (f failFS) Resolve(abs string) (fs.FS, string, error) {
	_, name, err := f.Mem.Resolve(abs)
	return f, name, err
}

// GetACL fails.
func (f failFS) GetACL(name string, _ vfs.ACLKind, _ bool) (vfs.ACL, error) {
	return nil, &fs.PathError{Op: "getfacl", Path: name, Err: f.err}
}

// SetACL fails.
func (f failFS) SetACL(name string, _ vfs.ACLKind, _ vfs.ACL, _ bool) error {
	return &fs.PathError{Op: "setfacl", Path: name, Err: f.err}
}

// TestMode checks a file system without ACLs, where the mode of a file says
// all, and one with ACLs of another kind, whose mode does not.
func TestMode(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f", Mode: "640"})
	plain := failFS{mem, syscall.ENOTSUP}
	if got, want := runIn(t, Getfacl, plain, "/w", "", "-c", "f"), (answer{stdout: "user::rw-\ngroup::r--\nother::---\n\n"}); got != want {
		t.Errorf("getfacl = %v, want %v", got, want)
	}
	if got := runIn(t, Setfacl, plain, "/w", "", "-m", "g::rw,o::r", "f"); got != (answer{}) {
		t.Errorf("setfacl of a mode = %v", got)
	}
	if got, want := runIn(t, Setfacl, plain, "/w", "", "-m", "u:1:r", "f"), (answer{stderr: "setfacl: f: Operation not supported\n", status: 1}); got != want {
		t.Errorf("setfacl of a user = %v, want %v", got, want)
	}
	if fi, err := fs.Stat(mem, "w/f"); err != nil || fi.Mode() != 0o664 {
		t.Errorf("the mode is %v, %v", fi.Mode(), err)
	}
	other := failFS{mem, vfs.ErrOtherACL}
	const text = "f: This file system has ACLs of NFSv4, which hail does not read\n"
	if got, want := runIn(t, Getfacl, other, "/w", "", "-c", "f"), (answer{stderr: "getfacl: " + text, status: 1}); got != want {
		t.Errorf("getfacl of NFSv4 = %v, want %v", got, want)
	}
	if got, want := runIn(t, Setfacl, other, "/w", "", "-m", "g::r", "f"), (answer{stderr: "setfacl: " + text, status: 1}); got != want {
		t.Errorf("setfacl of NFSv4 = %v, want %v", got, want)
	}
}

// TestSwap puts a link in the place of a file after the walk found the file.
// No change reaches the file that the link names.
func TestSwap(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "d", Dir: true}, applettest.File{Path: "d/f", Mode: "600"}, applettest.File{Path: "out", Mode: "600"})
	d, err := vfs.OpenDir(mem, "w/d")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	info, err := d.Lstat("f")
	if err != nil {
		t.Fatal(err)
	}
	in, err := inDir(d, "d/f", "f", info)
	if err != nil {
		t.Fatal(err)
	}
	single, err := openFile(&applet.Invocation{FS: mem, Dir: "/w"}, "d/f", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := mem.Remove("w/d/f"); err != nil {
		t.Fatal(err)
	}
	if err := mem.Symlink("../out", "w/d/f"); err != nil {
		t.Fatal(err)
	}
	for _, f := range []*file{in, single} {
		if err := f.set(vfs.AccessACL, vfs.ModeACL(0o777)); err == nil {
			t.Error("set gave no error")
		}
		if err := f.chmod(0o777); err == nil {
			t.Error("chmod gave no error")
		}
	}
	if fi, err := fs.Stat(mem, "w/out"); err != nil || fi.Mode() != 0o600 {
		t.Errorf("the file outside has the mode %v, %v", fi.Mode(), err)
	}
}

// TestRestorePhysical checks where the names of a dump lead with -P.
func TestRestorePhysical(t *testing.T) {
	files := []applettest.File{
		{Path: "out", Dir: true}, {Path: "out/f", Mode: "600"},
		{Path: "in", Dir: true}, {Path: "in/d", Dir: true}, {Path: "in/f", Mode: "600"},
		{Path: "in/l", Link: "../out"}, {Path: "in/lf", Link: "f"},
	}
	const link, missing = "Too many levels of symbolic links\n", "No such file or directory\n"
	lookup := func(dir, text string) string {
		return "setfacl: lookup of directory " + dir + " without following symlinks: " + text
	}
	for _, test := range []struct {
		name string
		// message is the error, and changed the file with another ACL after
		// the run.
		message, changed string
	}{
		{"f", "", "w/in/f"},
		{"d/../f", "", "w/in/f"},
		{"../out/f", "", "w/out/f"},
		{"/w/out/f", "", "w/out/f"},
		{"d/", "", "w/in/d"},
		{"d/.", "", "w/in/d"},
		{"d/..", "", "w/in"},
		{"lf", "setfacl: lf: " + link, ""},
		{"l", "setfacl: l: " + link, ""},
		{"l/", "setfacl: l/: " + link, ""},
		{"l/f", lookup("l/", link), ""},
		{"l/.", lookup("l/", link), ""},
		{"/w/in/l/f", lookup("/w/in/l/", link), ""},
		{"no/f", lookup("no/", missing), ""},
		{"f/", "setfacl: f/: " + applet.ErrorText(syscall.ENOTDIR) + "\n", ""},
		{strings.Repeat("d/../", 1000) + "f", lookup(strings.Repeat("d/../", 1000), "File name too long\n"), ""},
	} {
		mem := memTree(t, files...)
		want := answer{stderr: test.message}
		if test.message != "" {
			want.status = 1
		}
		got := runIn(t, Setfacl, mem, "/w/in", "# file: "+test.name+"\nuser::rwx\nuser:44001:r--\ngroup::---\nother::---\n", "-P", "--restore=-")
		if got != want {
			t.Errorf("%.40q: %v, want %v", test.name, got, want)
		}
		for _, f := range []string{"w", "w/in", "w/in/d", "w/in/f", "w/out", "w/out/f"} {
			if got := aclOf(t, mem, f) != ""; got != (f == test.changed) {
				t.Errorf("%.40q: %s has another ACL: %v", test.name, f, got)
			}
		}
	}
}

// TestRestoreOwner checks the owner, the group and the flags of a dump.
func TestRestoreOwner(t *testing.T) {
	const entries = "user::rwx\ngroup::r-x\nother::---\n\n"
	mem := memTree(t, applettest.File{Path: "f"}, applettest.File{Path: "g"}, applettest.File{Path: "h", Mode: "600"})
	if err := vfs.Chmod(mem, "w/h", 0o600|fs.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	stdin := "# file: f\n# group: 44005\n# flags: -s-\n" + entries + "# file: g\n# owner: 44009\n# group: 44009\n# flags: s--\n" + entries + "# file: h\n" + entries
	got := runIn(t, Setfacl, mem, "/w", stdin, "-P", "--restore=-")
	if want := (answer{stderr: "setfacl: g: Cannot change owner/group: Operation not permitted\n", status: 1}); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	for name, want := range map[string]string{"f": "44005 grwxr-x---", "g": "44000 urwxr-x---", "h": "44000 -rwxr-x---"} {
		fi, err := fs.Stat(mem, "w/"+name)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := vfs.StatOf(fi)
		if got := fmt.Sprintf("%d %v", st.GID, fi.Mode()); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// endless gives the text of text again and again.
type endless struct {
	text string
	at   int
}

// Read fills p.
func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = e.text[e.at%len(e.text)]
		e.at++
	}
	return len(p), nil
}

// TestLongLine gives a line that has no end.
func TestLongLine(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f"})
	for _, test := range []struct {
		args []string
		want answer
	}{
		{[]string{"-M", "-", "f"}, answer{stderr: "setfacl: The line is too long in line 0 of standard input\n", status: 2}},
		{[]string{"-P", "--restore=-"}, answer{stderr: "setfacl: standard input: The line is too long\n", status: 1}},
	} {
		got := runWith(t, Setfacl, "", test.args, func(inv *applet.Invocation) {
			inv.FS, inv.Dir, inv.Stdin = mem, "/w", io.LimitReader(&endless{text: "#"}, 1<<30)
		})
		if got != test.want {
			t.Errorf("%q = %v, want %v", test.args, got, test.want)
		}
	}
}

// FuzzParse checks that no text makes the parser panic or stop short, and
// that an entry comes back from its text.
func FuzzParse(f *testing.F) {
	for _, s := range []string{"u:1:rwx,g::r", "d:u:a\\040b:rX", " d :m: 07", "u:\\", "x:", "u:-1:X-w"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n := newNames(&applet.Invocation{}, true)
		for _, p := range []*parser{{names: n, prefix: true}, {names: n, remove: true}, {names: n, remove: true, rights: true}} {
			cmds, at, ok := p.parseACL(s)
			if at < 0 || at > len(s) || ok && at != 0 {
				t.Errorf("%q: the place %d, %v", s, at, ok)
			}
			for _, c := range cmds {
				if p.remove || c.execute || c.kind != vfs.AccessACL {
					continue
				}
				text := n.entryText(vfs.ACLEntry{Tag: c.tag, Perm: c.perm, ID: c.id}, false, false)
				again, _, ok := (&parser{names: n}).parseACL(text)
				if !ok || len(again) != 1 || again[0] != c {
					t.Errorf("%q: %q gives %v, want %v", s, text, again, c)
				}
			}
			p.parseLine(s)
		}
		name := unescape(s)
		if again := unescape(printable(name, pathEscapes, true)); again != name && !strings.Contains(name, "\x00") {
			t.Errorf("the name %q comes back as %q", name, again)
		}
	})
}

// TestSystem sets, reads, saves and restores ACLs on the file system of the
// host. A system or a folder without ACLs of POSIX must say so.
func TestSystem(t *testing.T) {
	dir := t.TempDir()
	fsys, rel, err := (&applet.Invocation{FS: vfs.OS(), Dir: dir}).Resolve(".")
	if err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(fsys, rel, []applettest.File{
		{Path: "d", Dir: true, Mode: "750"}, {Path: "d/f", Data: "x", Mode: "640"}, {Path: "out", Data: "x", Mode: "600"},
	}, 0o022); err != nil {
		t.Fatal(err)
	}
	sys := func(cmd *applet.Command, args ...string) answer { return runIn(t, cmd, vfs.OS(), dir, "", args...) }
	mode := func(name, want string) {
		t.Helper()
		fi, err := fs.Stat(fsys, path.Join(rel, name))
		if err != nil || fi.Mode().Perm().String() != want {
			t.Errorf("the mode of %s is %v, %v, want %s", name, fi.Mode(), err, want)
		}
	}
	got := sys(Getfacl, "-cR", "d")
	switch acls, ok := vfs.ACLsOf(fsys); {
	case ok:
		_, err := acls.GetACL(path.Join(rel, "d"), vfs.AccessACL, true)
		if errors.Is(err, vfs.ErrOtherACL) {
			if got.status != 1 || !strings.Contains(got.stderr, "NFSv4") {
				t.Errorf("getfacl = %v", got)
			}
			t.Skip("the folder has ACLs of NFSv4")
		}
	case runtime.GOOS == "openbsd":
	case runtime.GOOS == "linux" || runtime.GOOS == "freebsd" || runtime.GOOS == "netbsd":
		t.Fatal("the file system of the host has no ACLs")
	default:
		if got.stdout != "" || got.status != 1 || !strings.Contains(got.stderr, "are not of POSIX") {
			t.Errorf("getfacl = %v", got)
		}
		t.Skip("hail reads no ACLs here")
	}
	if want := (answer{stdout: "user::rwx\ngroup::r-x\nother::---\n\nuser::rw-\ngroup::r--\nother::---\n\n"}); got != want {
		t.Fatalf("getfacl of the modes = %v, want %v", got, want)
	}
	if got := sys(Setfacl, "-m", "g::rw", "d/f"); got != (answer{}) {
		t.Errorf("setfacl of a mode = %v", got)
	}
	mode("d/f", "-rw-rw----")
	got = sys(Setfacl, "-R", "-m", "u:44001:rwX,d:g:44002:rx", "d")
	if strings.Contains(got.stderr, "Operation not supported") {
		t.Skipf("the folder %s has no ACLs", dir)
	}
	if ids, err := os.ReadFile("/proc/self/uid_map"); err == nil && !strings.Contains(string(ids), "4294967295") {
		t.Skip("this user namespace does not have the user 44001")
	}
	if got != (answer{}) {
		t.Fatalf("setfacl -R = %v", got)
	}
	mode("d/f", "-rw-rw----")
	const file = "user::rw-\nuser:44001:rw-\ngroup::rw-\nmask::rw-\nother::---\n\n"
	want := answer{stdout: "user::rwx\nuser:44001:rwx\ngroup::r-x\nmask::rwx\nother::---\n" +
		"default:user::rwx\ndefault:group::r-x\ndefault:group:44002:r-x\ndefault:mask::r-x\ndefault:other::---\n\n" + file}
	if got := sys(Getfacl, "-cR", "d"); got != want {
		t.Errorf("getfacl -R = %v, want %v", got, want)
	}
	dump := sys(Getfacl, "-R", "d")
	if got := sys(Setfacl, "-R", "-b", "d"); got != (answer{}) {
		t.Errorf("setfacl -b = %v", got)
	}
	if got := sys(Getfacl, "-cR", "d"); strings.Contains(got.stdout, "44001") || strings.Contains(got.stdout, "default") {
		t.Errorf("getfacl after setfacl -b = %v", got)
	}
	if got := runIn(t, Setfacl, vfs.OS(), dir, dump.stdout, "-P", "--restore=-"); got != (answer{}) {
		t.Errorf("setfacl --restore = %v", got)
	}
	if got := sys(Getfacl, "-cR", "d"); got != want {
		t.Errorf("getfacl after the restore = %v, want %v", got, want)
	}
	if got := sys(Setfacl, "-m", "d:u:1:r", "d/f"); got != (answer{stderr: "setfacl: d/f: Only directories can have default ACLs\n", status: 1}) {
		t.Errorf("a default ACL of a file = %v", got)
	}
	// A link out of the tree is not for -R, and -P refuses one.
	if err := vfs.Symlink(fsys, "../out", path.Join(rel, "d/l")); err != nil {
		t.Fatal(err)
	}
	if got := sys(Setfacl, "-R", "-m", "u:44001:rwx", "d"); got != (answer{}) {
		t.Errorf("setfacl -R with a link = %v", got)
	}
	if got := sys(Setfacl, "-P", "-m", "u:44001:rwx", "d/l"); got != (answer{stderr: "setfacl: d/l: Too many levels of symbolic links\n", status: 1}) {
		t.Errorf("setfacl -P of a link = %v", got)
	}
	mode("out", "-rw-------")
	if got := sys(Setfacl, "-RL", "-m", "u:44001:rwx", "d"); got != (answer{}) {
		t.Errorf("setfacl -RL = %v", got)
	}
	mode("out", "-rw-rwx---")
}
