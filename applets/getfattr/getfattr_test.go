package getfattr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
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
	"github.com/xo/hail/applets/internal/octal"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of getfattr and compares the answers with
// getfattr of attr.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Getfattr)
}

// TestGoldenSetfattr runs the cases of setfattr and compares the answers
// with setfattr of attr.
func TestGoldenSetfattr(t *testing.T) {
	applettest.Golden(t, Setfattr)
}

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

// run runs cmd with the arguments args in the folder dir of fsys. With tty,
// its output and its messages go to a terminal.
func run(t *testing.T, cmd *applet.Command, fsys vfs.Namespace, dir string, tty bool, args ...string) answer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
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

// attrs returns the attributes of a file of a tree.
func attrs(pairs ...string) []applettest.Xattr {
	var x []applettest.Xattr
	for i := 0; i < len(pairs); i += 2 {
		x = append(x, applettest.Xattr{Name: pairs[i], Value: pairs[i+1]})
	}
	return x
}

// memTree returns a file system in memory with the files files in /w, for a
// user who is not 0.
func memTree(t *testing.T, files ...applettest.File) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(1000, 1000, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return mem
}

// TestTerminal checks that no control character of a name or a value
// reaches a terminal (D82), and that a pipe gets each byte.
func TestTerminal(t *testing.T) {
	mem := memTree(t, applettest.File{
		Path: "e\x1b[2J", Data: "x",
		Xattrs: attrs("user.\x07n", "0123456789 é \xff\x1b[0m\t\u009b 0123456789 0123456789", "user.t", "one\ntwo\n\x1b]0;x\x07"),
	})
	pipe := run(t, Getfattr, mem, "/w", false, "-d", "-e", "text", "e\x1b[2J")
	want := answer{stdout: "# file: e\x1b[2J\nuser.\x07n=\"0123456789 é \xff\x1b[0m\t\u009b 0123456789 0123456789\"\nuser.t=\"one\\012two\\012\x1b]0;x\x07\"\n\n"}
	if pipe != want {
		t.Errorf("to a pipe: %v\nwant %v", pipe, want)
	}
	tty := run(t, Getfattr, mem, "/w", true, "-d", "-e", "text", "e\x1b[2J")
	want = answer{stdout: `# file: e\033[2J` + "\n" + `user.\007n="0123456789 é \377\033[0m\011\302\233 0123456789 0123456789"` + "\n" + `user.t="one\012two\012\033]0;x\007"` + "\n\n"}
	if tty != want {
		t.Errorf("to a terminal: %v\nwant %v", tty, want)
	}
	// What a terminal shows sets the same attributes again.
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "dump", Data: strings.Replace(tty.stdout, `e\033[2J`, "copy", 1)}, {Path: "copy"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	if got := run(t, Setfattr, mem, "/w", false, "-hP", "--restore=dump"); got != (answer{}) {
		t.Errorf("restore: %v", got)
	}
	if got := run(t, Getfattr, mem, "/w", false, "-d", "-e", "text", "copy"); got.stdout != strings.Replace(pipe.stdout, "e\x1b[2J", "copy", 1) {
		t.Errorf("after the restore: %v", got)
	}
	if got := run(t, Getfattr, mem, "/w", true, "--only-values", "-n", "user.t", "e\x1b[2J"); got.stdout != "one\ntwo\n"+`\033]0;x\007` {
		t.Errorf("--only-values to a terminal: %v", got)
	}
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		want answer
	}{
		{Getfattr, []string{"-n", "user.\x1b", "no\x1b"}, answer{stderr: "no\\033: user.\\033: No such file or directory\n", status: 1}},
		{Getfattr, []string{"-n", "user.\x1b", "copy"}, answer{stderr: "copy: user.\\033: No such attribute\n", status: 1}},
		{Getfattr, []string{"-m", "\x1b(", "copy"}, answer{stderr: "getfattr: invalid regular expression \"\\033(\"\n", status: 1}},
		{Setfattr, []string{"-x", "user.x", "no\x1b"}, answer{stderr: "setfattr: no\\033: No such file or directory\n", status: 1}},
	} {
		if got := run(t, test.cmd, mem, "/w", true, test.args...); got != test.want {
			t.Errorf("%s %q = %v, want %v", test.cmd.Name, test.args, got, test.want)
		}
	}
}

