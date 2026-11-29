package interp

import (
	"runtime"
	"testing"
)

func TestCommandSubstitution(t *testing.T) {
	check(t, []scriptTest{
		{name: "output", script: `echo "a$(echo b)c"`, stdout: "abc\n"},
		{name: "backquotes", script: "echo `echo b`", stdout: "b\n"},
		{name: "nested", script: `echo $(echo $(echo in))`, stdout: "in\n"},
		{name: "new lines at the end", script: `x=$(printf 'a\n\nb\n\n\n'); echo "[$x]"`, stdout: "[a\n\nb]\n"},
		{name: "field splitting", script: `set -- $(echo a b); echo $#; set -- "$(echo a b)"; echo $#`, stdout: "2\n1\n"},
		{name: "status of an assignment", script: `x=$(exit 3); echo $?; x=$(true); echo $?`, stdout: "3\n0\n"},
		{name: "status of an empty command", script: `$(exit 4); echo $?; $(false) >/dev/null; echo $?`, stdout: "4\n1\n"},
		{name: "status of a command", script: `echo $(exit 3) $?`, stdout: "3\n"},
		{name: "subshell state", script: `x=1; y=$(x=2; echo $x); echo $x $y`, stdout: "1 2\n"},
		{name: "exit", script: `x=$(echo a; exit 5; echo b); echo "$x $?"`, stdout: "a 5\n"},
		{name: "BASH_SUBSHELL", script: `echo $BASH_SUBSHELL $(echo $BASH_SUBSHELL $(echo $BASH_SUBSHELL))`, stdout: "0 1 2\n"},
		{name: "external command", script: `x=$(sh -c 'echo ext'); echo $x`, stdout: "ext\n"},
		{name: "read a file", script: `echo hi >f; x=$(<f); echo "$x $?"; x=$(< nosuch); echo "[$x] $?"`,
			stdout: "hi 0\n[] 1\n", stderr: "bash: line 1: nosuch: No such file or directory\n"},
		{name: "null bytes", script: `x=$(printf 'a\0b'); echo "$x"`, stdout: "ab\n",
			stderr: "bash: line 1: warning: command substitution: ignored null byte in input\n"},
		{name: "errexit is off", script: `set -e; x=$(false; echo on); echo $x`, stdout: "on\n"},
		{name: "inherit_errexit", script: `set -e; shopt -s inherit_errexit; x=$(false; echo on); echo no`, status: 1},
		{name: "errexit after an assignment", script: `set -e; x=$(false); echo no`, status: 1},
		{name: "break ends it", script: `for i in 1 2; do x=$(break; echo no); echo "[$x]"; done`, stdout: "[]\n[]\n"},
		{name: "syntax error ends the shell", script: "echo a\nx=$(if)\necho no", stdout: "a\n",
			stderr: "bash: line 3: syntax error: unexpected end of file from `if' command on line 2\n", status: 2},
		{name: "syntax error in backquotes", script: "x=`if`; echo \"[$x] $?\"", stdout: "[] 2\n",
			stderr: "bash: line 2: syntax error: unexpected end of file from `if' command on line 1\n"},
		{name: "in a here-document", script: "cat <<EOF\n$(echo body)\nEOF", stdout: "body\n"},
		{name: "in arithmetic", script: `echo $(( $(echo 2) * 3 ))`, stdout: "6\n"},
		{name: "in a parameter word", script: `echo ${u:-$(echo def)}`, stdout: "def\n"},
		{name: "xtrace", script: `set -x; x=$(echo a)`, stderr: "++ echo a\n+ x=a\n"},
		{name: "job holds the output", script: `x=$( (echo late) & ); echo "$x"`, stdout: "late\n"},
	})
}

func TestProcessSubstitution(t *testing.T) {
	names := scriptTest{name: "names", script: `echo <(:) <(:)`, stdout: "/dev/fd/63 /dev/fd/62\n"}
	switch {
	case runtime.GOOS == "windows":
		// Each process substitution is a temporary file (D12).
		names.script = `set -- <(:) <(:); [[ $1 == ?:\\*\\hail-procsubst.* && $2 == ?:\\*\\hail-procsubst.* && $1 != "$2" ]] && echo two`
		names.stdout = "two\n"
	case !devFdNamesAll():
		// /dev/fd names only the standard descriptors here, so each process
		// substitution is a named pipe in /tmp (TestProcSubstFifo).
		names.script = `set -- <(:) <(:); [[ $1 == /tmp/sh-np.* && $2 == /tmp/sh-np.* && $1 != "$2" ]] && echo two`
		names.stdout = "two\n"
	}
	check(t, []scriptTest{
		{name: "read", script: `cat <(echo hi)`, stdout: "hi\n"},
		names,
		{name: "redirection", script: `read x < <(echo in); echo $x`, stdout: "in\n"},
		{name: "write", script: `echo out > >(cat); wait $!`, stdout: "out\n"},
		{name: "builtin", script: `source <(echo v=1); echo $v`, stdout: "1\n"},
		{name: "two", script: `cat <(echo a) <(echo b)`, stdout: "a\nb\n"},
		{name: "subshell state", script: `x=1; cat <(x=2; echo $x); echo $x`, stdout: "2\n1\n"},
		{name: "descriptor closes after the command", script: `true <(:); echo x >&63`,
			stderr: "bash: line 1: 63: Bad file descriptor\n", status: 1},
		{name: "exec keeps the redirection", script: "exec 3< <(echo kept)\nread -u 3 x; echo $x", stdout: "kept\n"},
		{name: "traps are reset", script: `trap 'echo int' INT; cat <(trap -p INT); echo done`, stdout: "done\n"},
		{name: "break ends it", script: `for i in 1; do cat <(break; echo no); echo after; done`, stdout: "after\n"},
	})
}
