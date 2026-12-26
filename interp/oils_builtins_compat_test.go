package interp

// The tests of this file check the builtins, the traps and the I/O of the
// shell in cases of the spec tests of Oils where hail answered otherwise
// than bash. Each want holds the answer of the pinned bash to the same
// script file.

import (
	"runtime"
	"strings"
	"testing"
)

// TestTrapLinesAsBash checks $LINENO in the traps, and PIPESTATUS and the
// line of the trap ERR, as in builtin-trap-bash.test.sh and
// builtin-trap-err.test.sh of Oils.
func TestTrapLinesAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			// The trap DEBUG of a stage sees the line of the stage. The
			// trap of a signal and the trap EXIT count their lines from 1,
			// and the trap ERR in the trap of a signal goes on from there.
			name: "lines of the traps",
			script: "trap 'echo \"d $LINENO $BASH_COMMAND\"' DEBUG\necho one \\\n  | read x\necho a |\n  read x |\n  true\n" +
				"trap - DEBUG\ntrap 'false; echo $LINENO usr1' USR1\ntrap 'false; echo $LINENO err' ERR\nkill -USR1 $$\n" +
				"trap - ERR USR1\ntrap 'echo $LINENO exit' EXIT\necho end\n",
			want:    "d 2 echo one\nd 3 read x\nd 4 echo a\nd 5 read x\nd 6 true\nd 7 trap - DEBUG\n1 err\n1 usr1\nend\n1 exit\n",
			windows: "Windows has no signal USR1",
		},
		{
			// A simple command, a subshell and (( )) set PIPESTATUS before
			// the trap ERR runs, and [[ ]] leaves it.
			name: "PIPESTATUS in the trap ERR",
			script: "trap 'echo $? [${PIPESTATUS[@]}]' ERR\ntrue | (exit 3)\nf() { echo | (exit 5); }\nf\n{ false; }\n" +
				"true | false | true; (exit 6)\n[[ a = b ]]\n(( 0 ))\ng() { true | false; }; g\nh() { return 7; }; true | h\n" +
				"x=$(exit 8)\nfor i in 1; do false; done\nif (exit 9); then :; fi\ncase a in b) ;; esac; ! true\n",
			want: "3 [0 3]\n3 [0 3]\n5 [5]\n1 [1]\n6 [6]\n1 [6]\n1 [1]\n1 [1]\n7 [0 7]\n8 [8]\n1 [1]\n",
		},
		{
			// After a redirection of a compound command fails, the trap
			// ERR runs on the line of the last simple command, subshell,
			// (( )) or [[ ]], and the error names the line that the shell
			// read.
			name: "line of the trap ERR after a redirection fails",
			script: "trap 'echo line=$LINENO' ERR\n\nfalse\n\n{ false \n  true\n} > nosuch/zz\n" +
				"while false; do :; done >nosuch/zz\n(false) > nosuch/zz\n[[ a = b ]]\n{ :; } > nosuch/zz\n" +
				"f() {\n  : > nosuch/zz\n  { :; } > nosuch/zz\n}\nf\necho ok\n",
			want: "line=3\n./t.sh: line 7: nosuch/zz: No such file or directory\nline=3\n" +
				"./t.sh: line 8: nosuch/zz: No such file or directory\nline=3\n" +
				"./t.sh: line 9: nosuch/zz: No such file or directory\nline=9\nline=10\n" +
				"./t.sh: line 11: nosuch/zz: No such file or directory\nline=10\n" +
				"./t.sh: line 13: nosuch/zz: No such file or directory\n" +
				"./t.sh: line 12: nosuch/zz: No such file or directory\nline=16\nok\n",
		},
		{
			// A job of & that is one simple command or one pipeline ends
			// with its status, as the child of bash does, and runs no trap
			// ERR for it. The commands inside a job run it.
			name: "trap ERR in a job of &",
			script: "set -o errtrace\ntrap 'echo line=$LINENO' ERR\nfalse & wait\nf() { false; }\nf & wait\n(false) & wait\n" +
				"x=1 false & wait\nfalse | true & wait\ntrue | false & wait\n! false & wait\n[[ a = b ]] & wait\n" +
				"(( 0 )) & wait\nfor i in 1; do false; done & wait\necho done\n",
			want: "line=4\nline=6\nline=11\nline=12\nline=13\ndone\n",
		},
	})
}

