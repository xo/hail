package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/ls"
)

// init adds the applets of the tests of dispatch to testApplets. ls is the
// real applet. nproc prints its arguments, and tty the ID of its process,
// so that a test can tell an applet in the shell from a copy of hail.
func init() {
	testApplets["ls"] = ls.Ls
	testApplets["nproc"] = &applet.Command{Name: "nproc", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		fmt.Fprintf(inv.Stdout, "applet %s\n", strings.Join(inv.Args, " "))
		return applet.Exit(0)
	}}
	testApplets["tty"] = &applet.Command{Name: "tty", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		fmt.Fprintf(inv.Stdout, "pid=%d\n", os.Getpid())
		return applet.Exit(0)
	}}
}

// appletLinks makes a folder of links to the test binary, one for each of
// names, and returns it.
func appletLinks(t *testing.T, names ...string) (string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	dir := t.TempDir()
	for _, n := range names {
		if err := os.Symlink(self, filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	return self, dir
}

// TestLinkNeverStarts runs a link named ls as `ls --hail-starter -- /bin/sh`,
// as a user can through a sudoers rule for ls. It runs ls with those
// operands, as GNU ls does, and starts no shell (D48).
func TestLinkNeverStarts(t *testing.T) {
	_, dir := appletLinks(t, "ls")
	link := filepath.Join(dir, "ls")
	env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", asHail + "=1"}
	args := []string{"ls", "--hail-starter", "--", "/bin/sh"}
	stdout, stderr, st := runProgram(t, 30*time.Second, link, env, args...)
	want := "ls: unrecognized option '--hail-starter'\nTry 'ls --help' for more information.\n"
	if stdout != "" || stderr != want || st.Code != 2 {
		t.Errorf("%q = %q, %q, %d, want ls to refuse the option", args, stdout, stderr, st.Code)
	}
	if gnu := findProgram("ls"); gnu != "" {
		gout, gerr, gst := runProgram(t, 30*time.Second, gnu, []string{"LC_ALL=C"}, args...)
		if gout != stdout || gerr != stderr || gst.Code != st.Code {
			t.Errorf("GNU ls gave %q, %q, %d, and the link %q, %q, %d", gout, gerr, gst.Code, stdout, stderr, st.Code)
		}
	}
}

// TestStarterChecks runs a starter from a parent that is not hail, and
// with a request in its arguments. Each fails with status 127 (D48, D56).
func TestStarterChecks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := []string{"PATH=/usr/bin:/bin", asHail + "=1"}
	// The parent is sh.
	_, stderr, st := runProgram(t, 30*time.Second, "/bin/sh", env, "sh", "-c", `"$0" --hail-starter; exit $?`, self)
	want := "hail: --hail-starter: the parent process is not this binary of hail\n"
	if stderr != want || st.Code != 127 {
		t.Errorf("a starter under sh: %q, %d, want %q, 127", stderr, st.Code, want)
	}
	// The parent is hail, which gives no pipe, or a request in the
	// arguments.
	stdout, stderr, _ := runProgram(t, 30*time.Second, self, env, "hail", "-c",
		`"$BASH" --hail-starter; echo $?; "$BASH" --hail-starter fd=3 -- /bin/sh sh; echo $?`)
	want = "hail: starter: no request on a pipe\nhail: --hail-starter: the request comes on a pipe, not in the arguments\n"
	if stdout != "127\n127\n" || stderr != want {
		t.Errorf("a starter under hail: %q, %q, want %q, %q", stdout, stderr, "127\n127\n", want)
	}
}

// dispatchScript runs a program that is hail under the name of an applet,
// through the search, a path, a wrapper, exec and command -p, and then a
// GNU program that replaced the link. Its output is the same in hail and
// in bash.
const dispatchScript = `nproc a b
type nproc; command -v nproc; type -t nproc
hash
"$D/nproc" c
env nproc d
(exec nproc e)
command -p nproc --version | head -n 1
/usr/bin/cp --remove-destination /usr/bin/nproc "$D/nproc"
nproc --version | head -n 1
type nproc
hash
`

// TestShellDispatch runs links to hail from the shell, as D48 says, and
// compares the output with bash, which runs each link as a program.
func TestShellDispatch(t *testing.T) {
	self, dir := appletLinks(t, "nproc", "env", "head", "tty")
	for _, p := range []string{"/usr/bin/nproc", "/usr/bin/cp", "/usr/bin/head", "/usr/bin/env"} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("no %s", p)
		}
	}
	// head and env are not applets of the test binary, so the links run
	// as programs, which are GNU head and env.
	for _, n := range []string{"head", "env"} {
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/usr/bin/"+n, filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"LC_ALL=C", "PATH=" + dir, "D=" + dir, asHail + "=1", withApplets + "=1"}
	stdout, stderr, st := runProgram(t, 30*time.Second, self, env, "hail", "-c", dispatchScript)
	if stderr != "" || st.Code != 0 {
		t.Fatalf("hail: %q, %d", stderr, st.Code)
	}
	for _, line := range []string{"applet nproc a b\n", "applet " + dir + "/nproc c\n", "applet nproc d\n", "applet nproc e\n", "nproc (GNU coreutils)"} {
		if !strings.Contains(stdout, line) {
			t.Errorf("hail printed %q, want %q in it", stdout, line)
		}
	}
	bash := findBash53(t)
	if bash == "" {
		return
	}
	// Make the link again for bash.
	if err := os.Remove(filepath.Join(dir, "nproc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "nproc")); err != nil {
		t.Fatal(err)
	}
	bout, berr, bst := runProgram(t, 30*time.Second, bash, env, "bash", "-c", dispatchScript)
	if bout != stdout || berr != stderr || bst.Code != st.Code {
		t.Errorf("hail printed %q, %q, %d; bash printed %q, %q, %d", stdout, stderr, st.Code, bout, berr, bst.Code)
	}
}

// TestAppletByName checks what the name of hail decides: under hail, an
// applet runs for a name that PATH does not find, and shopt lists the
// options that only hail has. Under bash, sh and rbash neither holds, and
// each name takes the options by name (D76).
func TestAppletByName(t *testing.T) {
	self, _ := appletLinks(t, "tty")
	env := []string{"LC_ALL=C", "PATH=/nonexistent", asHail + "=1", withApplets + "=1"}
	const missing = "127\n"
	for _, tt := range []struct {
		argv []string
		want string
	}{
		{[]string{"hail", "-c", "echo x"}, "x\n"},
		{[]string{"hail", "-c", "hailprobe; echo $?"}, "3\n"},
		{[]string{"/usr/bin/hail", "-c", "hailprobe; echo $?"}, "3\n"},
		{[]string{"hail", "+O", "applet_fallback", "-c", "hailprobe; echo $?"}, missing},
		{[]string{"hail", "-r", "-c", "hailprobe; echo $?"}, missing},
		{[]string{"bash", "-c", "hailprobe; echo $?"}, missing},
		{[]string{"-bash", "-c", "hailprobe; echo $?"}, missing},
		{[]string{"sh", "-c", "hailprobe; echo $?"}, missing},
		{[]string{"rbash", "-c", "hailprobe; echo $?"}, missing},
		{[]string{"bash", "-O", "applet_fallback", "-c", "hailprobe; echo $?"}, "3\n"},
		{[]string{"hail", "-c", "shopt -p; true"}, "applet_fallback"},
		{[]string{"hail", "-O"}, "applet_fallback"},
		{[]string{"bash", "-c", "shopt -p; true"}, ""},
		{[]string{"bash", "-O"}, ""},
	} {
		stdout, stderr, _ := runProgram(t, 30*time.Second, self, env, tt.argv...)
		if strings.HasSuffix(tt.want, "\n") {
			if stdout != tt.want {
				t.Errorf("%q gives %q and %q, want %q", tt.argv, stdout, stderr, tt.want)
			}
			continue
		}
		for _, name := range []string{"applet_fallback", "applet_process", "hailapplets", "hailz"} {
			if got, want := strings.Contains(stdout, name), tt.want != ""; got != want {
				t.Errorf("%q lists %s: %v, want %v", tt.argv, name, got, want)
			}
		}
	}
}

// TestAppletWhere checks where an applet runs: in the shell in a script, as
// a copy of hail with applet_process, in an interactive shell, and in a
// shell of root (D48).
func TestAppletWhere(t *testing.T) {
	self, dir := appletLinks(t, "tty")
	env := []string{"LC_ALL=C", "PATH=" + dir, asHail + "=1", withApplets + "=1"}
	const script = `echo pid=$$; tty; shopt applet_fallback applet_process`
	tests := []struct {
		name       string
		args       []string
		inShell    bool
		fallback   string
		appletProc string
	}{
		{"script", []string{"-c", script}, true, "on", "off"},
		{"applet_process", []string{"-O", "applet_process", "-c", script}, false, "on", "on"},
		{"interactive", []string{"-i", "-c", script}, false, "on", "on"},
		{"interactive without", []string{"-i", "+O", "applet_process", "-c", script}, true, "on", "off"},
	}
	for _, test := range tests {
		stdout, stderr, st := runProgram(t, 30*time.Second, self, env, append([]string{"hail"}, test.args...)...)
		lines := strings.Split(stdout, "\n")
		// shopt fails when an option is off.
		if len(lines) < 4 {
			t.Errorf("%s: %q, %q, %d", test.name, stdout, stderr, st.Code)
			continue
		}
		if same := lines[0] == lines[1]; same != test.inShell {
			t.Errorf("%s: the shell is %s and the applet %s, want the same process: %v", test.name, lines[0], lines[1], test.inShell)
		}
		if !strings.HasSuffix(lines[2], test.fallback) || !strings.HasSuffix(lines[3], test.appletProc) {
			t.Errorf("%s: options %q and %q, want %s and %s", test.name, lines[2], lines[3], test.fallback, test.appletProc)
		}
	}
	// A shell of root runs a copy, whatever applet_process says. A user
	// namespace makes the shell root.
	unshare := findProgram("unshare")
	if unshare == "" {
		return
	}
	stdout, stderr, st := runProgram(t, 30*time.Second, unshare, env, "unshare", "-r", self, "-c", script)
	lines := strings.Split(stdout, "\n")
	if len(lines) < 2 {
		t.Skipf("no user namespace: %q, %q, %d", stdout, stderr, st.Code)
	}
	if len(lines) < 2 || lines[0] == lines[1] {
		t.Errorf("a shell of root: %q, want the applet in another process", stdout)
	}
}

// TestAppletNoexec runs hail through a mount that runs no program, as a
// user who is not root. A bind mount with noexec shows the binary of hail,
// the same file, in the folder D. The kernel refuses a link to that path,
// and so does hail, as bash does (D56).
func TestAppletNoexec(t *testing.T) {
	unshare := findProgram("unshare")
	if unshare == "" {
		t.Skip("no unshare")
	}
	self, _ := appletLinks(t)
	dir, links := t.TempDir(), t.TempDir()
	env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "SELF=" + self, "D=" + dir, "L=" + links, asHail + "=1", withApplets + "=1"}
	// unshare -c --keep-caps keeps the user and gives it the right to
	// mount in the new namespace.
	script := `mount --bind "${SELF%/*}" "$D" && mount -o remount,bind,noexec "$D" && "$SELF" -c 'ln -s "$D/${SELF##*/}" "$L/tty"; PATH=$L; tty; echo $?; "$L/tty"; echo $?'`
	stdout, stderr, st := runProgram(t, 30*time.Second, unshare, env, "unshare", "-c", "--keep-caps", "-m", "sh", "-c", script)
	if st.Code != 0 && strings.Contains(stderr, "unshare") || strings.Contains(stderr, "mount") {
		t.Skipf("no mount namespace for a user: %q, %d", stderr, st.Code)
	}
	want := "126\n126\n"
	line := self + ": line 1: " + links + "/tty: Permission denied\n"
	wantErr := line + line
	if stdout != want || stderr != wantErr {
		t.Errorf("got %q and %q, want %q and %q", stdout, stderr, want, wantErr)
	}
}

// findProgram returns the path of the program name in /usr/bin or /bin, or
// "".
func findProgram(name string) string {
	for _, dir := range []string{"/usr/bin", "/bin"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}