// TestAbsolute checks the slash at the start of a name.
func TestAbsolute(t *testing.T) {
	mem := memTree(t,
		applettest.File{Path: "d", Dir: true, Xattrs: attrs("user.d", "")},
		applettest.File{Path: "d/f", Xattrs: attrs("user.f", "")})
	const strip = "getfattr: Removing leading '/' from absolute path names\n"
	// Two slashes start the name of a computer on Windows.
	double := "//w/d/f"
	if runtime.GOOS == "windows" {
		double = "/w/d/f"
	}
	for _, test := range []struct {
		args []string
		want answer
	}{
		{[]string{"-R", "/w/d", double}, answer{stdout: "# file: w/d\nuser.d\n\n# file: w/d/f\nuser.f\n\n# file: w/d/f\nuser.f\n\n", stderr: strip}},
		{[]string{"--absolute-names", "/w/d"}, answer{stdout: "# file: /w/d\nuser.d\n\n"}},
		{[]string{"-n", "user.x", "/w/d"}, answer{stderr: "/w/d: user.x: No such attribute\n", status: 1}},
		{[]string{"/w"}, answer{}},
	} {
		if got := run(t, Getfattr, mem, "/", false, test.args...); got != test.want {
			t.Errorf("%q = %v, want %v", test.args, got, test.want)
		}
	}
}

// TestPermission checks files that the user cannot read. A value that does
// not show leaves the status 0 without -n, as in the reference.
func TestPermission(t *testing.T) {
	mem := memTree(t,
		applettest.File{Path: "d", Dir: true, Xattrs: attrs("user.d", "d")},
		applettest.File{Path: "d/f", Mode: "200", Xattrs: attrs("user.f", "f")},
		applettest.File{Path: "d/s", Dir: true, Xattrs: attrs("user.s", "s")},
		applettest.File{Path: "d/s/x", Xattrs: attrs("user.x", "x")})
	if err := vfs.Chmod(mem, "w/d/s", 0o300); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args []string
		want answer
	}{
		{[]string{"d/f"}, answer{stdout: "# file: d/f\nuser.f\n\n"}},
		{[]string{"-d", "d/f"}, answer{stderr: "d/f: user.f: Permission denied\n"}},
		{[]string{"-n", "user.f", "d/f"}, answer{stderr: "d/f: user.f: Permission denied\n", status: 1}},
		{[]string{"-R", "d"}, answer{stdout: "# file: d\nuser.d\n\n# file: d/f\nuser.f\n\n", stderr: "getfattr: d/s: Permission denied\n", status: 1}},
	} {
		if got := run(t, Getfattr, mem, "/w", false, test.args...); got != test.want {
			t.Errorf("%q = %v, want %v", test.args, got, test.want)
		}
	}
	if got, want := run(t, Setfattr, mem, "/w", false, "-n", "trusted.a", "d"), (answer{stderr: "setfattr: d: Operation not permitted\n", status: 1}); got != want {
		t.Errorf("setfattr = %v, want %v", got, want)
	}
}

// plainFS is a file system without extended attributes, as that of OpenBSD
// and Windows is.
type plainFS struct{ fs.FS }

// Resolve returns the name of the file abs.
func (p plainFS) Resolve(abs string) (fs.FS, string, error) {
	return p, strings.TrimPrefix(path.Clean(abs), "/"), nil
}

// TestNoXattrs checks the message of a system without extended attributes.
func TestNoXattrs(t *testing.T) {
	fsys := plainFS{fstest.MapFS{"w/f": {}, "w/dump": {Data: []byte("# file: f\nuser.a=1\n")}}}
	const text = ": Extended attributes are not supported on this system\n"
	for _, test := range []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Getfattr, []string{"f"}, "getfattr: f" + text},
		{Getfattr, []string{"-R", "."}, "getfattr: ." + text},
		{Getfattr, []string{"no"}, "getfattr: no: No such file or directory\n"},
		{Setfattr, []string{"-n", "user.a", "f"}, "setfattr: f" + text},
		{Setfattr, []string{"-x", "user.a", "f"}, "setfattr: f" + text},
	} {
		if got := run(t, test.cmd, fsys, "/w", false, test.args...); got != (answer{stderr: test.want, status: 1}) {
			t.Errorf("%s %q = %v, want %v and 1", test.cmd.Name, test.args, got, test.want)
		}
	}
}