// TestPipeStatusAsBash checks that a simple command, a subshell, (( )) and
// [[ ]] set PIPESTATUS, and that any other compound command leaves it as
// the last command in it set it, as pipeline.test.sh of Oils does. Before
// the first such command, PIPESTATUS is empty.
func TestPipeStatusAsBash(t *testing.T) {
	var script, want string
	for _, c := range []struct{ name, cmd, status string }{
		{"case", "case a in b) ;; esac", ""},
		{"if", "if true; then :; fi", "0"},
		{"group", "{ :; }", "0"},
		{"for", "for i in; do :; done", "3"},
		{"while", "while false; do :; done", "1"},
		{"[[", "[[ a ]]", "0"},
		{"((", "(( 1 ))", "0"},
		{"def", "f() { :; }", "3"},
		{"case4", "case a in a) (exit 4) ;; esac", "4"},
		{"if5", "if (exit 5); then :; fi", "5"},
		{"group6", "{ (exit 6); } > /dev/null", "6"},
		{"bang", "! (exit 2)", "2"},
		{"andor", "true && false", "1"},
		{"select", "select x in; do :; done", "3"},
		{"case-empty", "case a in a) ;; esac", "3"},
	} {
		if script != "" {
			script += "(exit 3)\n"
		}
		script += c.cmd + "\necho \"" + c.name + " [${PIPESTATUS[@]}]\"\n"
		want += c.name + " [" + c.status + "]\n"
	}
	checkScripts(t, []scriptFileTest{{name: "compound commands", script: script, want: want}})
}

// TestKillListAsBash checks kill -l with numbers, as builtin-kill.test.sh
// of Oils does. 0 names the trap EXIT, and each name goes out before the
// error of the next operand.
func TestKillListAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name:   "kill -l 0",
			script: "kill -l 0 128 INT 129 exit; echo $?\n",
			want:   "EXIT\n./t.sh: line 1: kill: 128: invalid signal specification\n2\nHUP\n0\n1\n",
		},
	})
}

// TestReadNulAsBash checks that read drops a NUL byte that is not the
// delimiter, and does not count it for -n and -N, as nul-bytes.test.sh of
// Oils does. A backslash before a NUL byte drops both.
func TestReadNulAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "NUL bytes",
			script: `printf '.\000.' | { read s; echo "${#s} [$s]"; }
printf '.\000.x' | { read -n 3 s; echo "${#s} [$s]"; }
printf '.\000.x' | { read -N 3 s; echo "${#s} [$s]"; }
printf 'ab\0c' | { read -r -n 2 s; echo "${#s} [$s]"; read -r s; echo "${#s} [$s]"; }
printf 'a\0b c\n' | { read -r x y; echo "[$x] [$y]"; }
printf 'a\\\0b\0c' | { read -d '' s; echo "${#s} [$s]"; }
printf 'a\0b\0c' | { read -N 2 -d '' s; echo "${#s} [$s]"; }
printf 'a\\\0b\n' | { read -r s; echo "${#s} [$s]"; }
printf '\0\0\0' | { read s; echo "$? ${#s} [$s]"; }
`,
			want: "2 [..]\n3 [..x]\n3 [..x]\n2 [ab]\n1 [c]\n[ab] [c]\n2 [ab]\n2 [ab]\n3 [a\\b]\n1 0 []\n",
		},
	})
}

