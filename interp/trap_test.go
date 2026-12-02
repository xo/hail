package interp

import (
	"io"
	"strings"
	"testing"
)

// TestTrapNotRerunInSubshell checks that a trap that runs does not run
// again in a subshell of its action, such as a stage of a pipeline in a
// function that the action calls. A build that ran it again started
// copies of the shell without end, and filled the memory of the host.
// This test checks the state of a subshell, and so fails without running
// away.
func TestTrapNotRerunInSubshell(t *testing.T) {
	sh := New(Config{Name: "bash", Stdout: io.Discard, Stderr: io.Discard, Dir: "/", Path: "/bin/hail"})
	sh.traps[trapDebug] = &trap{action: "handler"}
	sh.running = map[int]bool{trapDebug: true}
	if _, ok := sh.activeTrap(trapDebug); ok {
		t.Fatal("the trap DEBUG is active while it runs")
	}
	sub := sh.subshell()
	defer sub.close()
	if !sub.running[trapDebug] {
		t.Fatal("a subshell of a trap that runs does not know that it runs")
	}
	if t2 := sub.traps[trapDebug]; t2 != nil {
		t2.inherited = false
	}
	if _, ok := sub.activeTrap(trapDebug); ok {
		t.Error("a subshell of the action of DEBUG runs DEBUG again")
	}
	sh.running = nil
	sub2 := sh.subshell()
	defer sub2.close()
	if _, ok := sub2.activeTrap(trapDebug); ok {
		t.Error("a subshell runs an inherited trap DEBUG without set -T")
	}
}

// TestTrapHiddenInSubshellOfFunction checks that a subshell of a function
// keeps the traps that the function hides hidden.
func TestTrapHiddenInSubshellOfFunction(t *testing.T) {
	sh := New(Config{Name: "bash", Stdout: io.Discard, Stderr: io.Discard, Dir: "/", Path: "/bin/hail"})
	sh.traps[trapDebug] = &trap{action: "handler"}
	show := sh.hideTraps(false)
	defer show()
	sub := sh.subshell()
	defer sub.close()
	sub.traps[trapDebug].inherited = false
	if _, ok := sub.activeTrap(trapDebug); ok {
		t.Error("a subshell of a function runs the trap DEBUG that the function hides")
	}
}

