package interp

import (
	"strconv"
	"testing"
)

func TestJobs(t *testing.T) {
	check(t, []scriptTest{
		{name: "wait for every job", script: `echo a > a & echo b > b & wait; cat a b`, stdout: "a\nb\n"},
		{name: "status of a job", script: `(exit 5) & wait $!; echo $?`, stdout: "5\n"},
		{name: "status of &", script: `false & echo $?; wait`, stdout: "0\n"},
		{name: "wait twice", script: `(exit 5) & p=$!; wait $p; echo $?; wait $p; echo $?`, stdout: "5\n5\n"},
		{name: "wait for a job spec", script: `(exit 3) & (exit 4) & wait %1; echo $?; wait %2; echo $?`, stdout: "3\n4\n"},
		{name: "wait -n", script: `(exit 6) & wait -n; echo $?; wait -n; echo $?`, stdout: "6\n127\n"},
		{name: "wait -p", script: `(exit 2) & p=$!; wait -n -p v; echo $? $((v == p))`, stdout: "2 1\n"},
		{name: "wait for a stranger", script: `wait 1; echo $?`, stdout: "127\n",
			stderr: "bash: line 1: wait: pid 1 is not a child of this shell\n"},
		{name: "made-up process ID", script: `: & [ $! -ge ` + strconv.Itoa(pidBase) + ` ]; echo $?; wait`, stdout: "0\n"},
		{name: "BASHPID of a job", script: `p=$(echo $BASHPID) & echo $BASHPID >pid & wait $!; [ "$(cat pid)" = $! ]; echo $?`, stdout: "0\n"},
		{name: "standard input", script: `cat & wait`, stdin: "not read\n", stdout: ""},
		{name: "runs at the same time", script: `{ while [ ! -e go ]; do :; done; echo done; } & touch go; wait`, stdout: "done\n"},
		{name: "kill a program", script: `sleep 10 & kill $!; wait $!; echo $?`, stdout: "143\n"},
		{name: "kill a loop", script: `while :; do :; done & kill $!; wait $!; echo $?`, stdout: "143\n"},
		{name: "kill -0", script: `sleep 10 & kill -0 $!; echo $?; kill $!; wait`, stdout: "0\n"},
		{name: "kill a job spec", script: `sleep 10 & kill %1; wait %1; echo $?`, stdout: "143\n"},
		{name: "kill after the end", script: `: & p=$!; wait; kill $p; echo $?`, stdout: "1\n",
			stderr: "bash: line 1: kill: (" + strconv.Itoa(pidBase+1) + ") - No such process\n"},
		{name: "SIGINT does not reach a job", script: `{ sleep 0.2; echo ran; } & kill -INT $!; wait $!; echo $?`, stdout: "ran\n0\n"},
		{name: "function", script: `f() { echo "in f $1"; }; f x & wait`, stdout: "in f x\n"},
		{name: "exit in a job", script: `{ exit 3; echo no; } & wait $!; echo $?`, stdout: "3\n"},
		{name: "trap in a job", script: `{ trap 'echo bye' EXIT; } & wait`, stdout: "bye\n"},
		{name: "trapped signal stops wait", script: `trap 'echo got' USR1; { sleep 0.1; kill -USR1 $$; } & sleep 5 & p=$!; wait $p; kill -l $?; kill $p; wait`,
			stdout: "got\nUSR1\n"},
	})
}

// TestCoprocesses checks coprocesses. A coprocess that ended loses its
// variables when the shell reaps it (reapCoprocs). On a busy host that can
// happen before the next line of the script reads them. So each coprocess
// that the script reads from waits for a last line from the shell before
// it ends.
func TestCoprocesses(t *testing.T) {
	check(t, []scriptTest{
		{name: "both ways", script: "coproc { read l; echo \"got $l\"; read; }\necho hi >&${COPROC[1]}\nread r <&${COPROC[0]}; echo $r; echo >&${COPROC[1]}; wait",
			stdout: "got hi\n"},
		{name: "named", script: "coproc C { echo named; read; }\nread r <&${C[0]}; echo $r; [ $C_PID = $! ]; echo $?; echo >&${C[1]}; wait", stdout: "named\n0\n"},
		{name: "simple command", script: "coproc cat\necho line >&${COPROC[1]}\nread r <&${COPROC[0]}; echo $r\neval \"exec ${COPROC[1]}>&-\"; wait",
			stdout: "line\n"},
		{name: "status", script: "coproc { exit 4; }\necho $?; wait $!; echo $?", stdout: "0\n4\n"},
		{name: "bad name", script: "coproc 1x { :; }\necho $?", stdout: "1\n", stderr: "bash: line 1: `1x': not a valid identifier\n"},
		{name: "a subshell does not get the descriptors", script: "coproc { cat; }\n( echo x >&${COPROC[1]} ); echo $?\neval \"exec ${COPROC[1]}>&-\"; wait",
			stdout: "1\n", stderr: "bash: line 2: ${COPROC[1]}: Bad file descriptor\n"},
		{name: "a child does not get the descriptors", script: "coproc { cat >out; }\nsh -c 'echo x >&60' 2>/dev/null || echo failed\neval \"exec ${COPROC[1]}>&-\"; wait; wc -c <out | tr -d ' '",
			stdout: "failed\n0\n"},
		{name: "in a function", script: "f() { coproc { echo in f; read; }; }\nf; read r <&${COPROC[0]}; echo $r; echo >&${COPROC[1]}; wait", stdout: "in f\n"},
		{name: "wait unsets the variables", script: "coproc { :; }\nwait $!; echo \"[${COPROC[@]}] [$COPROC_PID]\"", stdout: "[] []\n"},
	})
}

func TestKeepDescriptorChanges(t *testing.T) {
	check(t, []scriptTest{
		{name: "exec in a function", script: `f() { exec 3>out; }; f; echo hi >&3; cat out`, stdout: "hi\n"},
		{name: "exec in a redirected group", script: `{ exec 4>out; } >/dev/null; echo hi >&4; cat out`, stdout: "hi\n"},
		{name: "the redirection is undone", script: `{ exec 5>a; } 5>b; echo x >&5`,
			stderr: "bash: line 1: 5: Bad file descriptor\n", status: 1},
	})
}
