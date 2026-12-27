package interp

// The tests of this file check behavior that changes of brush after its
// pinned release, and patches of bash after 5.3.0, brought to light. Each
// want holds the answer of a bash to the same script, and each test says
// which one.

import "testing"

// TestDirStackIndexAsBash checks which index of several counts, and when
// dirs, pushd and popd look for it in the stack. bash 5.3.0 gave the
// answers. brush added cases for the indexes of dirs after its release 0.5.0.
func TestDirStackIndexAsBash(t *testing.T) {
	const unix = "the script names the directories of Unix"
	checkScripts(t, []scriptFileTest{
		{
			name: "dirs reads every word first, and takes the last index",
			script: "cd /; pushd -n /usr >/dev/null; pushd -n /tmp >/dev/null\n" +
				"dirs +9 +1; echo $?\ndirs +1 -9; echo $?\ndirs +9 x; echo $?\ndirs +9 -c; echo $?; dirs\ndirs +9; echo $?\n",
			want: "/tmp\n0\n./t.sh: line 3: dirs: 9: directory stack index out of range\n1\n" +
				"./t.sh: line 4: dirs: x: invalid option\ndirs: usage: dirs [-clpv] [+N] [-N]\n2\n0\n/\n" +
				"./t.sh: line 6: dirs: directory stack empty\n1\n",
			windows: unix,
		},
		{
			name: "popd reads every word first, and pushd stops at the first bad index",
			script: "cd /; pushd -n /usr >/dev/null; pushd -n /tmp >/dev/null\n" +
				"pushd +9 +1; echo $?\npushd +9 +x; echo $?\npopd +9 +x; echo $?\npopd +1 +9; echo $?\npopd +9 +1; echo $?\n",
			want: "./t.sh: line 2: pushd: +9: directory stack index out of range\n1\n" +
				"./t.sh: line 3: pushd: +9: directory stack index out of range\n1\n" +
				"./t.sh: line 4: popd: +x: invalid number\npopd: usage: popd [-n] [+N | -N]\n2\n" +
				"./t.sh: line 5: popd: +9: directory stack index out of range\n1\n/ /usr\n0\n",
			windows: unix,
		},
		{
			name:   "an index that does not fit in 64 bits is no number",
			script: "dirs +99999999999999999999; echo $?\npopd -99999999999999999999; echo $?\n",
			want: "./t.sh: line 1: dirs: +99999999999999999999: invalid number\ndirs: usage: dirs [-clpv] [+N] [-N]\n2\n" +
				"./t.sh: line 2: popd: -99999999999999999999: invalid number\npopd: usage: popd [-n] [+N | -N]\n2\n",
		},
	})
}

// TestNestedIndexAsBash checks an index inside an index, in an arithmetic
// expression that also expands a parameter. bash 5.3.0 kept the quotes of
// the inner brackets and failed. Its patch 3 fixed that, and bash 5.3.20
// gave the answers.
func TestNestedIndexAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "values",
			script: "a=(5 6 7); b=(0 1 2); i=1; w='b[1]'; declare -A m=([k]=2 ['a b']=1)\n" +
				"echo $(( $i + a[b[1]] )) $(( a[b[$i]] )) $(( a[$w] )) $(( $i + a[b[a[1]-5]] ))\n" +
				"echo $(( $i + a[m[k]] )) $(( a[m[\"a b\"]] + $i ))\n" +
				"((x = $i, y = a[b[x]])); echo $y; (( a[b[$i]] += 3 )); echo ${a[@]}\n" +
				"for ((n = $i; n < a[b[2]]; n += 3)); do echo $n; done\n" +
				"[[ a[b[$i]] -eq 9 ]]; echo $?; [[ -v a[b[$i]] ]]; echo $?; [[ -v a[b[$i]+7] ]]; echo $?\n" +
				"s=abcdef; echo ${s:$i+b[1]:b[2]}\n",
			want: "7 6 6 7\n8 7\n6\n5 9 7\n1\n4\n0\n0\n1\ncd\n",
		},
		{
			// The value of a parameter never expands a second time.
			name:   "no second expansion",
			script: "a=(5 6); b=(0 1); i=1; w='b[$(echo ran >&2; echo 1)]'; v='b[$i]'\n( echo $(( a[$w] )) )\n( echo $(( $i + a[$v] )) )\n",
			want: "./t.sh: line 2: b\\[$(echo ran >&2; echo 1)\\]: arithmetic syntax error: invalid arithmetic operator (error token is \"\\[$(echo ran >&2; echo 1)\\]\")\n" +
				"./t.sh: line 3: b\\[$i\\]: arithmetic syntax error: invalid arithmetic operator (error token is \"\\[$i\\]\")\n",
		},
		{
			// bash 5.3.0 gives the same answers here.
			name: "the index @ or * of an indexed array",
			script: "a=(5 6 7); declare -A m=([@]=3)\necho $(( a[@] + 3 )) $(( m[@] ))\n(( a[*] = 9 )); echo $? ${a[@]}\n" +
				"echo $(( 0 && a[@] ))\n",
			want: "./t.sh: line 2: a[@]: bad array subscript\n3 3\n./t.sh: line 3: a[*]: bad array subscript\n0 5 6 7\n0\n",
		},
	})
}

