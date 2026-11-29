package interp

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// runRestricted runs script in a shell that starts restricted, as bash -r
// does after its startup files.
func runRestricted(t *testing.T, script string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	dir := t.TempDir()
	sh := New(Config{
		Name:       "bash",
		Env:        []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "BASH_FUNC_f%%=() { echo f; }"},
		Dir:        dir,
		Stdin:      strings.NewReader(""),
		Stdout:     &stdout,
		Stderr:     &stderr,
		Path:       "/bin/hail",
		Self:       self,
		Restricted: true,
	})
	sh.Restrict()
	status := sh.RunString(script)
	sh.close()
	return result{stdout: stdout.String(), stderr: stderr.String(), status: status}
}

// TestRestricted runs what a restricted shell refuses, and compares the
// output with what bash -r gives (D39).
func TestRestricted(t *testing.T) {
	tests := []struct {
		name, script, stdout, stderr string
	}{
		{"$- holds r", `echo "$-"`, "hrB\n", ""},
		{"restricted_shell is on and stays on", "shopt restricted_shell; shopt -u restricted_shell; echo $?; shopt restricted_shell",
			"restricted_shell    \ton\n0\nrestricted_shell    \ton\n", ""},
		{"the variables are readonly", "declare -p ENV BASH_ENV HISTFILE; PATH=/x; echo $?",
			"declare -r ENV\ndeclare -r BASH_ENV\ndeclare -r HISTFILE\n", "bash: line 1: PATH: readonly variable\n"},
		{"unset of PATH", "unset PATH; echo $?", "1\n", "bash: line 1: unset: PATH: cannot unset: readonly variable\n"},
		{"set +r", "set +r; echo $?", "1\n",
			"bash: line 1: set: +r: invalid option\nset: usage: set [-abefhkmnptuvxBCEHPT] [-o option-name] [--] [-] [arg ...]\n"},
		{"cd", "cd /; echo $?", "1\n", "bash: line 1: cd: restricted\n"},
		{"pushd", "pushd /; echo $?", "1\n", "bash: line 1: pushd: restricted\n"},
		{"history with a file", "history -w /tmp/x; echo $?", "1\n", "bash: line 1: history: /tmp/x: restricted\n"},
		{"enable of a builtin that is off", "enable -n echo; enable echo; echo $?", "1\n", "bash: line 1: enable: restricted\n"},
		{"enable -f", "enable -f x y; echo $?", "1\n", "bash: line 1: enable: restricted\n"},
		{"each redirection of output", "echo > /dev/null; echo >> /dev/null; echo &> /dev/null; echo >& /dev/null; : <> /dev/null; echo $?", "1\n",
			strings.Repeat("bash: line 1: /dev/null: restricted: cannot redirect output\n", 5)},
		{"a duplication and an input are allowed", "echo hi 2>&1 </dev/null; echo $?", "hi\n0\n", ""},
		{"/dev/tcp", "cat < /dev/tcp/127.0.0.1/1; echo $?", "1\n", "bash: line 1: /dev/tcp/127.0.0.1/1: restricted: cannot redirect output\n"},
		{"command -p", "command -p; echo $?; command -pv ls; echo $?", "0\n1\n", "bash: line 1: command: -p: restricted\n"},
		{"a name with a slash", "/bin/echo x; echo $?; command /bin/echo x; echo $?", "1\n1\n",
			"bash: line 1: /bin/echo: restricted: cannot specify `/' in command names\nbash: line 1: /bin/echo: restricted: cannot specify `/' in command names\n"},
		{"source of a path", ". ./x; echo $?; source -p . x; echo $?", "1\n1\n",
			"bash: line 1: .: ./x: restricted\nbash: line 1: source: x: restricted\n"},
		{"hash -p", "hash -p /bin/sh sh; echo $?; hash -p nosuchprog a; echo $?", "1\n1\n",
			"bash: line 1: hash: /bin/sh: restricted\nbash: line 1: hash: nosuchprog: not found\n"},
		{"BASH_CMDS", "BASH_CMDS[x]=/bin/sh; echo $?; BASH_CMDS[y]=nosuchprog; echo $?", "0\n0\n",
			"bash: line 1: /bin/sh: restricted\nbash: line 1: nosuchprog: not found\n"},
		{"exec of a command", "exec /bin/true; echo $?", "1\n", "bash: line 1: exec: restricted\n"},
		{"no function from the environment", "f; echo $?", "127\n", "bash: line 1: f: command not found\n"},
		{"a subshell stays restricted", "(cd /); echo $?", "1\n", "bash: line 1: cd: restricted\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runRestricted(t, tt.script)
			if r.stdout != tt.stdout || r.stderr != tt.stderr {
				t.Errorf("got %q, %q\nwant %q, %q", r.stdout, r.stderr, tt.stdout, tt.stderr)
			}
		})
	}
}

// TestSetRestricted checks that set -r turns the restrictions on at once,
// and that shopt restricted_shell stays off, as in bash.
func TestSetRestricted(t *testing.T) {
	r := run(t, t.TempDir(), "set -r; echo \"$-\"; shopt restricted_shell; cd /; declare -p ENV", "")
	want := "hrB\nrestricted_shell    \toff\ndeclare -r ENV\n"
	if r.stdout != want || r.stderr != "bash: line 1: cd: restricted\n" {
		t.Errorf("got %q, %q, want %q and the error of cd", r.stdout, r.stderr, want)
	}
}