// TestTraps runs scripts that use trap.
func TestTraps(t *testing.T) {
	check(t, []scriptTest{
		{
			name:   "debug handler with a pipeline in a function",
			script: "h() { echo x | cat; }\ntrap h DEBUG\necho one\necho two\n",
			stdout: "x\none\nx\ntwo\n",
		},
		{
			name:   "debug before each stage of a pipeline",
			script: "trap 'echo \"d: $BASH_COMMAND\"' DEBUG\ntrue | false\ntrap - DEBUG\n",
			stdout: "d: true\nd: false\nd: trap - DEBUG\n",
		},
		{
			name:   "debug not inherited by a function",
			script: "trap 'echo d' DEBUG\nf() { echo in; }\nf\ntrap - DEBUG\n",
			stdout: "d\nin\nd\n",
		},
		{
			name:   "debug inherited by a function with set -T",
			script: "set -T\ntrap 'echo d' DEBUG\nf() { echo in; }\nf\ntrap - DEBUG\n",
			stdout: "d\nd\nd\nin\nd\n",
		},
		{
			name:   "subshell does not run inherited debug",
			script: "trap 'echo d' DEBUG\n(echo sub)\ntrap - DEBUG\n",
			stdout: "sub\nd\n",
		},
		{
			name:   "exit trap",
			script: "trap 'echo \"bye $?\"' EXIT\nexit 3\n",
			stdout: "bye 3\n",
			status: 3,
		},
		{
			name:   "exit in exit trap",
			script: "trap 'exit 7' EXIT\necho body\n",
			stdout: "body\n",
			status: 7,
		},
		{
			name:   "err trap and conditions",
			script: "trap 'echo \"err $?\"' ERR\nfalse\nif false; then :; fi\nfalse || true\n! false\necho done\n",
			stdout: "err 1\ndone\n",
		},
		{
			name:   "return trap with functrace",
			script: "set -T\ntrap 'echo r' RETURN\nf() { :; }\nf\n",
			stdout: "r\n",
		},
		{
			// bash forks the subshell at the end of the pipeline from the
			// shell and checks its status, and then checks the status of
			// the pipeline.
			name:   "err trap twice for a subshell that ends a pipeline",
			script: "trap 'echo \"err $?\"' ERR\n: | ( exit 3 ); echo \"a $?\"\n( exit 3 ) | :; echo \"b $?\"\n: | { (exit 3); }; echo \"c $?\"\n! : | ( exit 3 ); echo \"d $?\"\n",
			stdout: "err 3\nerr 3\na 3\nb 0\nerr 3\nc 3\nd 0\n",
		},
		{
			name:   "set -e and a subshell that ends a pipeline",
			script: "trap 'echo \"exit $?\"' EXIT\nset -e\n: | ( exit 3 )\necho no\n",
			stdout: "exit 3\n",
			status: 3,
		},
		{
			// bash runs the trap ERR after a simple command only when it
			// was set as the command started.
			name:   "err trap not for the call that set it",
			script: "f() { trap 'echo err' ERR; return 3; }\nf\necho \"first $?\"\nf\necho \"second $?\"\n",
			stdout: "first 3\nerr\nsecond 3\n",
		},
		{
			name:   "return trap sees the status before return",
			script: "set -T\ntrap 'echo \"[$? ${FUNCNAME:-main}]\"' RETURN\nf() { false; return 4; }\ng() { echo; f; return 2; }\ng; echo \"g $?\"\n",
			stdout: "\n[1 f]\n[4 g]\ng 2\n",
		},
		{
			name:   "return trap of a file of . sees the status before return",
			script: "echo 'false; return 5' > f.sh\ntrap 'echo \"[$?]\"' RETURN\n. ./f.sh; echo \"s $?\"\n",
			stdout: "[1]\ns 5\n",
		},
		{
			name:   "trap -p",
			script: "trap 'echo \"a b\"' INT\ntrap -- '' TERM\ntrap -p\ntrap - INT\ntrap -p INT\n",
			stdout: "trap -- 'echo \"a b\"' SIGINT\ntrap -- '' SIGTERM\n",
		},
		{
			name:   "invalid signal",
			script: "trap 'x' INT BOGUS; echo $?\n",
			stdout: "1\n",
			stderr: "bash: line 1: trap: BOGUS: invalid signal specification\n",
		},
		{
			name:   "kill to the shell runs its trap",
			script: "trap 'echo got' USR1\nkill -USR1 $$\necho after\n",
			stdout: "got\nafter\n",
		},
		{
			name:   "kill -l",
			script: "kill -l 9 137 TERM\n",
			stdout: "KILL\nKILL\n15\n",
		},
	})
}

// TestTrapList checks the first line of trap -l.
func TestTrapList(t *testing.T) {
	got := run(t, t.TempDir(), "trap -l", "")
	first, _, _ := strings.Cut(got.stdout, "\n")
	if want := " 1) SIGHUP\t 2) SIGINT\t 3) SIGQUIT\t 4) SIGILL\t 5) SIGTRAP"; first != want {
		t.Errorf("trap -l = %q, want %q", first, want)
	}
}

// TestTrapListEnd checks the end of trap -l: bash ends each entry with a
// tab but the fifth of a row, and ends a short last row with its tab and a
// new line.
func TestTrapListEnd(t *testing.T) {
	got := run(t, t.TempDir(), "trap -l", "").stdout
	table := signalTable()
	last := table[len(table)-1].name
	want := last + "\t\n"
	if len(table)%5 == 0 {
		want = last + "\n"
	}
	if !strings.HasSuffix(got, want) || strings.HasSuffix(got, "\t\t\n") {
		t.Errorf("trap -l ends with %q, want %q", got[max(0, len(got)-20):], want)
	}
}