// TestRestorePhysical checks where the names of a dump lead with -P.
func TestRestorePhysical(t *testing.T) {
	files := []applettest.File{
		{Path: "out", Dir: true},
		{Path: "out/f", Data: "x"},
		{Path: "in", Dir: true},
		{Path: "in/d", Dir: true},
		{Path: "in/f", Data: "x"},
		{Path: "in/l", Link: "../out"},
		{Path: "in/lf", Link: "f"},
		{Path: "in/loop", Link: "loop"},
	}
	link := ": Too many levels of symbolic links"
	missing := ": No such file or directory"
	for _, test := range []struct {
		name string
		// lookup is the error of the lookup, and changed the file that has
		// the attribute after the run.
		lookup, changed string
	}{
		{"f", "", "w/in/f"},
		{"./f", "", "w/in/f"},
		{"d/../f", "", "w/in/f"},
		{"../out/f", "", "w/out/f"},
		{"/w/out/f", "", "w/out/f"},
		{"//w/./out//f", "", "w/out/f"},
		{"/../../w/out/f", "", "w/out/f"},
		{"../../w/out/f", "", "w/out/f"},
		{"..", "", "w"},
		{"../..", "", "."},
		{"d/", "", "w/in/d"},
		{"d/.", "", "w/in/d"},
		{"d/..", "", "w/in"},
		{".", "", "w/in"},
		{"/", "", "."},
		{"l/f", link, ""},
		{"l/", link, ""},
		{"l/.", link, ""},
		{"l/..", link, ""},
		{"d/../l/f", link, ""},
		{"l/../in/f", link, ""},
		{"/w/in/l/f", link, ""},
		{"loop/f", link, ""},
		{"no/f", missing, ""},
		{"no/../f", missing, ""},
		{"f/../f", ": " + applet.ErrorText(syscall.ENOTDIR), ""},
		{strings.Repeat("d/../", 1000) + "f", ": File name too long", ""},
		{strings.Repeat("d/../", 800) + "f", "", "w/in/f"},
	} {
		mem := memTree(t, files...)
		if err := applettest.MakeTree(mem, "w/in", []applettest.File{{Path: "dump", Data: "# file: " + test.name + "\nuser.a=1\n"}}, 0o022); err != nil {
			t.Fatal(err)
		}
		// Every user can write in the root of the tree.
		if err := vfs.Chmod(mem, ".", 0o777); err != nil && !errors.Is(err, fs.ErrPermission) {
			t.Fatal(err)
		}
		want := answer{}
		if test.lookup != "" {
			dir := test.name
			if i := strings.LastIndexByte(dir, '/'); i >= 0 {
				dir = dir[:i+1]
			}
			want = answer{stderr: "setfattr: lookup of directory " + dir + " without following symlinks" + test.lookup + "\n", status: 1}
		}
		got := run(t, Setfattr, mem, "/w/in", false, "-hP", "--restore=dump")
		if got != want {
			t.Errorf("%.40q: %v, want %v", test.name, got, want)
		}
		for _, f := range []string{".", "w", "w/in", "w/in/d", "w/in/f", "w/out", "w/out/f", "w/in/dump"} {
			if _, err := mem.Getxattr(f, "user.a", true); (err == nil) != (f == test.changed) {
				t.Errorf("%.40q: %s has the attribute: %v", test.name, f, err == nil)
			}
		}
	}
}

// TestDeep walks a tree that is deeper than the walk goes.
func TestDeep(t *testing.T) {
	mem := vfs.NewMemAs(0, 0, nil)
	p := "a"
	for range 4096 + 10 {
		if err := mem.Mkdir(p, 0o755); err != nil {
			// The names of a file system in memory have a limit too.
			break
		}
		p += "/a"
	}
	got := run(t, Getfattr, mem, "/", false, "-R", "a")
	if got.stdout != "" || got.stderr != "" && !strings.HasSuffix(got.stderr, ": File name too long\n") {
		t.Errorf("%.100q %.100q %d", got.stdout, got.stderr, got.status)
	}
}

