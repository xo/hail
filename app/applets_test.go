//go:build unix && (!tinygo || linux)

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// testApplets are the applets of the build that the tests run as hail. Each
// has the name of a known applet. cp is known and is not among them, as an
// applet that a build lacks.
var testApplets = map[string]*applet.Command{
	// echo prints its arguments, the short name and whether it runs under
	// its own name.
	"echo": {Name: "echo", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		fmt.Fprintf(inv.Stdout, "%s|%s|%t\n", strings.Join(inv.Args, " "), inv.ShortName(), inv.Direct)
		return applet.Exit(3)
	}},
	// hailprobe is the name of no program, so that no PATH finds one.
	"hailprobe": {Name: "hailprobe", Run: func(context.Context, *applet.Invocation) applet.Result {
		return applet.Exit(3)
	}},
	// yes ends by SIGTERM.
	"yes": {Name: "yes", Run: func(context.Context, *applet.Invocation) applet.Result {
		return applet.Killed(syscall.SIGTERM)
	}},
}

// testApplet returns the applet name of testApplets, or nil.
func testApplet(name string) *applet.Command {
	return testApplets[name]
}

// TestInstallLinks makes the links of the applets of the build in a folder,
// lists them and removes them.
func TestInstallLinks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := append(os.Environ(), asHail+"=1")
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		stdout, stderr, st := runProgram(t, 30*time.Second, self, env, append([]string{"hail"}, args...)...)
		if stderr != "" || st.Code != 0 {
			t.Fatalf("%q = %q, %d", args, stderr, st.Code)
		}
		return stdout
	}
	// entries returns the names in dir, one on each line.
	entries := func() string {
		t.Helper()
		files, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, f := range files {
			b.WriteString(f.Name() + "\n")
		}
		return b.String()
	}
	names := run("--list-applets")
	if !strings.Contains(names, "\ncat\n") {
		t.Skipf("the build holds the applets %q", names)
	}
	run("--install-links=" + dir)
	if got := entries(); got != names {
		t.Errorf("the links are %q, want %q", got, names)
	}
	// On OpenBSD, runProgram starts hail through a link of its own.
	want, err := filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	if target, err := filepath.EvalSymlinks(dir + "/cat"); err != nil || target != want {
		t.Errorf("cat leads to %q, %v, want %q", target, err, want)
	}
	run("--remove-links=" + dir)
	if got := entries(); got != "" {
		t.Errorf("the links %q stay", got)
	}
}

// TestLinkOptionsOfBash checks that hail under the name of another shell
// refuses the options of the links and of a manual, as bash does (D79, D130).
func TestLinkOptionsOfBash(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := append(os.Environ(), asHail+"=1")
	for _, name := range []string{"bash", "sh", "rbash"} {
		for _, option := range []string{"--list-applets", "--install-links=" + t.TempDir(), "--remove-links=" + t.TempDir(), "--manual=tmux"} {
			stdout, stderr, st := runProgram(t, 30*time.Second, self, env, name, option)
			if flag, _, _ := strings.Cut(option, "="); stdout != "" || !strings.Contains(stderr, flag) || !strings.Contains(stderr, "invalid option") || st.Code != 2 {
				t.Errorf("%s %s = %q, %q, %d", name, option, stdout, stderr, st.Code)
			}
		}
	}
}

// TestAppletLinks runs hail under the name of an applet, as a link does,
// and with --applet=NAME (D48).
func TestAppletLinks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	env := append(os.Environ(), asHail+"=1")
	tests := []struct {
		argv           []string
		stdout, stderr string
		code           int
		signal         syscall.Signal
	}{
		// The name of the link runs the applet, which gets every argument
		// and reads none as an option of hail.
		{argv: []string{"/usr/bin/echo", "-c", "exit 9"}, stdout: "/usr/bin/echo -c exit 9|echo|true\n", code: 3},
		{argv: []string{"echo", "--hail-starter", "x"}, stdout: "echo --hail-starter x|echo|true\n", code: 3},
		{argv: []string{"echo.exe", "a"}, stdout: "echo.exe a|echo.exe|true\n", code: 3},
		{argv: []string{"echo", "--applet=yes"}, stdout: "echo --applet=yes|echo|true\n", code: 3},
		// --applet=NAME runs NAME with the arguments after it, not under
		// its own name.
		{argv: []string{"hail", "--applet=echo", "-c", "x"}, stdout: "echo -c x|echo|false\n", code: 3},
		{argv: []string{"hail", "--applet=echo"}, stdout: "echo|echo|false\n", code: 3},
		// An applet that a signal ends ends hail with that signal.
		{argv: []string{"yes"}, code: -1, signal: syscall.SIGTERM},
		{argv: []string{"hail", "--applet=yes"}, code: -1, signal: syscall.SIGTERM},
		// A known name that the build lacks, and a name that is not an
		// applet, fail as bash fails for a command that it does not find,
		// and never start a shell.
		{argv: []string{"cp", "a", "b"}, stderr: "hail: cp: command not found\n", code: 127},
		{argv: []string{"hail", "--applet=cp"}, stderr: "hail: cp: command not found\n", code: 127},
		{argv: []string{"hail", "--applet=nope"}, stderr: "hail: nope: command not found\n", code: 127},
		{argv: []string{"hail", "--applet="}, stderr: "hail: : command not found\n", code: 127},
		{argv: []string{"hail", "--applet=sh"}, stderr: "hail: sh: command not found\n", code: 127},
		// The options of the links take a folder, and nothing after it.
		{argv: []string{"hail", "--install-links="}, stderr: "hail: --install-links=: option requires a folder\n", code: 2},
		{argv: []string{"hail", "--remove-links=x", "y"}, stderr: "hail: --remove-links=x: too many arguments\n", code: 2},
		{argv: []string{"echo", "--install-links=x"}, stdout: "echo --install-links=x|echo|true\n", code: 3},
		// The option of a manual takes a name, and nothing after it.
		{argv: []string{"hail", "--manual="}, stderr: "hail: --manual=: option requires a name\n", code: 2},
		{argv: []string{"hail", "--manual=tmux", "x"}, stderr: "hail: --manual=tmux: too many arguments\n", code: 2},
		{argv: []string{"hail", "--manual=nope"}, stderr: "hail: --manual=nope: this build has no such manual\n", code: 1},
		{argv: []string{"echo", "--manual=tmux"}, stdout: "echo --manual=tmux|echo|true\n", code: 3},
		// Other names start the shell, and --applet counts only as the
		// first argument.
		{argv: []string{"sh", "-c", "echo shell"}, stdout: "shell\n"},
		{argv: []string{"hail", "-c", "echo shell", "--applet=echo"}, stdout: "shell\n"},
	}
	for _, tt := range tests {
		stdout, stderr, st := runProgram(t, 30*time.Second, self, env, tt.argv...)
		var sig syscall.Signal
		if s, ok := st.Signal.(syscall.Signal); ok {
			sig = s
		}
		if stdout != tt.stdout || stderr != tt.stderr || st.Code != tt.code || sig != tt.signal {
			t.Errorf("%q = %q, %q, %d, %v, want %q, %q, %d, %v", tt.argv, stdout, stderr, st.Code, sig, tt.stdout, tt.stderr, tt.code, tt.signal)
		}
	}
}