// TestAtPrompt checks that the shell acts at the prompt on a signal that
// bash acts on while readline waits, such as SIGWINCH, and leaves a signal
// such as SIGUSR1 in the queue for the next command, as bash 5.3 does.
func TestAtPrompt(t *testing.T) {
	var out strings.Builder
	sh := New(Config{Name: "bash", Stdout: &out, Stderr: io.Discard, Dir: "/", Path: "/bin/hail"})
	// Windows names no SIGWINCH for trap, and the shell still acts on
	// its number.
	winch := sigWINCH
	usr1, _ := signalNumber("USR1", false)
	sh.traps[winch] = &trap{action: "echo winch"}
	sh.traps[usr1] = &trap{action: "echo usr1"}
	woken := 0
	sh.SetPromptWaker(func() bool { woken++; return true })
	sh.pending.push(usr1)
	if sh.AtPrompt(io.Discard) || out.String() != "" {
		t.Fatalf("at the prompt the trap of SIGUSR1 ran and wrote %q", out.String())
	}
	if got := sh.pending.peek(); len(got) != 1 || got[0] != usr1 {
		t.Errorf("the queue holds %v after the prompt, want only SIGUSR1", got)
	}
	// Once a trap runs, the traps that wait run too, as in bash.
	sh.pending.push(winch)
	if woken != 2 {
		t.Errorf("the shell woke the editor %d times for two signals, want 2", woken)
	}
	if sh.AtPrompt(io.Discard) {
		t.Fatal("AtPrompt says that the shell must end")
	}
	if want := "winch\nusr1\n"; out.String() != want {
		t.Errorf("at the prompt the traps wrote %q, want %q", out.String(), want)
	}
	sh.traps[winch] = &trap{action: "exit 4"}
	sh.pending.push(winch)
	if !sh.AtPrompt(io.Discard) || sh.status != 4 {
		t.Errorf("a trap that runs exit at the prompt ends the shell with status %d, want it to end with 4", sh.status)
	}
	sh.SetPromptWaker(nil)
	sh.pending.push(usr1)
	if woken != 3 {
		t.Errorf("the shell woke the editor after SetPromptWaker(nil)")
	}
}

// TestExitTrapAsBash checks the trap EXIT as the tests of bats need it. set
// -e and set -u in a function run the trap before the functions return, as
// exit does, so that the trap sees them in FUNCNAME. A trap EXIT that the
// trap EXIT sets does not run, and a subshell of the trap runs its own.
func TestExitTrapAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "set -e in a function",
			script: "set -e\ntrap 'echo \"exit trap: FUNCNAME=(${FUNCNAME[*]-}) ${BASH_LINENO[*]}\"' EXIT\n" +
				"g() { false; }\nf() { g; }\nf\n",
			want: "exit trap: FUNCNAME=(g f main) 4 5 0\n",
		},
		{
			name:   "set -u in a function",
			script: "set -eu\ntrap 'echo \"exit trap: FUNCNAME=(${FUNCNAME[*]-})\"' EXIT\nf() { echo $nosuch; }\nf\n",
			want:   "./t.sh: line 3: nosuch: unbound variable\nexit trap: FUNCNAME=(f main)\n",
		},
		{
			// The trap sees the functions outside the innermost call with
			// redirections, which bash undoes, and no local variable.
			name: "set -e in a function that a redirected call runs",
			script: "set -e\ntrap 'echo \"trap (${FUNCNAME[*]-}) ${BASH_LINENO[*]} [${x-}]\"' EXIT\n" +
				"f() { local x=loc; g >/dev/null; }\ng() { h; }\nh() { false; }\nk() { f; }\nk\n",
			want: "trap (f k main) 6 7 0 []\n",
		},
		{
			// exec12.sub of the tests of bash.
			name: "set -e in a subshell with redirections",
			script: "set -e\nmain() { ( trap 'echo \"exit code: $(( $? != 0 ))\"' 0; \"$@\" >> /dev/null 2>&1 ); }\n" +
				"f() { ! :; }\nmain f\necho no\n",
			want: "exit code: 1\n",
		},
		{
			name:   "a trap set by the trap",
			script: "g() { echo \"g runs\"; exit 2; }; trap \"trap g EXIT; g\" EXIT; exit 1\n",
			want:   "g runs\n",
		},
		{
			name:   "a subshell of the trap",
			script: "trap \"(trap \\\"echo inner\\\" EXIT; :); echo out\" EXIT; exit 1\n",
			want:   "inner\nout\n",
		},
	})
}
