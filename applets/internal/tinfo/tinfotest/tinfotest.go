// Package tinfotest is the harness of the tests of the applets that read
// terminfo, such as tput, infocmp and toe. It compares an applet with the
// program of ncurses 6.6 on this host, and runs an applet on a system without a
// database of terminals. Only tests import it.
package tinfotest

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// Answer is what a run of an applet or of its reference gave.
type Answer struct {
	Stdout, Stderr string
	Status         int
}

// String returns the answer for a message, with the start of a long output.
func (a Answer) String() string {
	return fmt.Sprintf("%.2000q, %.1000q, %d", a.Stdout, a.Stderr, a.Status)
}

// release is what tput -V of the reference writes first.
const release = "ncurses 6.6"

// Terminals holds the terminals that the tests compare. They cover padding,
// conditions, variables, extended capabilities, and terminals that print on
// paper.
func Terminals() []string {
	return []string{
		"alacritty", "ansi", "dumb", "hp2626", "kitty", "konsole-direct", "linux", "lpr", "putty-256color", "rxvt-256color",
		"screen-256color", "st-256color", "tmux-256color", "vt100", "vt220", "vt420", "wy60", "xterm", "xterm-256color", "xterm-direct",
	}
}

// Need skips the test when the programs on PATH are not those of ncurses 6.6,
// or when its database lacks one of the terminals. The programs of FreeBSD and
// NetBSD read a text file and not a folder of compiled entries, so they list
// other terminals in another order. The tests TestSystemSource compare hail
// with them.
func Need(t testing.TB, terminals ...string) {
	t.Helper()
	switch runtime.GOOS {
	case "freebsd", "netbsd":
		t.Skip("the database of this system is a text file")
	case "windows":
		t.Skip("the programs of Git for Windows read a database that hail does not read")
	}
	out, _, status := applettest.Reference(t, nil, "tput", "-V")
	if status != 0 || !strings.HasPrefix(string(out), release) {
		t.Skipf("tput on PATH is %q, and not %s", out, release)
	}
	for _, name := range terminals {
		if _, _, status := applettest.Reference(t, nil, "infocmp", name); status != 0 {
			t.Skipf("the database of this host lacks %s", name)
		}
	}
}

// Sample returns list, or a small part of it on Windows, where the start of
// each program of ncurses takes long.
func Sample(list []string) []string {
	const step = 7
	if runtime.GOOS != "windows" {
		return list
	}
	var some []string
	for i := 0; i < len(list); i += step {
		some = append(some, list[i])
	}
	return some
}

// Run runs the applet cmd with the database of this host. Its environment is
// env.
func Run(cmd *applet.Command, env []string, stdin string, args ...string) Answer {
	return run(vfs.OS(), cmd, env, stdin, args)
}

// RunBare runs the applet cmd on a system that has no database of terminals.
func RunBare(cmd *applet.Command, env []string, stdin string, args ...string) Answer {
	return run(vfs.NewMem(), cmd, env, stdin, args)
}

// maxTime is the longest that a run can take.
const maxTime = time.Minute

// run runs cmd on the files of ns.
func run(ns vfs.Namespace, cmd *applet.Command, env []string, stdin string, args []string) Answer {
	ctx, cancel := context.WithTimeout(context.Background(), maxTime)
	defer cancel()
	var stdout, stderr bytes.Buffer
	res := cmd.Run(ctx, &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: ns, Dir: "/", Env: applet.Environ(env),
	})
	return Answer{stdout.String(), stderr.String(), res.Status}
}

// Reference runs the program name of ncurses with the environment env. The
// variables of the test itself do not reach it.
func Reference(t testing.TB, name string, env []string, stdin string, args ...string) Answer {
	t.Helper()
	argv := append(append([]string{"env", "-i"}, env...), name)
	stdout, stderr, status := applettest.Reference(t, []byte(stdin), append(argv, args...)...)
	return Answer{string(stdout), stderr, status}
}

// Compare runs the applet cmd and its reference with the same arguments, and
// reports each difference. It reports whether they agree.
func Compare(t testing.TB, cmd *applet.Command, env []string, stdin string, args ...string) bool {
	t.Helper()
	got, want := Run(cmd, env, stdin, args...), Reference(t, cmd.Name, env, stdin, args...)
	got.Stderr, want.Stderr = cutUsage(got.Stderr, "Try '"), cutUsage(want.Stderr, "Usage: ")
	if got == want {
		return true
	}
	t.Errorf("%s %q with %q and the input %.200q:\n got %s\nwant %s", cmd.Name, args, env, stdin, got, want)
	return false
}

// cutUsage returns the messages s without the usage, which starts with start.
// hail has its own words there, and only the messages before it count.
func cutUsage(s, start string) string {
	if i := strings.Index(s, start); i >= 0 {
		return s[:i] + "USAGE"
	}
	return s
}
