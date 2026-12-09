package main

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applets/cat"
)

// init adds the applet cat to testApplets, for the tests of this file.
func init() {
	testApplets["cat"] = cat.Cat
}

// devFdScript opens the names of /dev/fd with cat. It runs cat as an applet
// in the process of the shell, through a link on PATH to the test binary.
const devFdScript = `printf 'abc\n' > f
exec 7< f
cat /dev/fd/7 /dev/fd/7
read -r l <&7; echo "read=$l"
cat <(echo sub)
echo pipe | cat /dev/stdin
cat /dev/stdin <<< here
cat /dev/fd/9 2>/dev/null; echo "st=$?"
exec 8> o
echo w | cat > /dev/fd/8
cat o
cat /dev/fd/7 | { read -r x; echo "x=$x"; }
`

// devFdOut is what bash 5.3 prints for devFdScript with GNU cat. On Linux
// each open of /dev/fd/7 is a new open file with an offset of its own, so
// cat prints the file twice and the read of the shell starts at the start.
const devFdOut = `abc
abc
read=abc
sub
pipe
here
st=1
w
x=abc
`

// TestAppletDevFd checks that an applet in the process of the shell opens
// /dev/fd/N, /dev/stdin and the substitution <( ) as the descriptors of
// the command, as a program does, and not as the descriptors of hail
// (W124). Where bash 5.3 is on PATH, the test runs the script under bash
// too.
func TestAppletDevFd(t *testing.T) {
	self, dir := appletLinks(t, "cat")
	env := []string{"LC_ALL=C", "PATH=" + dir + ":/usr/bin:/bin", asHail + "=1", withApplets + "=1"}
	stdout, stderr, st := runProgram(t, 30*time.Second, self, env, "hail", "-c", devFdScript)
	if stdout != devFdOut || stderr != "" || st.Code != 0 {
		t.Errorf("hail printed %q and %q with status %d, want %q", stdout, stderr, st.Code, devFdOut)
	}
	bash := findBash53(t)
	if bash == "" {
		return
	}
	bout, berr, bst := runProgram(t, 30*time.Second, bash, env, "bash", "-c", devFdScript)
	if bout != devFdOut || berr != "" || bst.Code != 0 {
		t.Errorf("bash printed %q and %q with status %d, want %q", bout, berr, bst.Code, devFdOut)
	}
}

// TestSignalWhileWaiting sends SIGTERM to hail while it waits for a
// pipeline, a subshell, a command substitution and an applet in its
// process. hail runs its trap EXIT and ends by the signal at once, as bash
// does, and does not wait for the command to end (W124). Each sleep writes
// nothing to the output of hail, so that the test does not wait for it.
func TestSignalWhileWaiting(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	self, dir := appletLinks(t, "cat")
	env := []string{"LC_ALL=C", "PATH=" + dir + ":/usr/bin:/bin", asHail + "=1", withApplets + "=1"}
	for _, c := range []struct{ name, cmd string }{
		{"pipeline", "sleep 5 2>/dev/null | cat"},
		{"subshell", "(sleep 5 >/dev/null 2>&1)"},
		{"substitution", "x=$(sleep 5 2>/dev/null)"},
		{"nested", "x=$( (sleep 5 2>/dev/null) )"},
		{"applet", "exec 5< <(sleep 5 2>/dev/null); cat <&5"},
		{"applet in a subshell", "exec 5< <(sleep 5 2>/dev/null); (cat <&5)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			script := `trap 'echo exit-trap' EXIT
/bin/sh -c 'sleep 0.3; kill -TERM '$$ &
` + c.cmd + `
echo after
`
			start := time.Now()
			stdout, stderr, st := runProgram(t, 20*time.Second, self, env, "hail", "-c", script)
			if took := time.Since(start); took > 4*time.Second {
				t.Errorf("hail took %v to end, want less than 4s", took)
			}
			if stdout != "exit-trap\n" || st.Signal != syscall.SIGTERM {
				t.Errorf("hail = %q, %q, %+v, want \"exit-trap\\n\" and SIGTERM", stdout, stderr, st)
			}
		})
	}
}