// TestLongLine gives a dump with a line that has no end.
func TestLongLine(t *testing.T) {
	mem := memTree(t, applettest.File{Path: "f"})
	var stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"setfattr", "-hP", "--restore=-"}, Stderr: &stderr, FS: mem, Dir: "/w", Applet: "setfattr",
		Stdin: io.MultiReader(strings.NewReader("# file: f\nuser.a="), io.LimitReader(zeros{}, 1<<30)),
	}
	res := Setfattr.Run(context.Background(), inv)
	if want := "setfattr: standard input: The line is too long\n"; stderr.String() != want || res.Status != 1 {
		t.Errorf("%.100q %d, want %v", stderr.String(), res.Status, want)
	}
}

// zeros gives the digit 0 without end.
type zeros struct{}

// Read fills p.
func (zeros) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = '0'
	}
	return len(p), nil
}

// TestValues checks that each value comes back from each encoding.
func TestValues(t *testing.T) {
	values := []string{"", "a", "\\", "\"", "\"a\"", "a\\101", "0x61", "0sYWJj", "a\nb\rc", "\x00", "a\x00", "a\x00\x00", " a ", "é", "\xff\xfe", strings.Repeat("ab\x01", 100)}
	for _, v := range values {
		for _, enc := range []string{"", "text", "hex", "base64"} {
			for _, tty := range []bool{false, true} {
				s := encode([]byte(v), enc, tty)
				got, err := decode(s)
				want := v
				if strings.HasPrefix(s, "\"") {
					want = strings.TrimSuffix(v, "\x00")
				}
				if err != nil || string(got) != want {
					t.Errorf("%q in %q: %s gives %v, %v", v, enc, s, got, err)
				}
			}
		}
	}
}