// TestPrintfAsBash checks printf as builtin-printf.test.sh of Oils does.
// %o, %u, %x and %X read a number as strtoumax of C does, so a negative
// number wraps around. The message of a number that is not whole comes
// before the message of a number past the range. %(...)T follows TZ only
// when it is exported, and gives nothing for a text of 128 bytes or more.
func TestPrintfAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "integers past the range",
			script: "for n in 18446744073709551615 18446744073709551616 -18446744073709551615 -9223372036854775809 " +
				"99999999999999999999x 08 -0x; do printf \"%u %x \" \"$n\" \"$n\"; printf \"%d\\n\" \"$n\"; echo $?; done\n",
			want: "18446744073709551615 ffffffffffffffff ./t.sh: line 1: printf: 18446744073709551615: Numerical result out of range\n9223372036854775807\n1\n" +
				"./t.sh: line 1: printf: 18446744073709551616: Numerical result out of range\n" +
				"./t.sh: line 1: printf: 18446744073709551616: Numerical result out of range\n" +
				"18446744073709551615 ffffffffffffffff ./t.sh: line 1: printf: 18446744073709551616: Numerical result out of range\n9223372036854775807\n1\n" +
				"1 1 ./t.sh: line 1: printf: -18446744073709551615: Numerical result out of range\n-9223372036854775808\n1\n" +
				"9223372036854775807 7fffffffffffffff ./t.sh: line 1: printf: -9223372036854775809: Numerical result out of range\n-9223372036854775808\n1\n" +
				"./t.sh: line 1: printf: 99999999999999999999x: invalid number\n" +
				"./t.sh: line 1: printf: 99999999999999999999x: invalid number\n" +
				"18446744073709551615 ffffffffffffffff ./t.sh: line 1: printf: 99999999999999999999x: invalid number\n9223372036854775807\n1\n" +
				"./t.sh: line 1: printf: 08: invalid octal number\n./t.sh: line 1: printf: 08: invalid octal number\n" +
				"0 0 ./t.sh: line 1: printf: 08: invalid octal number\n0\n1\n" +
				"./t.sh: line 1: printf: -0x: invalid number\n./t.sh: line 1: printf: -0x: invalid number\n" +
				"0 0 ./t.sh: line 1: printf: -0x: invalid number\n0\n1\n",
		},
		{
			name: "%(...)T with TZ and a long text",
			script: "TZ=JST-9\na=$(printf '%(%H %Z)T' 0)\nunset TZ\nb=$(printf '%(%H %Z)T' 0)\n[ \"$a\" = \"$b\" ] && echo same\n" +
				"export TZ=JST-9\nprintf '%(%H %Z)T\\n' 0\n" +
				"f=; for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30 31; do f=$f%Y; done\n" +
				"x=$(printf \"%($f)T\" 0); echo ${#x}\nx=$(printf \"%($f%Y)T\" 0); echo ${#x}\nx=$(printf \"[%($f%Y)T]\" 0); echo \"$x\"\n",
			want: "same\n09 JST\n124\n0\n[]\n",
		},
	})
}

// TestCdPushdAsBash checks cd and pushd as builtin-cd.test.sh and
// builtin-dirs.test.sh of Oils do. The path before each ".." must be a
// directory. pushd hands a directory and the words after it to cd, which
// takes one, and pushd -n puts the directory on the stack as it is. A
// rotation of the stack stays when cd fails.
func TestCdPushdAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "cd and pushd",
			script: "mkdir -p d/e; : > f\ncd nonexistent_ZZ/..; echo $?\ncd d/nonexistent/..; echo $?\ncd f/..; echo $?\n" +
				"cd d/e/../..; echo $?\npushd d e; echo $?\npushd -n d e >/dev/null; echo $? \"$(dirs +1)\"\n" +
				"pushd -n -- -x >/dev/null; echo $? \"$(dirs +1)\"\npushd +1; echo $? \"$(dirs +1)\" \"$(dirs +2)\"\n",
			want: "./t.sh: line 2: cd: nonexistent_ZZ/..: No such file or directory\n1\n" +
				"./t.sh: line 3: cd: d/nonexistent/..: No such file or directory\n1\n" +
				"./t.sh: line 4: cd: f/..: Not a directory\n1\n0\n./t.sh: line 6: pushd: too many arguments\n1\n" +
				"0 d\n0 -x\n./t.sh: line 9: pushd: -x: No such file or directory\n1 d ~\n",
			windows: "the errors of a path differ on Windows",
		},
	})
}

// TestTypeCommandPathAsBash checks type -p and command -p, as
// builtin-type-bash.test.sh and builtin-meta.test.sh of Oils do. type -p
// finds a function, an alias and a keyword, and prints nothing for them.
// The last of -t and -p wins. command -p runs a program of the default
// PATH only, and not one that the shell remembers.
func TestTypeCommandPathAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "type -p and command -p",
			script: "f() { :; }\nshopt -s expand_aliases; alias ll='ls -l'\ntype -ap f; echo $?\ntype -ap ll; echo $?\n" +
				"type -p if; echo $?\ntype -P f; echo $?\ntype -t -p f; type -p -t f\n" +
				"mkdir bin; printf 'echo hello\\n' > bin/hello; chmod +x bin/hello\nPATH=$PWD/bin\n" +
				"command -p hello; echo $?\nhello\ncommand -p hello; echo $?\n",
			want: "0\n0\n0\n1\nfunction\n./t.sh: line 10: hello: command not found\n127\nhello\n" +
				"./t.sh: line 12: hello: command not found\n127\n",
			windows: "Windows runs no script without an extension",
		},
	})
}