// TestMapfileCallbackUnsetsArray checks mapfile with a callback that unsets
// the array or makes another variable of its name. bash 5.3.0 used memory
// that it had freed, and could crash. Its patches 11 and 14 fixed that, and
// bash 5.3.20 gave the answers, apart from the one for an associative
// array, where bash 5.3.20 stores a key that it reads from random memory.
func TestMapfileCallbackUnsetsArray(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name:   "unset",
			script: "cb() { unset arr; echo \"cb $1\"; }\nmapfile -t -c 2 -C cb arr <<< $'a\\nb\\nc\\nd\\ne'; echo $?; declare -p arr\n",
			want:   "cb 1\ncb 3\n0\ndeclare -a arr=([3]=\"d\" [4]=\"e\")\n",
		},
		{
			name:   "a string",
			script: "cb() { unset arr; arr=str; }\nmapfile -t -c 2 -C cb arr <<< $'a\\nb\\nc'; echo $?; declare -p arr\n",
			want:   "0\ndeclare -a arr=([0]=\"str\" [1]=\"b\" [2]=\"c\")\n",
		},
		{
			name:   "read-only",
			script: "cb() { unset arr; declare -gr arr=str; }\nmapfile -t -c 2 -C cb arr <<< $'a\\nb\\nc'; echo $?; declare -p arr\n",
			want:   "./t.sh: line 2: arr: readonly variable\n1\ndeclare -r arr=\"str\"\n",
		},
		{
			name:   "an associative array",
			script: "cb() { unset arr; declare -gA arr; }\nmapfile -t -c 2 -C cb arr <<< $'a\\nb\\nc'; echo $?; declare -p arr\n",
			want:   "./t.sh: line 2: mapfile: arr: not an indexed array\n1\ndeclare -A arr\n",
		},
	})
}

// TestExitInTrapsAsBash checks the status that exit with no number gives in
// a trap. The spec tests of Oils gained the case of a function that the
// trap EXIT calls after the release 0.38.0. bash 5.3.0 gave the answers.
func TestExitInTrapsAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "the trap EXIT",
			script: "c() { true; exit; echo no; }\nd() { c; }\n(trap c EXIT; false); echo $?\n(trap d EXIT; exit 7); echo $?\n" +
				"(trap 'eval \"true; exit\"' EXIT; exit 5); echo $?\n(c() { true; return; }; trap 'c; echo $?' EXIT; exit 4); echo $?\n" +
				"(trap c EXIT; set -e; (exit 6); echo no); echo $?\n",
			want: "1\n7\n5\n0\n4\n6\n",
		},
		{
			// A subshell forgets the trap, and a command substitution does
			// not.
			name: "subshells of the trap EXIT",
			script: "trap 'true; (exit); echo $?; x=$(true; exit); echo $?; true | (exit); echo $?; true | exit; echo $?; true && exit & wait $!; echo $?; coproc { true; exit; }; wait $!; echo $?' EXIT\n" +
				"exit 5\n",
			want: "0\n5\n0\n5\n0\n0\n",
		},
		{
			name: "another trap",
			script: "c() { true; exit; }\n(trap c ERR; (exit 5); echo no); echo $?\n(trap 'true; exit' ERR; (exit 5); echo no); echo $?\n" +
				"(trap 'true; (exit); echo $?' ERR; (exit 5))\n",
			want: "0\n5\n0\n",
		},
		{
			name: "an error that ends the shell in the trap EXIT",
			script: "(trap 'echo ${x?bad}; echo no' EXIT; exit 5); echo $?\n(trap 'echo ${x?bad}' EXIT; set -e; exit 5); echo $?\n" +
				"(trap 'set -o posix; readonly r=1; r=2; echo no' EXIT; exit 5); echo $?\n",
			want: "./t.sh: line 1: x: bad\n5\n./t.sh: line 1: x: bad\n1\n./t.sh: line 1: r: readonly variable\n5\n",
		},
	})
}

