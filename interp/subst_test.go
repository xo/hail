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
			stderr: "bash: line 2: syntax error near unexpected token `)'\nbash: line 2: `x=$(if)'\n", status: 2},
		{name: "syntax error found as the shell reads", script: "echo a; echo $( if x; then echo b ); echo no", status: 2,
			stderr: "bash: line 1: syntax error near unexpected token `)'\nbash: line 1: `echo a; echo $( if x; then echo b ); echo no'\n"},
		{name: "syntax error names the token", script: "echo ${ if; }", status: 2,
			stderr: "bash: line 1: syntax error near unexpected token `;' while looking for matching `}'\nbash: line 1: `echo ${ if; }'\n"},
		{name: "syntax error after an alias", script: "shopt -s expand_aliases\nalias m='echo $( date )'\nm)", status: 2,
			stderr: "bash: line 3: syntax error near unexpected token `)'\nbash: line 3: `m)'\n"},
		{name: "syntax error in eval ends the shell", script: "eval 'echo $( if )'; echo no", status: 1,
			stderr: "bash: eval: line 1: syntax error near unexpected token `)'\nbash: eval: line 1: `echo $( if )'\n"},
		{name: "syntax error in backquotes", script: "x=`if`; echo \"[$x] $?\"", stdout: "[] 2\n",
			stderr: "bash: line 2: syntax error: unexpected end of file from `if' command on line 1\n"},
		{name: "in a here-document", script: "cat <<EOF\n$(echo body)\nEOF", stdout: "body\n"},
		{name: "in arithmetic", script: `echo $(( $(echo 2) * 3 ))`, stdout: "6\n"},
		{name: "in a parameter word", script: `echo ${u:-$(echo def)}`, stdout: "def\n"},
		{name: "xtrace", script: `set -x; x=$(echo a)`, stderr: "++ echo a\n+ x=a\n"},
		{name: "job holds the output", script: `x=$( (echo late) & ); echo "$x"`, stdout: "late\n"},
	})
}

// TestFunctionSubstitution runs the ${ command; } and ${| command; } of
// bash 5.3 (W42). Each answer is what bash 5.3 gives.
func TestFunctionSubstitution(t *testing.T) {
	check(t, []scriptTest{
		{name: "output", script: `echo "a${ echo b; }c"`, stdout: "abc\n"},
		{name: "new lines at the end", script: `x=${ printf "a\n\n"; }; echo "[$x]"`, stdout: "[a]\n"},
		{name: "REPLY keeps its new lines", script: `x=${| REPLY=$'a\n\n'; }; echo "[$x]"`, stdout: "[a\n\n]\n"},
		{name: "current shell", script: `x=1; y=${ x=2; echo $x; }; echo $x $y`, stdout: "2 2\n"},
		{name: "local", script: `x=1; y=${ local x=2; echo $x; }; echo $x $y`, stdout: "1 2\n"},
		{name: "REPLY is local", script: `REPLY=out; echo ${| REPLY=in; } $REPLY`, stdout: "in out\n"},
		{name: "output of ${|", script: `echo ${| echo out; REPLY=val; }`, stdout: "out\nval\n"},
		{name: "return", script: `x=${ echo a; return 3; echo b; }; echo "$x $?"`, stdout: "a 3\n"},
		{name: "return in a function", script: `f() { echo "${ return 2; }" $?; }; f; echo $?`, stdout: " 2\n0\n"},
		{name: "positional parameters", script: `set -- 1 2; x=${ shift; echo $#; }; echo $x $#`, stdout: "1 1\n"},
		{name: "errexit is off", script: `set -e; x=${ false; echo on; }; echo $x`, stdout: "on\n"},
		{name: "break", script: `for i in 1 2; do x=${ echo a; break; }; echo no; done; echo end`, stdout: "end\n"},
		{name: "exit", script: `x=${ exit 4; }; echo no`, status: 4},
		{name: "empty", script: `echo ${ }x`, stdout: "x\n"},
		{name: "brace in a word", script: `echo ${ echo a}b; }`, stdout: "a}b\n"},
		{name: "group command", script: `x=${ { echo g; }; }; echo $x`, stdout: "g\n"},
		{name: "standard error", script: `x=${ echo a >&2; }; echo "[$x]"`, stdout: "[]\n", stderr: "a\n"},
		{name: "external command", script: `x=${ sh -c 'echo ext'; echo in; }; echo $x`, stdout: "ext in\n"},
		{name: "nested", script: `echo ${ echo X${ echo n; }Y; } ${ echo "$(echo in)"; }`, stdout: "XnY in\n"},
		{name: "in arithmetic", script: `echo $(( ${ echo 24 + 18; }))`, stdout: "42\n"},
		{name: "POSIX mode aliases", script: "set -o posix\nalias e='echo X'\nx=\"${ e a\ne b; }\"\necho \"$x\"\nx=$(e c)\nunalias e\necho \"$x\"",
			stdout: "X a\nX b\nX c\n"},
		{name: "POSIX mode options", script: "shopt -q expand_aliases; echo $?; set -o posix; shopt -q expand_aliases inherit_errexit; echo $?; set +o posix; shopt -q expand_aliases; echo $?",
			stdout: "1\n0\n1\n"},
		{name: "let --", script: "let -- 1+1; echo $?; let --; echo $?", stdout: "0\n1\n",
			stderr: "bash: line 1: let: expression expected\n"},
		{name: "unterminated", script: "echo ${ echo a }", status: 2,
			stderr: "bash: line 2: unexpected EOF while looking for matching `}'\n"},
	})
}

func TestProcessSubstitution(t *testing.T) {
	names := scriptTest{name: "names", script: `echo <(:) <(:)`, stdout: "/dev/fd/63 /dev/fd/62\n"}
	switch {
	case runtime.GOOS == "windows":
		// Each process substitution is a temporary file (D12), whose path
		// has the form of Git Bash (D36).
		names.script = `set -- <(:) <(:); [[ $1 == /*/hail-procsubst.* && $2 == /*/hail-procsubst.* && $1 != "$2" ]] && echo two`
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
