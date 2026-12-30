//go:build unix && (!tinygo || linux)

package interp

import "testing"

// TestDocToChild checks that a child that gets a here-document or a
// here-string on a descriptor reads only what it reads, and leaves the rest
// for the shell, as with the pipe of bash (W48).
func TestDocToChild(t *testing.T) {
	check(t, []scriptTest{
		{name: "a child that does not read leaves the here-string", script: `{ x=$(seq 3); read q; echo "q=$q"; } <<< 5`,
			stdout: "q=5\n"},
		{name: "a child reads one line of a here-document", script: "{ sh -c 'read a; echo a=$a'; read b; echo b=$b; } <<EOF\n1\n2\nEOF",
			stdout: "a=1\nb=2\n"},
		{name: "a builtin reads before the child", script: "{ read a; sh -c 'read b; echo b=$b'; read c; echo \"a=$a c=$c\"; } <<EOF\n1\n2\n3\nEOF",
			stdout: "b=2\na=1 c=3\n"},
		{name: "a long here-document", script: "{ sh -c 'read a; echo a=$a'; wc -l | tr -d ' '; } <<EOF\n$(seq 3000)\nEOF",
			stdout: "a=1\n2999\n"},
		{name: "a job in a group with a here-document reads it", script: "{ sh -c 'read a; echo a=$a' & wait; read b; echo b=$b; } <<EOF\n3\n4\nEOF",
			stdout: "a=3\nb=4\n"},
	})
}

// TestFdVarRedirect checks the redirections with {name}, which give a new
// descriptor from 10 up and set the variable to it, as in bash.
func TestFdVarRedirect(t *testing.T) {
	check(t, []scriptTest{
		{name: "exec and close", script: `exec {v}>&1; echo $v; echo out >&$v; exec {v}>&-; { echo x >&$v; } 2>/dev/null || echo closed`,
			stdout: "10\nout\nclosed\n"},
		{name: "the descriptor stays open after a command", script: `: {w}>&1; echo $w; echo kept >&$w`,
			stdout: "10\nkept\n"},
		{name: "varredir_close closes it after the command", script: `shopt -s varredir_close; : {w}>&1; { echo $w >&$w; } 2>/dev/null || echo closed`,
			stdout: "closed\n"},
		{name: "an element of an array", script: `exec {a[1]}<&0; echo ${a[1]}; exec {a[1]}<&-; { echo x >&10; } 2>/dev/null || echo closed`,
			stdout: "10\nclosed\n"},
		{name: "a here-document and a here-string", script: "exec {d}<<EOF\ndoc\nEOF\nread line <&$d; echo $line $d; exec {h}<<<here; read line <&$h; echo $line $h",
			stdout: "doc 10\nhere 11\n"},
		{name: "move a descriptor", script: `f() { exec {fd0}<&0; exec {fd1}>&1; exec {in}<&$fd0-; exec {out}>&$fd1-; }; f; echo $fd0 $fd1 $in $out`,
			stdout: "10 11 12 10\n"},
		{name: "the redirection before exec", script: `{fd}</dev/null exec; echo fd=$fd`, stdout: "fd=10\n"},
		{name: "a word in braces with no operator", script: `echo {x} {x}y`, stdout: "{x} {x}y\n"},
		{name: "a readonly variable", script: `readonly r=42; exec {r}>&1; echo st=$? r=$r`,
			stdout: "st=1 r=42\n", stderr: "bash: line 1: r: readonly variable\nbash: line 1: r: cannot assign fd to variable\n"},
		{name: "close with an unset variable", script: `set -u; exec {u}>&-; echo st=$?`,
			stdout: "st=1\n", stderr: "bash: line 1: u: ambiguous redirect\n"},
		{name: "past the limit of open files", script: `ulimit -n 6; exec {v}</dev/null; echo ${v-unset}`,
			stdout: "unset\n", stderr: "bash: redirection error: cannot duplicate fd: Invalid argument\nbash: line 1: /dev/null: Invalid argument\n"},
		{name: "the text of a function", script: `f() { exec {v}>>/dev/null; }; type f | sed -n 4p`,
			stdout: "    exec {v}>> /dev/null\n"},
	})
}