// TestCompgenOrderAsBash checks the order of the words of compgen, as
// builtin-completion.test.sh of Oils does. The actions come in the order
// of gen_action_completions of bash, whatever the order of the options,
// and the hosts in the order of the file, with each name as often as it
// is there.
func TestCompgenOrderAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "actions and hosts",
			script: "printf '127.0.0.1 zed alpha # c\\n::1 beta zed\\n# x\\n10.0.0.1\\tgamma\\n$include inc\\n' > hosts\n" +
				"printf 'delta\\n' > inc\nHOSTFILE=hosts\ncompgen -A hostname\ncompgen -A hostname z\n" +
				"touch PA_FILE Q_FILE PB; PA_FUNC() { :; }\ncompgen -A function -A variable -A file PA\n" +
				"compgen -f -v -A function -d -A builtin PA\n",
			want: "zed\nalpha\n::1\nbeta\nzed\ngamma\ndelta\nzed\nzed\nPA_FUNC\nPATH\nPA_FILE\nPA_FUNC\nPATH\nPA_FILE\n",
		},
	})
}

// TestFunctionFileAsBash checks the file of a function, which declare -F
// prints with shopt extdebug and BASH_SOURCE gives, as
// assign-extended.test.sh of Oils does. A function of the script names
// $0, one of a file of . names the file, and one of the environment names
// "environment", on line 0.
func TestFunctionFileAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "declare -F with extdebug",
			script: "shopt -s extdebug\nf() { :; }\ndeclare -F f\ng() { echo \"${BASH_SOURCE[*]}\"; }; g\n" +
				"echo \"k() { echo \\${BASH_SOURCE[*]}; }\" > s.sh; . ./s.sh; declare -F k; k\neval \"h() { :; }\"; declare -F h\n",
			want: "f 2 ./t.sh\n./t.sh ./t.sh\nk 1 ./s.sh\n./s.sh ./t.sh\nh 6 ./t.sh\n",
		},
		{
			name:   "a function of the environment",
			script: "shopt -s extdebug\ndeclare -F ef\nef\n",
			env:    []string{"BASH_FUNC_ef%%=() { echo ${BASH_SOURCE[*]} $LINENO; }"},
			want:   "ef 0 environment\nenvironment ./t.sh 0\n",
		},
	})
}

// TestExpansionErrorsAsBash checks the errors of an expansion that bash
// reports with report_error, as glob-bash.test.sh of Oils does with
// failglob. With set -e they end the shell, unless eval or . runs where set
// -e does not apply. Without it, the text of eval or . goes on with its
// next command outside a subshell.
func TestExpansionErrorsAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "set -e",
			script: "echo \"echo *.ZZ\" > nomatch.sh\nset -e\nshopt -s failglob\neval \"echo *.ZZ\" || echo \"eval goes on $?\"\n" +
				". ./nomatch.sh || echo \". goes on $?\"\n(exit 3) || echo ${!x}\necho not reached\n",
			want: "./t.sh: line 4: no match: *.ZZ\neval goes on 1\n./nomatch.sh: line 1: no match: *.ZZ\n. goes on 1\n" +
				"./t.sh: line 6: x: invalid indirect expansion\n",
		},
		{
			name: "set -e in a loop",
			script: "set -e\nfor x in *.ZZ; do echo $x; done\necho status=$?\nshopt -s failglob\n" +
				"for x in *.ZZ; do echo $x; done\necho status=$?\n",
			want: "*.ZZ\nstatus=0\n./t.sh: line 5: no match: *.ZZ\n",
		},
		{
			name: "eval and . go on",
			script: "echo \"echo *.ZZ; echo in file\necho in file2\" > nomatch.sh\nshopt -s failglob\n" +
				"eval \"echo *.ZZ; echo in eval\" || echo \"eval goes on $?\"\n. ./nomatch.sh || echo \". goes on $?\"\n" +
				"eval \"echo \\${x!}; echo in\necho in2\" || echo \"goes on2 $?\"\n" +
				"x=$(eval \"echo *.ZZ\necho in5\" || echo \"goes on5 $?\"); echo \"[$x]\"\n" +
				"f() { eval \"echo *.ZZ\"; echo \"in f $?\"; }; f\necho end\n",
			want: "./t.sh: line 4: no match: *.ZZ\neval goes on 1\n./nomatch.sh: line 1: no match: *.ZZ\nin file2\n" +
				"./t.sh: line 6: ${x!}: bad substitution\nin2\n./t.sh: line 9: no match: *.ZZ\n[]\n" +
				"./t.sh: line 10: no match: *.ZZ\nin f 1\nend\n",
		},
	})
}