// FuzzDecode checks that a value never makes decode panic, and that what
// decode gives comes back from encode.
func FuzzDecode(f *testing.F) {
	for _, s := range []string{`"a\"b\\"`, `\1\12\777`, "0x6 1", "0s YWI=\n", "0s====", `a\`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := decode(s)
		if err != nil {
			return
		}
		if again, err := decode(encode(v, "hex", false)); err != nil || !bytes.Equal(again, v) {
			t.Errorf("%q: %q, %v", v, again, err)
		}
		name := unescapeName(s)
		if again := unescapeName(octal.Escape(name, "\n\r\\=", true)); again != name {
			t.Errorf("the name %q comes back as %q", name, again)
		}
	})
}

// TestSystem sets, reads, dumps and removes attributes on the file system of
// the host. It skips a system without extended attributes, and says so for a
// folder without them. Where getfattr of attr 2.6.0 is on PATH, it must give
// the same.
func TestSystem(t *testing.T) {
	dir := t.TempDir()
	if _, ok := vfs.XattrsOf(rootFS(t, dir)); !ok {
		switch runtime.GOOS {
		case "linux", "darwin", "freebsd", "netbsd":
			t.Fatal("the file system of the host has no extended attributes")
		}
		if got := run(t, Getfattr, vfs.OS(), dir, false, "."); got.status != 1 || !strings.Contains(got.stderr, "not supported on this system") {
			t.Errorf("getfattr = %v", got)
		}
		t.Skip("hail has no extended attributes here")
	}
	fsys, rel, err := (&applet.Invocation{FS: vfs.OS(), Dir: dir}).Resolve(".")
	if err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(fsys, rel, []applettest.File{
		{Path: "d", Dir: true}, {Path: "d/f", Data: "x"}, {Path: "d/l", Link: "f"}, {Path: "out", Data: "x"}, {Path: "d/lo", Link: "../out"},
	}, 0o022); err != nil {
		t.Fatal(err)
	}
	set := run(t, Setfattr, vfs.OS(), dir, false, "-n", "user.a", "-v", `one line\012`, "d", "d/f")
	if set.status != 0 && strings.Contains(set.stderr, "Operation not supported") {
		t.Skipf("the folder %s has no extended attributes", dir)
	}
	if set != (answer{}) {
		t.Fatalf("setfattr = %v", set)
	}
	if got := run(t, Setfattr, vfs.OS(), dir, false, "-n", "user.b", "-v", "0s/wA=", "d/f"); got != (answer{}) {
		t.Errorf("setfattr = %v", got)
	}
	sorted := func(s string) string {
		blocks := strings.SplitAfter(s, "\n\n")
		slices.Sort(blocks)
		return strings.Join(blocks, "")
	}
	const block = "user.a=\"one line\\012\"\nuser.b=0s/wA=\n\n"
	want := "# file: d\nuser.a=\"one line\\012\"\n\n# file: d/f\n" + block + "# file: d/l\n" + block
	// macOS can add an attribute of its own to a new file.
	got := run(t, Getfattr, vfs.OS(), dir, false, "-R", "-d", "-m", "^user", "d")
	got.stdout = sorted(got.stdout)
	if got != (answer{stdout: want}) {
		t.Errorf("getfattr -R -d = %v, want %v", got, want)
	}
	if real := reference(t, dir, "-R", "-d", "d"); real != nil && sorted(string(real)) != want {
		t.Errorf("the reference reads %q, want %v", real, want)
	}
	if err := applettest.MakeTree(fsys, rel, []applettest.File{{Path: "dump", Data: "# file: d/f\nuser.a=\"two\"\nuser.c=0x63\n"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	// macOS has no namespaces, and takes a name of any form.
	foreign := answer{stderr: "setfattr: d: Operation not supported\n", status: 1}
	if runtime.GOOS == "darwin" {
		foreign = answer{}
	}
	for _, step := range []struct {
		cmd  *applet.Command
		args []string
		want answer
	}{
		{Setfattr, []string{"-x", "user.b", "d/f"}, answer{}},
		{Setfattr, []string{"-x", "user.b", "d/f"}, answer{stderr: "setfattr: d/f: No such attribute\n", status: 1}},
		{Setfattr, []string{"-hP", "--restore=dump"}, answer{}},
		{Getfattr, []string{"-d", "-m", "^user", "d/f"}, answer{stdout: "# file: d/f\nuser.a=\"two\"\nuser.c=\"c\"\n\n"}},
		{Getfattr, []string{"-n", "user.b", "d/f"}, answer{stderr: "d/f: user.b: No such attribute\n", status: 1}},
		{Setfattr, []string{"-n", "org.example", "-v", "x", "d"}, foreign},
		{Getfattr, []string{"d/no"}, answer{stderr: "getfattr: d/no: No such file or directory\n", status: 1}},
	} {
		if got := run(t, step.cmd, vfs.OS(), dir, false, step.args...); got != step.want {
			t.Errorf("%s %q = %v, want %v", step.cmd.Name, step.args, got, step.want)
		}
	}
	if got := run(t, Getfattr, vfs.OS(), dir, false, "d"); runtime.GOOS == "darwin" && !strings.Contains(got.stdout, "org.example\n") {
		t.Errorf("macOS hides an attribute: %v", got)
	}
}

// rootFS returns the file system that holds the folder dir of the host.
func rootFS(t *testing.T, dir string) fs.FS {
	t.Helper()
	fsys, _, err := (&applet.Invocation{FS: vfs.OS(), Dir: dir}).Resolve(".")
	if err != nil {
		t.Fatal(err)
	}
	return fsys
}

// reference returns the output of getfattr of attr 2.6.0 with the arguments
// args in the folder dir, or nil when it is not on PATH.
func reference(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	if runtime.GOOS != "linux" || runtime.Compiler == "tinygo" {
		return nil
	}
	version, err := exec.Command("getfattr", "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "getfattr 2.6.0" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "getfattr", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Errorf("getfattr of attr: %v", err)
	}
	return out
}

// TestSearchLimit checks that getfattr says that a search of -m took too many
// steps, and does not leave out the attribute in silence (D120).
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	mem := memTree(t, applettest.File{Path: "f", Xattrs: attrs("user.aa", "x")})
	got := run(t, Getfattr, mem, "/w", false, "-m", `(.)\1`, "f")
	if want := (answer{stderr: "f: user.aa: the regular expression takes too many steps\n", status: 1}); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}