// TestAsyncStdin checks when a job of & reads /dev/null, in a shell without
// job control. As in bash, a compound command with a redirection of the
// standard input, the last one that ran, or an input pipe to a compound
// command, keeps the standard input for the job.
func TestAsyncStdin(t *testing.T) {
	const job = `sh -c 'read a; echo "a=$a"' & wait`
	check(t, []scriptTest{
		{name: "a job reads /dev/null", script: job, stdin: "hi\n", stdout: "a=\n"},
		{name: "after a group with a here-string", script: "{ :; } <<<x; " + job, stdin: "hi\n", stdout: "a=hi\n"},
		{name: "in a loop with a here-string", script: "while :; do " + job + "; break; done <<<x", stdin: "hi\n", stdout: "a=x\n"},
		{name: "in a group with an input pipe", script: "echo y | { " + job + "; }", stdin: "hi\n", stdout: "a=y\n"},
		{name: "in a function with a here-string", script: "f() { " + job + "; }; f <<<z", stdin: "hi\n", stdout: "a=\n"},
		{name: "in a subshell after a group", script: "{ :; } <<<x; ( " + job + " )", stdin: "hi\n", stdout: "a=\n"},
		// bash clears stdin_redir before each command that it reads from
		// a script, and the redir test of bash hangs on a terminal without
		// that.
		{name: "after a loop with a here-string on an earlier line", script: "while :; do break; done <<<x\n" + job, stdin: "hi\n", stdout: "a=\n"},
	})
}

// TestJobsCompat checks jobs, wait, fg, bg and disown where they followed
// brush or had faults, against what bash 5.3 prints.
func TestJobsCompat(t *testing.T) {
	check(t, []scriptTest{
		{name: "wait -n finds a later job that ends first", script: `set -m; sleep 2 & { sleep 0.2; exit 12; } & wait -n; echo "n=$?"; jobs; kill %1`,
			stdout: "n=12\n[1]+  Running                    sleep 2 &\n"},
		{name: "wait -p with a readonly variable", script: `readonly WV; wait -p WV; echo "st=$?"`,
			stdout: "st=1\n", stderr: "bash: line 1: wait: WV: cannot unset: readonly variable\n"},
		{name: "fg and bg of a job started without job control", script: `sleep 1 & set -m; fg %1; echo "fg=$?"; bg; echo "bg=$?"; kill %1`,
			stdout: "fg=1\nbg=1\n",
			stderr: "bash: line 1: fg: job 1 started without job control\nbash: line 1: bg: job 1 started without job control\n"},
		{name: "operands with no %", script: `set -m; sleep 1 & disown @12; echo "d=$?"; wait x; echo "w=$?"; fg 1 >/dev/null; echo "f=$?"`,
			stdout: "d=1\nw=1\nf=0\n",
			stderr: "bash: line 1: disown: warning: @12: job specification requires leading `%'\nbash: line 1: disown: @12: no such job\n" +
				"bash: line 1: wait: `x': not a pid or valid job spec\nbash: line 1: fg: warning: 1: job specification requires leading `%'\n"},
		{name: "a job spec as a command runs fg", script: `set -m; sleep 0.2 & %1; echo "st=$?"`, stdout: "sleep 0.2\nst=0\n"},
		{name: "a command substitution lists the jobs with their marks", script: `set -m; sleep 1 & echo "$(jobs)"; echo "$(fg %1)"; kill %1`,
			stdout: "[1]+  Running                    sleep 1 &\n\n", stderr: "bash: line 1: fg: no current jobs\n"},
		{name: "a stopped program gives the status of its signal", script: `set -m; sh -c 'kill -STOP $$'; echo "st=$(kill -l $?)"; kill -9 %1`,
			stdout: "st=STOP\n"},
		{name: "a stopped job under a trap DEBUG has its own text", script: `set -m; trap 'x=1' DEBUG; sh -c 'kill -STOP $$'; jobs; kill -9 %1`,
			stdout: "[1]+  Stopped                    sh -c 'kill -STOP $$'\n"},
	})
}

