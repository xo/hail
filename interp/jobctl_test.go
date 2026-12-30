//go:build unix && (!tinygo || linux)

package interp

import (
	"bytes"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

// TestJobBuiltins checks jobs, fg, bg, disown and suspend in a shell
// without a terminal, as the YAML cases run them.
func TestJobBuiltins(t *testing.T) {
	// The timeout of FreeBSD starts a program with SIGTSTP ignored, and then no
	// child stops. Go keeps no record of that. A child of a process that
	// handles the signal has the default action again.
	stops := make(chan os.Signal, 1)
	signal.Notify(stops, syscall.SIGTSTP)
	t.Cleanup(func() { signal.Stop(stops) })
	check(t, []scriptTest{
		{name: "jobs lists a job that runs", script: `sleep 1 & jobs; kill %1; wait`,
			stdout: "[1]+  Running                    sleep 1 &\n"},
		{name: "jobs lists a pipeline and a subshell on one line each", script: `sleep 1 | cat & { sleep 1; :; } & jobs; kill %1 %2; wait`,
			stdout: "[1]-  Running                    sleep 1 | cat &\n[2]+  Running                    { sleep 1; :; } &\n"},
		{name: "jobs -p and -x", script: `sleep 1 & [ "$(jobs -p)" = $! ] && jobs -x echo %1 | grep -qx $! && echo same; kill %1; wait`,
			stdout: "same\n"},
		{name: "a job that ended is listed once", script: `(exit 3) & wait $!; jobs; (exit 4) & sleep 0.1; jobs; jobs`,
			stdout: "[1]+  Exit 4                     ( exit 4 )\n"},
		{name: "job specs by text", script: `sleep 1 & sh -c 'sleep 1' & jobs %sl; jobs %?-c; jobs %s; echo $?; kill %1 %2; wait`,
			stdout: "[1]-  Running                    sleep 1 &\n[2]+  Running                    sh -c 'sleep 1' &\n1\n",
			stderr: "bash: line 1: jobs: s: ambiguous job spec\nbash: line 1: jobs: %s: no such job\n"},
		{name: "a job that does not exist", script: `jobs %9; echo $?; disown %9; echo $?; wait %9; echo $?`,
			stdout: "1\n1\n127\n",
			stderr: "bash: line 1: jobs: %9: no such job\nbash: line 1: disown: %9: no such job\nbash: line 1: wait: %9: no such job\n"},
		{name: "disown takes a job out of the table", script: `sleep 1 & disown; jobs; wait; echo $?; kill $!; wait`,
			stdout: "0\n"},
		{name: "disown -h keeps the job", script: `sleep 1 & disown -h %1; jobs; kill %1; wait`,
			stdout: "[1]+  Running                    sleep 1 &\n"},
		{name: "fg and bg need job control", script: `fg; echo $?; bg -Z; echo $?; disown -Z; echo $?`,
			stdout: "1\n1\n2\n",
			stderr: "bash: line 1: fg: no job control\nbash: line 1: bg: no job control\nbash: line 1: disown: -Z: invalid option\ndisown: usage: disown [-h] [-ar] [jobspec ... | pid ...]\n"},
		{name: "fg with job control and no job", script: `set -m; fg; echo $?; bg %5; echo $?`,
			stdout: "1\n1\n",
			stderr: "bash: line 1: fg: current: no such job\nbash: line 1: bg: %5: no such job\n"},
		{name: "suspend without job control", script: `suspend; echo $?`, stdout: "1\n",
			stderr: "bash: line 1: suspend: cannot suspend: no job control\n"},
		{name: "suspend with an operand abandons the line", script: "suspend x; echo same\necho next $?", stdout: "next 2\n",
			stderr: "bash: line 1: suspend: too many arguments\n"},
		{name: "compgen -j", script: `sleep 1 & sh -c 'sleep 1' & compgen -j; compgen -A running s; kill %1 %2; wait`,
			stdout: "sh\nsleep\nsh\nsleep\n"},
		{name: "kill -l EXIT", script: `kill -l EXIT`, stdout: "0\n"},
		{name: "a stopped job with set -m", script: `set -m; sh -c 'kill -STOP $$; echo resumed'; echo "st=$(kill -l $?)"; jobs; fg >/dev/null; echo "fg=$?"`,
			stdout: "st=STOP\n[1]+  Stopped                    sh -c 'kill -STOP $$; echo resumed'\nresumed\nfg=0\n"},
		// The last wait warns that the job stopped, or says nothing when
		// the shell saw it die first, in bash too.
		{name: "wait returns when a job stops", script: `set -m; sh -c 'kill -STOP $$; echo resumed' & wait %1; echo "w=$(kill -l $?)"; jobs -s | wc -l | tr -d ' '; exec 2>/dev/null; kill -9 %1; wait`,
			stdout: "w=STOP\n1\n"},
		// jobs.tests of bash lists the job at once, as bg would.
		{name: "kill -s CONT makes a stopped job run in the background", script: `set -m; sh -c 'kill -STOP $$; sleep 2' & wait %1; kill -s CONT %1; jobs; { kill -9 %1; wait; } 2>/dev/null; echo end`,
			stdout: "[1]+  Running                    sh -c 'kill -STOP $$; sleep 2' &\nend\n"},
		// The shell must see each stop of a job that stops again at once
		// (W249). A shell that misses one waits without end.
		{name: "fg sees each stop of a job", script: `set -m; sh -c 'i=0; while [ $i -lt 500 ]; do i=$((i + 1)); kill -STOP $$; done' & wait %1; n=1; while fg >/dev/null; st=$?; [ $st -gt 128 ]; do n=$((n + 1)); done; echo "$n $st"`,
			stdout: "500 0\n"},
		// A test has no keeper, so kill sends SIGCONT to the program itself.
		{name: "kill -s CONT ends one stop of a job", script: `set -m; sh -c 'i=0; while [ $i -lt 500 ]; do i=$((i + 1)); kill -STOP $$; done' & wait %1; n=1; while kill -s CONT %1; wait %1; st=$?; [ $st -gt 128 ]; do n=$((n + 1)); done; echo "$n $st"`,
			stdout: "500 0\n"},
		{name: "SIGTSTP ends a loop, and SIGSTOP does not", script: `set -m; for i in 1 2; do sh -c 'kill -STOP $$'; echo $i; done; for i in 1 2; do sh -c 'kill -TSTP $$'; echo $i; done; echo end; kill -9 %1 %2 %3`,
			stdout: "1\n2\nend\n"},
		{name: "a subshell lists the jobs of its parent", script: `sleep 1 & jobs | wc -l | tr -d ' '; kill %1; wait`, stdout: "1\n"},
	})
}

// TestWaitAll checks wait with no operand, as wait_for_background_pids of
// bash 5.3 does it.
func TestWaitAll(t *testing.T) {
	check(t, []scriptTest{
		{name: "a job that a signal kills while wait waits is reported", script: `sleep 5 & p=$!; (sleep 0.2; kill -9 $p) & wait; echo end`,
			stdout: "end\n", stderr: "bash: line 1: 4194305 Killed                     sleep 5\n"},
		{name: "a job that a signal killed before wait is not reported", script: `sleep 5 & p=$!; kill -9 $p; sleep 0.2; sleep 0.1 & wait; echo end`,
			stdout: "end\n"},
		{name: "a killed job is reported once", script: `sleep 5 & kill -9 $!; wait $!; echo $?; wait $!; echo $?; sleep 5 & kill -9 $!; sleep 0.2; jobs; wait $!; echo $?`,
			stdout: "137\n137\n[1]+  Killed                     sleep 5\n137\n",
			stderr: "bash: line 1: 4194305 Killed                     sleep 5\n"},
		{name: "the jobs that ended are forgotten", script: `(exit 3) & p=$!; (exit 4) & wait $!; sleep 0.1; wait; wait $p; echo $?; wait $!; echo $?`,
			stdout: "127\n127\n",
			stderr: "bash: line 1: wait: pid 4194305 is not a child of this shell\nbash: line 1: wait: pid 4194306 is not a child of this shell\n"},
		{name: "the job of $! that ended before is kept", script: `(exit 4) & sleep 0.2; wait; jobs; wait $!; echo $?`,
			stdout: "[1]+  Exit 4                     ( exit 4 )\n4\n"},
		{name: "a stopped job is warned about on each pass", script: `set -m; sh -c 'kill -STOP $$' & sleep 0.2; sleep 0.2 & sleep 0.4 & wait -f; echo $?; kill -9 %1`,
			stdout: "0\n",
			stderr: "bash: line 1: wait: warning: job 1[4194305] stopped\nbash: line 1: wait: warning: job 1[4194305] stopped\nbash: line 1: wait: warning: job 1[4194305] stopped\n"},
		{name: "a coprocess that ended loses its variables", script: `coproc C { sleep 0.1; }; sleep 0.3; wait; echo "${C_PID-unset} ${C[@]-unset}"`,
			stdout: "unset unset\n"},
	})
}

// TestNotifyAtLine checks that a shell that is not interactive reports a job
// of & that a signal killed as it reads the next line, as bash does, and
// then forgets it. Each kill shares a line with a loop that waits for the end
// of the job, so that the job is dead when the shell reads the next line.
func TestNotifyAtLine(t *testing.T) {
	// gone waits until the job is dead. A job starts through a copy of hail
	// on some systems, and the kill reaches it only after that.
	const gone = `for ((i = 0; i < 1000; i++)); do kill -0 $! 2>/dev/null || break; sleep 0.01; done`
	check(t, []scriptTest{
		{name: "wait gets the status of a reported job", script: "sleep 5 &\nkill -9 $!; " + gone + "\necho end\nwait $!; echo $?",
			stdout: "end\n137\n", stderr: "bash: line 3: 4194305 Killed                     sleep 5\n"},
		{name: "the same line does not", script: "sleep 5 &\nkill -9 $!; " + gone + "; echo same\necho next",
			stdout: "same\nnext\n", stderr: "bash: line 3: 4194305 Killed                     sleep 5\n"},
		{name: "the job leaves the table", script: "set -m\nsleep 5 &\nkill -9 %1; " + gone + "\njobs\nsleep 0.1 &\njobs",
			stdout: "[1]+  Running                    sleep 0.1 &\n", stderr: "bash: line 4: 4194305 Killed                     sleep 5\n"},
		{name: "SIGTERM and a job that exits are not reported", script: "sleep 5 &\nkill $!\n(exit 3) &\nsleep 0.2\necho end",
			stdout: "end\n"},
		// The tests run a script as bash reads a file, up to a line past
		// its end. bash does not report there for -c.
		{name: "the end of a script reports", script: "sleep 5 &\nkill -9 $!; " + gone,
			stderr: "bash: line 3: 4194305 Killed                     sleep 5\n"},
	})
}

// TestCoprocReap checks when a coprocess that ended loses its variables. bash
// unsets them only at certain points (reapCoprocs). The coprocess ends while
// read waits for the end of the process substitution, and read is not one
// of the points.
func TestCoprocReap(t *testing.T) {
	const start = `exec 3< <(sleep 0.3); coproc C { sleep 0.1; }; read -u 3; `
	check(t, []scriptTest{
		{name: "a builtin keeps them", script: start + `echo "${C_PID:+set}"; :; { :; }; echo "${C_PID:+set}"`,
			stdout: "set\nset\n"},
		{name: "a program unsets them", script: start + `sh -c :; echo "[${C_PID-}] [${C[@]-}]"`,
			stdout: "[] []\n"},
		{name: "a loop unsets them after each pass", script: start + `for i in 1 2; do echo "$i ${C_PID:+set}"; done`,
			stdout: "1 set\n2 \n"},
		{name: "the arithmetic for unsets them before each pass", script: start + `for ((i = 0; i < 1; i++)); do echo "[${C_PID:+set}]"; done`,
			stdout: "[]\n"},
		{name: "a command substitution unsets them before it starts", script: start + `echo "[$(echo "${C_PID:+set}")]"`,
			stdout: "[]\n"},
		{name: "a subshell and a pipeline see them, and unset them after", script: start + `( echo "${C_PID:+set}" ); echo "[${C_PID:+set}]"`,
			stdout: "set\n[]\n"},
		{name: "a stage of a pipeline sees them", script: start + `echo "${C_PID:+set}" | cat; echo "[${C_PID:+set}]"`,
			stdout: "set\n[]\n"},
		{name: "a pipeline of lastpipe keeps them", script: start + `shopt -s lastpipe; echo | read x; echo "${C_PID:+set}"`,
			stdout: "set\n"},
		{name: "a new line unsets them", script: start + "echo \"${C_PID:+set}\"\necho \"[${C_PID:+set}]\"",
			stdout: "set\n[]\n"},
		{name: "the end of a command substitution keeps them", script: `coproc C { sleep 0.1; }; x=$(sleep 0.3); echo "${C_PID:+set}"`,
			stdout: "set\n"},
		{name: "a job of & unsets them after it starts", script: start + `{ echo "${C_PID:+set}"; } & wait $!; echo "[${C_PID:+set}]"`,
			stdout: "set\n[]\n"},
	})
}

// TestWaitNextOrder runs two jobs that end at once many times, and expects
// wait -n to find them in the order that they started nearly always, as
// bash does.
func TestWaitNextOrder(t *testing.T) {
	wrong := 0
	for range 100 {
		got := run(t, t.TempDir(), `(exit 0) & (exit 5) & wait -n; echo $?; wait -n; echo $?`, "")
		if got.stdout != "0\n5\n" {
			wrong++
		}
	}
	// bash itself finds the second job first about once in thirty runs.
	if wrong > 5 {
		t.Errorf("wait -n found the second job first in %d of 100 runs", wrong)
	}
}

// TestSubshellSignals checks signals that kill sends to the processes of a
// shell that run in hail.
func TestSubshellSignals(t *testing.T) {
	check(t, []scriptTest{
		{name: "a subshell keeps the signals that its parent ignores", script: `trap '' USR1; ( kill -USR1 $BASHPID; echo alive ); echo $?`,
			stdout: "alive\n0\n"},
		{name: "a subshell resets a trap that it inherits", script: `trap 'echo T' USR1; ( kill -USR1 $BASHPID; echo alive ); kill -l $?`,
			stdout: "USR1\n"},
		{name: "a job runs its own trap for a signal that kill sends", script: `{ trap 'echo got; exit 7' USR1; while :; do sleep 0.05; done; } & sleep 0.2; kill -USR1 $!; wait $!; echo $?`,
			stdout: "got\n7\n"},
		{name: "a job of a pipeline gets kill %n in each stage", script: `sleep 3 | sleep 3 & kill %1; wait %1; echo $?`,
			stdout: "143\n"},
		// A child that ended before the trap of SIGCHLD was set does not
		// run it, and one that ends after does, at once.
		{name: "a trap of SIGCHLD runs only for a child that ends after it", script: `for i in {1..50}; do sh -c :; trap 'echo c' CHLD; trap - CHLD; done; echo end; trap 'echo c' CHLD; sh -c :; trap - CHLD; echo after`,
			stdout: "end\nc\nafter\n"},
		// The trap runs after the builtin that wrote, which prints its
		// error first, as in bash 5.3.
		{name: "a trap on SIGPIPE runs for a failed write", script: `{ trap 'echo t >&2' PIPE; sleep 0.1; echo x; echo "w=$?" >&2; } | true`,
			stderr: "bash: line 1: echo: write error: Broken pipe\nt\nw=1\n"},
	})
}

// TestHandleSignals runs a shell that receives the signals of other
// processes, as hail does, in the test process itself. Each signal comes
// from a child that the script starts.
func TestHandleSignals(t *testing.T) {
	var stdout, stderr bytes.Buffer
	dir := t.TempDir()
	sh := New(Config{
		Name: "bash", Env: []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}, Dir: dir,
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Umask: 0o022,
	})
	sh.HandleSignals()
	defer sh.fam.hub.stop()
	script := `trap 'echo usr1' USR1; trap 'echo usr2' USR2
sh -c 'kill -USR2 $PPID; kill -USR1 $PPID; kill -USR1 $PPID; echo child'
trap 'echo chld' CHLD; sh -c :; trap - CHLD
sleep 5 & sh -c 'sleep 0.2; kill -USR1 $PPID' & wait %1; echo "wait=$(kill -l $?)"; kill %1
trap - USR1 USR2
echo end`
	status := sh.RunString(script)
	want := "child\nusr1\nusr2\nchld\nusr1\nwait=USR1\nend\n"
	if status != 0 || stdout.String() != want {
		t.Errorf("status %d, stdout %q, stderr %q, want status 0 and stdout %q", status, stdout.String(), stderr.String(), want)
	}
}
