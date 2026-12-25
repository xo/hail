//go:build unix && (!tinygo || linux)

package app

import (
	"context"
	"fmt"
	"os"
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