// TestTrapCompat checks traps where they followed brush or had faults,
// against what bash 5.3 prints.
func TestTrapCompat(t *testing.T) {
	check(t, []scriptTest{
		// The number of SIGUSR1 is 10 on Linux and 30 on macOS.
		{name: "BASH_TRAPSIG", script: `trap '[ "$BASH_TRAPSIG" = "$(kill -l USR1)" ] && echo sig=USR1' USR1; kill -USR1 $$; trap 'echo "exit=$BASH_TRAPSIG"' EXIT; echo "out=${BASH_TRAPSIG-unset}"`,
			stdout: "sig=USR1\nout=unset\nexit=0\n"},
		{
			name: "a syntax error in a trap names the trap, and the trap of a signal counts its lines from 1",
			script: "trap 'echo \"usr1 $LINENO\"; echo )' USR1\nkill -USR1 $$\n" +
				"trap 'echo \"int $LINENO\"; echo )' INT\nkill -INT $$\ntrap - INT\n" +
				"trap 'echo \"err $LINENO\"; echo )' ERR\nfalse\ntrap - ERR\n" +
				"trap 'echo \"debug $LINENO\"; echo )' DEBUG\n:\ntrap - DEBUG\n" +
				"trap 'echo \"usr2 $LINENO\"' USR2\n\n\nkill -USR2 $$\n" +
				"trap 'echo \"exit $LINENO\"; echo )' EXIT\n",
			stdout: "usr2 1\n",
			stderr: "bash: trap: line 1: syntax error near unexpected token `)'\n" +
				"bash: trap: line 1: `echo \"usr1 $LINENO\"; echo )'\n" +
				"bash: interrupt trap: line 1: syntax error near unexpected token `)'\n" +
				"bash: interrupt trap: line 1: `echo \"int $LINENO\"; echo )'\n" +
				"bash: error trap: line 7: syntax error near unexpected token `)'\n" +
				"bash: error trap: line 7: `echo \"err $LINENO\"; echo )'\n" +
				"bash: debug trap: line 10: syntax error near unexpected token `)'\n" +
				"bash: debug trap: line 10: `echo \"debug $LINENO\"; echo )'\n" +
				"bash: debug trap: line 11: syntax error near unexpected token `)'\n" +
				"bash: debug trap: line 11: `echo \"debug $LINENO\"; echo )'\n" +
				"bash: exit trap: line 1: syntax error near unexpected token `)'\n" +
				"bash: exit trap: line 1: `echo \"exit $LINENO\"; echo )'\n",
		},
		{name: "trap -p -P", script: `trap -p -P; echo "st=$?"`, stdout: "st=2\n",
			stderr: "bash: line 1: trap: cannot specify both -p and -P\n"},
		{name: "return in a trap takes $? from before the trap", script: `f() { kill -USR1 $$; return 222; }; trap 'false; return' USR1; f; echo "f=$?"; g() { false; return; }; trap 'g; echo "g=$?"; return' USR1; f; echo "f=$?"`,
			stdout: "f=0\ng=1\nf=0\n"},
		{name: "the line of the trap ERR after a pipeline", script: "trap 'echo \"err $LINENO\"' ERR\n:\nfalse | false",
			stdout: "err 3\n", status: 1},
		{name: "the trap DEBUG at the start of a traced function", script: "f()\n{\n  :\n}\ndeclare -ft f\ntrap 'echo \"${FUNCNAME:-main} $LINENO\"' DEBUG\nf\ntrap - DEBUG",
			stdout: "main 7\nf 2\nf 3\nmain 8\n"},
		{name: "a script with no #! line keeps the signals that the shell ignores", script: "trap '' USR2; printf 'trap \"echo x\" USR2\\ntrap -p USR2\\n' > s; chmod +x s; ./s",
			stdout: "trap -- '' SIGUSR2\n"},
	})
}

// TestPipelineCompat checks set -e in the stages of a pipeline, time and
// TIMEFORMAT, coprocesses, command_not_found_handle, execfail and case,
// against what bash 5.3 prints.
func TestPipelineCompat(t *testing.T) {
	check(t, []scriptTest{
		{name: "set -e in a stage", script: `set -e; { false; echo no; } | cat; echo yes`, stdout: "yes\n"},
		{name: "set -e in a stage after a negated pipeline", script: `! true | true; echo p | { set -e; false; echo no; } | cat; echo yes`, stdout: "yes\n"},
		{name: "the trap ERR in a stage", script: `set -E; trap 'echo ERR >&2' ERR; true | false; false | { false; echo s; } | cat >/dev/null`,
			stderr: "ERR\nERR\n"},
		// A busy host takes some milliseconds, so N stands for each digit.
		{name: "TIMEFORMAT", script: `{ TIMEFORMAT='r=%0R %% %3lU'; time true; TIMEFORMAT=''; time true; } 2>&1 | while read -r x; do echo "${x//[0-9]/N}"; done`,
			stdout: "r=N % NmN.NNNs\n"},
		{name: "time after ! and time with --", script: `{ TIMEFORMAT=x; ! time true; echo "st=$?"; time -- true; time time true; } 2>&1 | while read -r x; do echo "${x/[0-9].[0-9][0-9]/N}"; done`,
			stdout: "x\nst=1\nreal N\nuser N\nsys N\nx\n"},
		{name: "the descriptors of a coprocess", script: `coproc cat; echo "${COPROC[@]}"; exec {x}<&${COPROC[0]}-; echo "${COPROC[@]}"; kill $COPROC_PID`,
			stdout: "63 60\n-1 60\n"},
		{name: "command_not_found_handle", script: `command_not_found_handle() { echo "handled $*"; return 3; }; nothere a b; echo "st=$?"`,
			stdout: "handled nothere a b\nst=3\n"},
		{name: "exec with execfail", script: `shopt -s execfail; exec /nonexistent/x; echo "after $?"`,
			stdout: "after 127\n", stderr: "bash: line 1: /nonexistent/x: No such file or directory\n"},
		{name: "case keeps $? until a clause runs", script: `(exit 5); case x in x) echo "case $?";; esac; (exit 6); case y in x) ;; esac; echo "none $?"`,
			stdout: "case 5\nnone 0\n"},
	})
}