// TestExecOptionsAsBash checks exec with options and no command, as
// builtin-process.test.sh of Oils does. Its redirections stay in the
// shell, as for exec alone, unless an option is not valid.
func TestExecOptionsAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "exec -- 3>&1",
			script: "exec -- 3>&1\necho stdout 1>&3\nexec -c 4>&1\necho four >&4\nexec -a x 5>&1\necho five >&5\n" +
				"exec -q 6>&1\necho six >&6\nexec -a 7>&1\necho seven >&7\n",
			want: "stdout\nfour\nfive\n./t.sh: line 7: exec: -q: invalid option\n" +
				"exec: usage: exec [-cl] [-a name] [command [argument ...]] [redirection ...]\n" +
				"./t.sh: line 8: 6: Bad file descriptor\n./t.sh: line 9: exec: -a: option requires an argument\n" +
				"exec: usage: exec [-cl] [-a name] [command [argument ...]] [redirection ...]\n" +
				"./t.sh: line 10: 7: Bad file descriptor\n",
		},
	})
}

// TestUlimitOpenFilesAsBash checks that ulimit -n limits the descriptors
// of the redirections of the shell, as builtin-process.test.sh of Oils
// does. A file needs a free descriptor below the limit, and its target
// descriptor must be below it.
func TestUlimitOpenFilesAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "ulimit -n",
			script: "ulimit -n 10\nexec 12>/dev/null; echo $?\nexec 9>/dev/null; echo $?\necho a > f; echo $?\n" +
				"(ulimit -n 3; echo x > g; echo $?; echo y 2>g; echo $?)\nulimit -n 0\necho hi >out; echo $?\n" +
				"echo hi &> out2; echo $?\n",
			want: "./t.sh: line 2: 12: Bad file descriptor\n1\n0\n0\n./t.sh: line 5: g: Too many open files\n1\n" +
				"./t.sh: line 5: g: Too many open files\n1\n./t.sh: line 7: out: Too many open files\n1\n" +
				"./t.sh: line 8: out2: Too many open files\n1\n",
			windows: "Windows has no limit of open files that ulimit can set",
		},
	})
}

// TestExecStatusAsBash checks the status of a command with a "/" that
// cannot run, as command_.test.sh of Oils does: 127 for a file that does
// not exist, and 126 for any other error, such as a name too long.
func TestExecStatusAsBash(t *testing.T) {
	long := strings.Repeat("0", 300)
	checkScripts(t, []scriptFileTest{
		{
			name: "statuses",
			script: ": > f\n./f/x; echo $?\n./nosuch/x; echo $?\n./$(printf %0300d 0); echo $?\n" +
				"(exec ./nosuch/x) 2>/dev/null; echo $?\n(exec ./f/x) 2>/dev/null; echo $?\n" +
				"(exec ./$(printf %0300d 0)) 2>/dev/null; echo $?\n",
			want: "./t.sh: line 2: ./f/x: Not a directory\n126\n./t.sh: line 3: ./nosuch/x: No such file or directory\n127\n" +
				"./t.sh: line 4: ./" + long + ": File name too long\n126\n127\n126\n126\n",
			windows: "the errors of a path differ on Windows",
		},
	})
}

// TestJobPromptAsBash checks \j and \u of a prompt, and a job that kill
// ends before its program starts, as prompt.test.sh of Oils does. \j counts
// the jobs that run or stopped, in a subshell too, and fg reports a job
// that a signal ended while fg waited for it. That job ends itself a second
// after it starts. With kill %% before fg, the job can end before fg looks
// at it, and then bash and hail say that the job has terminated. Under
// TinyGo on one CPU, hail did not report the signal: the subshell of the job
// finished the job before the watcher of the program recorded the signal.
func TestJobPromptAsBash(t *testing.T) {
	ended := "Terminated                 sh -c 'sleep 1; kill $$'\n"
	if runtime.GOOS == "openbsd" {
		// The sh of OpenBSD catches SIGTERM, and exits with 143.
		ended = ""
	}
	checkScripts(t, []scriptFileTest{
		{
			name: "\\j, \\u and fg",
			script: "set -m\nPS1=\"\\j\"\necho \"${PS1@P}\"\nsleep 3 & kill %%; wait %1; echo w=$?\nsh -c 'sleep 1; kill $$' &\n" +
				"echo \"${PS1@P}\" | cat\nfg; echo fg=$?\necho \"${PS1@P}\"\n" +
				"p=\"\\u\"; [ \"${p@P}\" = \"$(id -un)\" ] && echo user\n",
			want:    "0\nw=143\n1\nsh -c 'sleep 1; kill $$'\n" + ended + "fg=143\n0\nuser\n",
			windows: "Windows has no job control",
		},
	})
}