// TestKillStatusAsBash checks $? in a trap that kill sets off in its own
// shell, and the status of kill with several processes. bash 5.3.0 gave the
// answers.
func TestKillStatusAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name:    "a signal to the shell itself",
			script:  "trap 'echo in $?' USR1\n(exit 3); kill -USR1 $$\ntrap 'false; exit' USR1\n(exit 3); kill -USR1 $$; echo no\n",
			want:    "in 0\n",
			windows: "Windows has no signal USR1",
		},
		{
			name:   "one process of several is enough",
			script: "kill -0 $$ abc; echo $?\nkill -0 abc $$; echo $?\nkill -0 $$ %9; echo $?\nkill -0 abc; echo $?\n",
			want: "./t.sh: line 1: kill: `abc': not a pid or valid job spec\n0\n./t.sh: line 2: kill: `abc': not a pid or valid job spec\n0\n" +
				"./t.sh: line 3: kill: %9: no such job\n0\n./t.sh: line 4: kill: `abc': not a pid or valid job spec\n1\n",
		},
	})
}

// TestAsyncIntAsBash checks SIGINT in a job without job control, which ignores
// it until trap changes it. bash 5.3.20 gave the answers. bash 5.3.0 crashed
// (patch 5).
func TestAsyncIntAsBash(t *testing.T) {
	const windows = "Windows has no signals between processes"
	checkScripts(t, []scriptFileTest{
		{
			name: "a reset ends the job",
			script: "( trap - INT; kill -INT $BASHPID; echo no ) & wait $!; echo $?\n" +
				"f() { trap - INT; kill -INT $BASHPID; echo no; }; f & wait $!; echo $?\n" +
				"( trap '' INT; trap - INT; kill -INT $BASHPID; echo no ) & wait $!; echo $?\n" +
				"( trap 'echo trap' INT; kill -INT $BASHPID; trap - INT; kill -INT $BASHPID; echo no ) & wait $!; echo $?\n" +
				"( trap - INT; trap 'echo bye' EXIT; kill -INT $BASHPID; echo no ) & wait $!; echo $?\n" +
				"trap '' INT; ( trap - INT; kill -INT $BASHPID; echo no ) & wait $!; echo $?\n",
			want:    "130\n130\n130\ntrap\n130\nbye\n130\n130\n",
			windows: windows,
		},
		{
			name: "without a reset the job goes on",
			script: "( kill -INT $BASHPID; echo on ) & wait $!; echo $?\n" +
				"( trap - INT; trap '' INT; kill -INT $BASHPID; echo on ) & wait $!; echo $?\n" +
				"( trap - QUIT; kill -QUIT $BASHPID; echo on ) & wait $!; echo $?\n",
			want:    "on\n0\non\n0\non\n0\n",
			windows: windows,
		},
		{
			name: "a subshell of the job",
			script: "( trap - INT; ( kill -INT $BASHPID; echo no ); echo $? ) & wait $!; echo $?\n" +
				"( trap : INT; ( kill -INT $BASHPID; echo no ); echo $? ) & wait $!; echo $?\n" +
				"( trap - INT; { kill -INT $BASHPID; echo no; } | cat; echo ${PIPESTATUS[0]} ) & wait $!; echo $?\n" +
				"( trap - INT; ( kill -INT $BASHPID; echo on ) & wait $!; echo $? ) & wait $!; echo $?\n",
			want:    "130\n0\n130\n0\n130\n0\non\n0\n0\n",
			windows: windows,
		},
		{
			name: "a program that runs ends first",
			script: "( trap - INT; sleep 1; echo on ) & sleep .3; kill -INT $!; wait $!; echo $?\n" +
				"( trap - INT; sh -c 'kill -INT $$'; echo on $? ) & wait $!; echo $?\n",
			want:    "on\n0\non 130\n0\n",
			windows: windows,
		},
	})
}

