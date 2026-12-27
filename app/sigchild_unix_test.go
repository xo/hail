//go:build unix && (!tinygo || linux)

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/proc"
)

// signalTries is how often a test runs a program that sends hail a signal and
// then ends. On a busy host, hail sees such a signal too late in about 1 run in
// 1000 (W323).
const signalTries = 3

// TestChildOfSubshellTrap checks the action of a signal in a program that a
// subshell starts, when the shell at the top ignores the signal and the
// subshell sets its trap again. The program does not ignore the signal, as
// in bash 5.3, and a copy of the shell that the program sends the signal to
// ends. The subshell runs in the process of hail (D44), which ignores the
// signal, and the program got that action. A copy of hail built by TinyGo
// then took the signal as ignored at its start, and lived. A copy built by
// Go can see this only for SIGHUP and SIGINT. These are the cases 8077 of
// sigterm7-p.tst and 7077 of sighup6-p.tst of the yash tests. The last two
// start an interactive shell with the signal ignored. The test compares
// with bash when bash 5.3 is on the path.
func TestChildOfSubshellTrap(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	bash := findBash53(t)
	// A pipe of the BSDs answers TIOCGPGRP with the group 0. bash -i then takes
	// its standard error for a terminal that another group holds, and stops its
	// own group, which is that of the test.
	bsd := runtime.GOOS == "freebsd" || runtime.GOOS == "netbsd" || runtime.GOOS == "openbsd"
	// The number of SIGUSR1 differs between systems, as on Linux and on
	// macOS.
	term := fmt.Sprintf("status %d\n", 128+int(syscall.SIGTERM))
	usr1 := fmt.Sprintf("status %d\n", 128+int(syscall.SIGUSR1))
	tests := []struct {
		sig, inner, opt, want string
	}{
		{"TERM", "trap - TERM", "+i", term},
		{"TERM", "trap 'echo trapped' TERM", "+i", term},
		{"USR1", "trap - USR1", "-i", usr1},
		{"USR1", "trap 'echo trapped' USR1", "-i", usr1},
	}
	for _, test := range tests {
		t.Run(test.opt+" "+test.inner, func(t *testing.T) {
			script := "trap '' " + test.sig + "\n(\n" + test.inner + "\n" +
				`"$BASH" -c '"$BASH" -c "kill -s ` + test.sig + ` \$PPID"; echo not printed'` + "\n" +
				"echo \"status $?\"\n)\n"
			// sh starts the shell with the signal ignored, for -i.
			start := "exec \"$0\" " + test.opt + " -c \"$1\""
			if test.opt == "-i" {
				start = "trap '' " + test.sig + "; " + start
			}
			home := t.TempDir()
			env := []string{
				"HOME=" + home, "PATH=" + os.Getenv("PATH"),
				"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), asHail + "=1",
			}
			for _, sh := range []string{bash, self} {
				if sh == "" || sh == bash && test.opt == "-i" && bsd {
					continue
				}
				var stdout, stderr string
				var st proc.Status
				for range signalTries {
					stdout, stderr, st = runProgram(t, 30*time.Second, "/bin/sh", env, "sh", "-c", start, sh, script)
					if stdout == test.want && st.Code == 0 {
						break
					}
				}
				if stdout != test.want || st.Code != 0 {
					t.Errorf("%s = %q, %q, %+v, want %q", filepath.Base(sh), stdout, stderr, st, test.want)
				}
			}
		})
	}
}