// TestHistFileSizeAsBash checks that an assignment to HISTFILESIZE cuts the
// history file in a shell that is not interactive, as sv_histsize of bash
// does, and counts its lines as history_truncate_file of readline does.
func TestHistFileSizeAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "HISTFILESIZE",
			script: "count() { n=0; while read -r l; do n=$((n+1)); done < \"$1\"; echo $n; }\n" +
				"printf \"cmd %s\\n\" 1 2 3 4 5 6 7 8 9 10 > tmp; HISTFILE=tmp; HISTFILESIZE=5; count tmp; HISTFILESIZE=3x; count tmp\n" +
				"printf \"#123\\ncmd 1\\n#124\\ncmd 2\\n#125\\ncmd3\\n\" > t2; HISTFILE=t2; HISTFILESIZE=2; cat t2\n" +
				"printf \"#123\\ncmd 1\\n#124\\ncmd 2\\n#125\\ncmd3\\n\" > t3; HISTFILE=t3; HISTTIMEFORMAT=%s; HISTFILESIZE=2; cat t3\n" +
				"HISTFILE=tmp; HISTFILESIZE=0; count tmp\n",
			want: "5\n5\n#125\ncmd3\n#124\ncmd 2\n#125\ncmd3\n0\n",
		},
	})
}

// TestReadonlyAssignAsBash checks an assignment to a readonly variable, as
// builtin-vars.test.sh of Oils does. bash reports it with report_error: the
// text of eval goes on with its next command, and set -e ends the shell.
func TestReadonlyAssignAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "readonly",
			script: "f() {\n  local x=local\n  readonly x\n  echo $x\n  eval \"x=bar\"\n  echo status=$?\n}\nx=global\nf\necho $x\n" +
				"readonly foo=bar\neval \"foo=x; echo in\necho in2\"; echo \"st=$?\"\nfoo=2 echo temp $?\n" +
				"set -e\n(exit 3) || foo=2\necho not reached\n",
			want: "local\n./t.sh: line 5: x: readonly variable\nstatus=1\nglobal\n./t.sh: line 12: foo: readonly variable\n" +
				"in2\nst=0\n./t.sh: line 14: foo: readonly variable\ntemp 0\n./t.sh: line 16: foo: readonly variable\n",
		},
	})
}

// TestDupToFileAsBash checks 1>&word with a word that is no number, as
// redirect.test.sh of Oils does: bash sends standard output and standard
// error to the file, as for >&word. Any other descriptor is an ambiguous
// redirect.
func TestDupToFileAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name:   "1>&file",
			script: "echo one 1>&f; echo \"s=$?\"; cat f\necho two 2>&g; echo \"s=$?\"\n{ echo err >&2; } 1>&e2; cat e2\n",
			want:   "s=0\none\n./t.sh: line 2: g: ambiguous redirect\ns=1\nerr\n",
		},
	})
}

// TestWaitNextAsBash checks wait -n with operands, as background.test.sh
// of Oils does. A job that the shell reaped before gives its status at
// once, and an operand that names no job is not valid.
func TestWaitNextAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name: "wait -n with operands",
			script: "echo x & wait -n $!; echo status=$?\nwait -n $! bad; echo status=$?\nwait -n bad; echo $?\n" +
				"wait -n 99999; echo $?\nwait -n %3; echo $?\nfalse & wait -n -p v $!; echo $? $((v == $!))\n" +
				"wait -n -p w $!; echo $? $((w == $!))\n",
			want: "x\nstatus=0\nstatus=0\n./t.sh: line 3: wait: warning: bad: job specification requires leading `%'\n" +
				"./t.sh: line 3: wait: `bad': not a pid or valid job spec\n127\n" +
				"./t.sh: line 4: wait: `99999': not a pid or valid job spec\n127\n" +
				"./t.sh: line 5: wait: %3: no such job\n127\n1 1\n1 1\n",
		},
	})
}