// TestPatchesOfBash checks what the patches 1 and 7 of bash 5.3 changed. bash
// 5.3.20 gave the answers.
func TestPatchesOfBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name:   "patch 1, wait -n in POSIX mode takes the process that it names",
			script: "set -o posix\n(exit 7) & a=$!\nsleep .3\n(sleep .3; exit 3) & b=$!\nwait -n $b; echo $?\n",
			want:   "3\n",
		},
		{
			name:   "patch 7, a substitution in a redirection keeps the one before it",
			script: "echo hello > log 2> \"${ echo errors; }\"; cat log\n",
			want:   "hello\n",
		},
	})
}

// TestStatusInEvalAsBash checks that the text of eval sees the $? of the
// command before it, and that a text without a command gives 0. A test of
// the traps of modernish found it. bash 5.3.0 gave the answers.
func TestStatusInEvalAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "eval",
			script: "f() { return 42; }\nf; eval 'echo $?'\nf; eval 'eval \"echo \\$?\"'\nf; eval 'x=$(echo $?)'; echo $x\n" +
				"g() { f; eval return; }; g; echo $?\n(f; eval exit); echo $?\n(trap 'f; eval \"echo \\$?\"' EXIT)\n",
			want: "42\n42\n42\n42\n42\n42\n",
		},
		{
			name: "no command",
			script: "f() { return 42; }\n: > empty; echo '# c' > comment\nf; eval ''; echo $?\nf; eval '# c'; echo $?\n" +
				"f; . ./empty; echo $?\nf; . ./comment; echo $?\n",
			want: "0\n0\n0\n0\n",
		},
	})
}

// TestListedCommandsAsBash checks that a list of the variables shows
// BASH_CMDS and BASH_ALIASES as the last read or assignment left them. The
// tests of bash-completion compare such lists. bash 5.3.0 gave the answers.
func TestListedCommandsAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "set and declare -p",
			script: "l() { set | grep '^BASH_[CA][ML][DI]'; declare -p | grep 'BASH_[CA][ML][DI][^=]*='; }\n" +
				"hash -r; hash -p /x/a a; alias b=c\nl\n: ${BASH_CMDS[a]} ${BASH_ALIASES[b]}\nl\nhash -r\nl\n",
			want: "BASH_ALIASES=()\nBASH_CMDS=()\ndeclare -A BASH_ALIASES=()\ndeclare -A BASH_CMDS=()\n" +
				"BASH_ALIASES=([b]=\"c\" )\nBASH_CMDS=([a]=\"/x/a\" )\ndeclare -A BASH_ALIASES=([b]=\"c\" )\ndeclare -A BASH_CMDS=([a]=\"/x/a\" )\n" +
				"BASH_ALIASES=([b]=\"c\" )\nBASH_CMDS=([a]=\"/x/a\" )\ndeclare -A BASH_ALIASES=([b]=\"c\" )\ndeclare -A BASH_CMDS=([a]=\"/x/a\" )\n",
		},
		{
			name: "an assignment to an element",
			script: "hash -r; hash -p /x/a a; alias b=c\nBASH_CMDS[d]=/x/d; BASH_ALIASES[e]=f\n" +
				"set | grep '^BASH_[CA][ML][DI]'\n",
			want: "BASH_ALIASES=([e]=\"f\" [b]=\"c\" )\nBASH_CMDS=([d]=\"/x/d\" [a]=\"/x/a\" )\n",
		},
	})
}
