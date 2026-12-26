//go:build unix && (!tinygo || linux)

package interp

import "testing"

// TestStarter runs children that need a umask or a limit of their own, so
// that they start through a copy of hail, which is the test binary here
// (TestMain).
func TestStarter(t *testing.T) {
	// The numbers of umask differ between the shells: 0077, or 077 in the sh
	// of OpenBSD. The letters do not.
	check(t, []scriptTest{
		{name: "umask", script: `umask 077; sh -c 'umask -S'; (umask 027; sh -c 'umask -S'); sh -c 'umask -S'`, stdout: "u=rwx,g=,o=\nu=rwx,g=rx,o=\nu=rwx,g=,o=\n"},
		{name: "umask back", script: `umask 077; umask 022; sh -c 'umask -S'`, stdout: "u=rwx,g=rx,o=rx\n"},
		{name: "ulimit", script: `ulimit -n 100; sh -c 'ulimit -n'; (ulimit -n 90; sh -c 'ulimit -n')`, stdout: "100\n90\n"},
		{name: "files", script: `umask 077; sh -c 'echo out; echo err >&2' 2>&1; sh -c 'cat <&3' 3< <(echo three)`, stdout: "out\nerr\nthree\n"},
		{name: "script without #!", script: "umask 077; echo 'echo in script' >s; chmod +x s; ./s", stdout: "in script\n"},
		{name: "not found", script: "umask 077; ./nosuch; echo $?", stdout: "127\n", stderr: "bash: line 1: ./nosuch: No such file or directory\n"},
		{name: "status", script: "umask 077; sh -c 'exit 7'; echo $?", stdout: "7\n"},
		{name: "exec", script: "umask 077; exec sh -c 'umask -S'", stdout: "u=rwx,g=,o=\n"},
	})
}
