package interp

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/proc"
)

// self is the path of the test binary, which TestMain makes a starter of
// hail (proc.RunStarter), or "" when the system does not give it.
var self, _ = os.Executable()

// shellHook runs the binary as a shell, and does not return, when its
// environment asks for one. A test that needs a shell in a process of its
// own sets it (sigchild_linux_test.go).
var shellHook func()

// TestMain runs the binary as a starter when its arguments ask for one, as
// the main function of hail does, as a shell when shellHook asks, and runs
// the tests otherwise.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	if shellHook != nil {
		shellHook()
	}
	os.Exit(m.Run())
}

// result is what a script printed, and its status.
type result struct {
	stdout, stderr string
	status         int
}

// run runs script in a new shell, in dir, with stdin, and returns what it
// printed and its status. The shell is named bash, as under the harness.
func run(t *testing.T, dir, script, stdin string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Args:   []string{"a1", "a2"},
		Env:    []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir},
		Dir:    dir,
		Stdin:  strings.NewReader(stdin),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   self,
	})
	status := sh.RunString(script)
	// The process of hail ends with the script, and the system closes the
	// files that it left open, as exec 3>f leaves one. The test closes
	// them, because Windows cannot remove a file that is open.
	sh.close()
	return result{stdout: stdout.String(), stderr: stderr.String(), status: status}
}

// scriptTest is a script and what it prints.
type scriptTest struct {
	name   string
	script string
	stdin  string
	stdout string
	stderr string
	status int
	// windows, when it is set, skips the test on Windows, and says why:
	// the script needs something of Unix that Windows does not have.
	windows string
	// winStdout, when it is set, is what the script prints on Windows,
	// where a path has a volume and can hold "\". {vol} in it stands for
	// the volume of the directory of the test, such as C:.
	winStdout string
}

// check runs each test in a directory of its own.
func check(t *testing.T, tests []scriptTest) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.windows != "" && runtime.GOOS == "windows" {
				t.Skip(tt.windows)
			}
			dir := t.TempDir()
			if tt.winStdout != "" && runtime.GOOS == "windows" {
				tt.stdout = strings.ReplaceAll(tt.winStdout, "{vol}", filepath.VolumeName(dir))
			}
			got := run(t, dir, tt.script, tt.stdin)
			if got.stdout != tt.stdout {
				t.Errorf("stdout = %q, want %q", got.stdout, tt.stdout)
			}
			if got.stderr != tt.stderr {
				t.Errorf("stderr = %q, want %q", got.stderr, tt.stderr)
			}
			if got.status != tt.status {
				t.Errorf("status = %d, want %d", got.status, tt.status)
			}
		})
	}
}

func TestSimpleCommands(t *testing.T) {
	check(t, []scriptTest{
		{name: "echo", script: "echo hello world", stdout: "hello world\n"},
		{name: "echo -n", script: "echo -n a; echo b", stdout: "ab\n"},
		{name: "echo -e", script: `echo -e 'a\tb\c'; echo`, stdout: "a\tb\n"},
		{name: "echo -E and --", script: `echo -E 'a\tb' -- -n`, stdout: "a\\tb -- -n\n"},
		{name: "true and false", script: "true; echo $?; false; echo $?; :; echo $?", stdout: "0\n1\n0\n"},
		{name: "assignment", script: "x=1; y=$x; echo $x $y", stdout: "1 1\n"},
		{name: "append assignment", script: "x=a; x+=b; echo $x", stdout: "ab\n"},
		{name: "status of an assignment", script: "false; x=$?; echo $x $?", stdout: "1 0\n"},
		{name: "positional parameters", script: `echo "$0" $# "$1" "$2" "$*"`, stdout: "bash 2 a1 a2 a1 a2\n"},
		{name: "quoted at", script: `set -- "a b" c; for x in "$@"; do echo "[$x]"; done`, stdout: "[a b]\n[c]\n"},
		{name: "field splitting", script: `x="a  b c"; set -- $x; echo $#`, stdout: "3\n"},
		{name: "IFS", script: `IFS=:; x=a:b::c; set -- $x; echo $#`, stdout: "4\n"},
		{name: "last argument", script: "echo a b >/dev/null; echo $_", stdout: "b\n"},
		{name: "command not found", script: "nosuch; echo $?", stdout: "127\n", stderr: "bash: line 1: nosuch: command not found\n"},
		{name: "line numbers", script: "echo a\n\nnosuch", stdout: "a\n", stderr: "bash: line 3: nosuch: command not found\n", status: 127},
		{name: "bash version", script: `echo "$BASH_VERSION"`, stdout: BashVersion + "\n"},
		{name: "no such file", script: "./nosuch; echo $?", stdout: "127\n", stderr: "bash: line 1: ./nosuch: No such file or directory\n"},
		{name: "is a directory", script: "/; echo $?", stdout: "126\n", stderr: "bash: line 1: /: Is a directory\n"},
	})
}

func TestExternalCommands(t *testing.T) {
	check(t, []scriptTest{
		{name: "path lookup", script: "sh -c 'echo from sh'", stdout: "from sh\n"},
		{name: "status", script: "sh -c 'exit 3'; echo $?", stdout: "3\n"},
		{name: "exported variable", script: "export X=1; Y=2 sh -c 'echo $X $Y'; echo \"[$Y]\"", stdout: "1 2\n[]\n"},
		{name: "unexported variable", script: "X=1; sh -c 'echo \"[$X]\"'", stdout: "[]\n"},
		{name: "standard input", script: "cat", stdin: "in\n", stdout: "in\n"},
		{name: "standard error", script: "sh -c 'echo err >&2' 2>&1", stdout: "err\n"},
		// read -r keeps each "\\" of a path of Windows.
		{name: "working directory", script: "mkdir d; cd d; sh -c 'basename \"$PWD\"'; pwd | sh -c 'read -r p; basename \"$p\"'", stdout: "d\nd\n"},
		{name: "not executable", script: "echo 'echo x' >f; ./f; echo $?", stdout: "126\n", stderr: "bash: line 1: ./f: Permission denied\n",
			windows: "a file of Windows has no mode bits, and Git Bash runs a file without #! as a script, as hail does there"},
		{name: "script without #!", script: "echo 'echo in script \"$0\" $1' >s; chmod +x s; ./s arg", stdout: "in script ./s arg\n"},
	})
}

// TestFuncNest checks the limit of FUNCNEST on the nesting of functions.
// Each answer is the answer of bash 5.3 to the script in a file.
func TestFuncNest(t *testing.T) {
	const f = "FUNCNEST=10\nf() { ((n++)); f; }\n"
	check(t, []scriptTest{
		{name: "limit", script: f + "f\necho after $? $n", stdout: "after 1 10\n", stderr: "bash: line 2: f: maximum function nesting level exceeded (10)\n"},
		{name: "in a pipeline stage", script: f + "f | cat; echo ${PIPESTATUS[@]} $n", stdout: "1 0\n", stderr: "bash: line 2: f: maximum function nesting level exceeded (10)\n"},
		{name: "in a command substitution", script: f + "x=$(f); echo $? $n", stdout: "1\n", stderr: "bash: line 2: f: maximum function nesting level exceeded (10)\n"},
		{name: "spaces around the number", script: "FUNCNEST=' 3 '\nf() { ((n++)); f; }\nf\necho $n", stdout: "3\n", stderr: "bash: line 2: f: maximum function nesting level exceeded (3)\n"},
		{name: "not a number", script: "FUNCNEST=abc\nf() { ((n++ < 50)) && f; }\nf; echo $n", stdout: "51\n"},
		{name: "below one", script: "FUNCNEST=-1\nf() { ((n++ < 50)) && f; }\nf; echo $n", stdout: "51\n"},
		{name: "the rest of the line", script: "FUNCNEST=5; f() { f; }; f; echo same line", stderr: "bash: line 1: f: maximum function nesting level exceeded (5)\n", status: 1},
	})
}

func TestFunctions(t *testing.T) {
	check(t, []scriptTest{
		{name: "call", script: "f() { echo in f $1 $#; }; f x y; echo $1", stdout: "in f x 2\na1\n"},
		{name: "return", script: "f() { return 3; echo no; }; f; echo $?", stdout: "3\n"},
		{name: "local", script: "x=g; f() { local x=l; echo $x; }; f; echo $x", stdout: "l\ng\n"},
		{name: "dynamic scope", script: "f() { local x=f; g; }; g() { echo $x; }; x=top; f", stdout: "f\n"},
		{name: "prefix assignment", script: "f() { echo $v; }; v=1 f; echo \"[$v]\"", stdout: "1\n[]\n"},
		{name: "recursion", script: "f() { if [ $1 -gt 0 ]; then echo $1; f $(($1-1)); fi; }; f 0; echo done", stdout: "done\n"},
		{name: "redirected body", script: "f() { echo hi; } >out; f; cat out", stdout: "hi\n"},
		{name: "return outside function", script: "return", stderr: "bash: line 1: return: can only `return' from a function or sourced script\n", status: 2},
		{name: "local outside function", script: "local x", stderr: "bash: line 1: local: can only be used in a function\n", status: 1},
	})
}

func TestCompoundCommands(t *testing.T) {
	check(t, []scriptTest{
		{name: "if", script: "if false; then echo a; elif true; then echo b; else echo c; fi", stdout: "b\n"},
		{name: "if status", script: "if false; then :; fi; echo $?", stdout: "0\n"},
		{name: "for", script: "for i in 1 2 3; do echo $i; done", stdout: "1\n2\n3\n"},
		{name: "for over parameters", script: "for i; do echo $i; done", stdout: "a1\na2\n"},
		{name: "for with a bad name", script: "for a-b in $(echo no >&2); do echo no; done; echo $?", stdout: "1\n",
			stderr: "bash: line 1: `a-b': not a valid identifier\n"},
		{name: "for with a bad name in POSIX mode", script: "set -o posix; for a[1] in x; do :; done; echo no", status: 2,
			stderr: "bash: line 1: `a[1]': not a valid identifier\n"},
		{name: "while", script: "x=; while [ \"$x\" != aaa ]; do x=a$x; echo $x; done", stdout: "a\naa\naaa\n"},
		{name: "until", script: "until true; do echo no; done; echo $?", stdout: "0\n"},
		{name: "break and continue", script: "for i in 1 2 3 4; do [ $i = 2 ] && continue; [ $i = 4 ] && break; echo $i; done", stdout: "1\n3\n"},
		// A continue in the condition of a while loop skips the body, as
		// the parser of options of harden in modernish needs. In an until
		// loop, its status 0 ends the loop. Answers of bash 5.3.
		{name: "continue in the condition of while", script: "set -- -ab x; while case $1 in -ab) shift; set -- -a -b \"$@\"; continue;; " +
			"-a) echo A;; -b) echo B;; *) break;; esac; do echo \"s $1\"; shift; done; echo \"r $* $?\"", stdout: "A\ns -a\nB\ns -b\nr x 0\n"},
		{name: "continue in the condition of until", script: "i=0; until i=$((i+1)); [ $i = 2 ] && continue; [ $i -gt 3 ]; do echo \"u $i\"; done; echo \"u $? $i\"",
			stdout: "u 1\nu 0 2\n"},
		{name: "continue 2 in the condition of while", script: "for j in 1 2; do i=0; while i=$((i+1)); [ $i = 2 ] && continue 2; [ $i -lt 4 ]; " +
			"do echo \"w $j $i\"; done; done; echo \"f $?\"", stdout: "w 1 1\nw 2 1\nf 0\n"},
		{name: "nested break", script: "for i in 1 2; do for j in a b; do echo $i$j; break 2; done; done", stdout: "1a\n"},
		{name: "break outside loop", script: "break; echo $?", stdout: "0\n", stderr: "bash: line 1: break: only meaningful in a `for', `while', or `until' loop\n"},
		{name: "case", script: "for w in apple b.txt x; do case $w in a*) echo A;; *.txt|*.md) echo T;; *) echo other;; esac; done", stdout: "A\nT\nother\n"},
		{name: "case quoted pattern", script: `p='*'; case x in "$p") echo q;; $p) echo u;; esac`, stdout: "u\n"},
		{name: "case fallthrough", script: "case a in a) echo 1;& b) echo 2;; c) echo 3;; esac", stdout: "1\n2\n"},
		{name: "case continue", script: "case ab in a*) echo 1;;& *b) echo 2;; *) echo 3;; esac", stdout: "1\n2\n"},
		{name: "brace group", script: "{ echo a; echo b; } >out; cat out", stdout: "a\nb\n"},
		{name: "subshell", script: "x=1; (x=2; echo $x; cd /); echo $x; [ \"$PWD\" != / ] && echo kept", stdout: "2\n1\nkept\n"},
		{name: "exit in subshell", script: "(exit 3); echo $?", stdout: "3\n"},
		{name: "exit", script: "echo a; exit 4; echo b", stdout: "a\n", status: 4},
		{name: "exit too many", script: "exit 1 2; echo same\necho next $?", stdout: "next 2\n", stderr: "bash: line 1: exit: too many arguments\n"},
	})
}

// TestPipelineStageOrder runs a pipeline whose first stage writes and
// whose last stage ends at once, many times. bash forks the first stage
// before the last, which then writes before the reader ends, and the
// stage ends with its own status, 55, and not 141 of SIGPIPE, as
// background.test.sh of Oils expects. A goroutine of hail can lose that
// race now and then, as a process of bash can.
func TestPipelineStageOrder(t *testing.T) {
	wrong := 0
	for range 40 {
		got := run(t, t.TempDir(), `{ echo hi; exit 55; } | false; echo "${PIPESTATUS[*]}"`, "")
		if got.stdout != "55 1\n" {
			wrong++
		}
	}
	if wrong > 20 {
		t.Errorf("the first stage lost the race in %d of 40 runs", wrong)
	}
}

func TestPipelines(t *testing.T) {
	check(t, []scriptTest{
		{name: "builtin to external", script: "echo a b | tr a-z A-Z", stdout: "A B\n"},
		// tr, as Windows has a sort of its own that PATH can find first.
		{name: "external to external", script: "printf 'b\\na\\n' | tr ab ba | head -1", stdout: "a\n"},
		{name: "function stage", script: "f() { echo f$1; }; f 1 | cat", stdout: "f1\n"},
		{name: "stages are subshells", script: "x=1; echo | x=2; echo $x | cat", stdout: "1\n"},
		{name: "status of the last stage", script: "false | true; echo $?; true | false; echo $?", stdout: "0\n1\n"},
		{name: "negation", script: "! false; echo $?; ! true; echo $?", stdout: "0\n1\n"},
		{name: "pipefail", script: "set -o pipefail; false | true; echo $?", stdout: "1\n"},
		{name: "and or", script: "true && echo a || echo b; false && echo c || echo d", stdout: "a\nd\n"},
		{name: "endless producer", script: "while true; do echo y; done | head -2", stdout: "y\ny\n"},
		{name: "compound stage", script: "{ echo a; echo b; } | while read l 2>/dev/null || [ -n \"$l\" ]; do :; done; for i in 1 2; do echo $i; done | wc -l | tr -d ' '", stdout: "2\n"},
		// bash runs a builtin of a stage in the child without the start
		// of a subshell, so break there sees the loops. A compound stage
		// and a function start outside any loop.
		{name: "break in a stage of one builtin", script: "for i in 1 2; do echo | break; echo \"a $i\"; done\nfor i in 1; do echo | break 0; echo \"b $?\"; done\nfor i in 1; do break & wait; echo \"c $?\"; done\nfor i in 1; do echo | { break; }; echo \"d $?\"; done\n",
			stdout: "a 1\na 2\nb 1\nc 0\nd 0\n",
			stderr: "bash: line 2: break: 0: loop count out of range\nbash: line 4: break: only meaningful in a `for', `while', or `until' loop\n"},
		// The child of a stage of one builtin ends with status 1 when the
		// builtin abandons the command. A compound stage keeps the status.
		{name: "a builtin that abandons the command in a stage", script: "true | exit 1 2; echo \"a $?\"; true | { exit 1 2; }; echo \"b $?\"; f() { exit 1 2; }; true | f; echo \"c $?\"\n",
			stdout: "a 1\nb 2\nc 2\n",
			stderr: "bash: line 1: exit: too many arguments\nbash: line 1: exit: too many arguments\nbash: line 1: exit: too many arguments\n"},
		// time of a pipeline that is one subshell times it in the child,
		// which reports with its own TIMEFORMAT on its own standard error.
		{name: "time of a subshell", script: "TIMEFORMAT=T\ntime (exit 3) 2>/dev/null; echo \"a $?\"\ntime (exec 2>/dev/null; true)\ntime (TIMEFORMAT=inner; true)\ntime (true) 2>/dev/null | cat\ntime (trap 'echo trap' EXIT; exit 2); echo \"b $?\"\ntime (true) 2>&1\n",
			stdout: "a 3\ntrap\nb 2\nT\n", stderr: "inner\nT\n"},
	})
}

func TestRedirections(t *testing.T) {
	check(t, []scriptTest{
		{name: "write and read", script: "echo a >f; echo b >>f; cat <f", stdout: "a\nb\n"},
		{name: "truncate", script: "echo long >f; echo s >f; cat f", stdout: "s\n"},
		{name: "duplicate", script: "sh -c 'echo e >&2' 2>&1 >/dev/null", stdout: "e\n"},
		{name: "both", script: "sh -c 'echo o; echo e >&2' &>f; cat f", stdout: "o\ne\n"},
		{name: "append both", script: "echo a >f; echo b &>>f; cat f", stdout: "a\nb\n"},
		{name: "read and write", script: "echo abc >f; cat <>f", stdout: "abc\n"},
		{name: "close", script: "echo x >&-; echo $?", stdout: "1\n", stderr: "bash: line 1: echo: write error: Bad file descriptor\n"},
		{name: "bad descriptor", script: "echo x >&5; echo $?", stdout: "1\n", stderr: "bash: line 1: 5: Bad file descriptor\n"},
		{name: "missing file", script: "cat <nosuch; echo $?", stdout: "1\n", stderr: "bash: line 1: nosuch: No such file or directory\n"},
		{name: "exec descriptors", script: "exec 3>f; echo one >&3; sh -c 'echo two >&3'; exec 3>&-; cat f", stdout: "one\ntwo\n",
			windows: "a program of Windows gets no descriptor above 2"},
		// A redirection that closes a descriptor that is not open still
		// closes it again after the command, as in bash 5.3. modernish
		// calls the opposite BUG_SCLOSEDFD.
		{name: "closed descriptor stays closed", script: "{ exec 8</dev/null; } 8<&-\n: <&8; echo \"a $?\"\nf() { exec 7</dev/null; }\nf 7<&-; : <&7; echo \"b $?\"",
			stdout: "a 1\nb 1\n", stderr: "bash: line 2: 8: Bad file descriptor\nbash: line 4: 7: Bad file descriptor\n"},
		{name: "exec moves standard output", script: "exec >f; echo hidden; exec >/dev/stderr; cat f >&2", stderr: "hidden\n"},
		{name: "here document", script: "x=v; cat <<EOF\na $x\n'$x'\nEOF", stdout: "a v\n'v'\n"},
		{name: "quoted here document", script: "cat <<'EOF'\n$x\nEOF", stdout: "$x\n"},
		{name: "here document tabs", script: "cat <<-EOF\n\ta\n\tEOF", stdout: "a\n"},
		{name: "ANSI-C here tag", script: "x=v; cat <<$'EOF'\na $x\nEOF\ncat <<E$'O\\x41'F\nb\nEOAF", stdout: "a $x\nb\n"},
		{name: "gettext here tag", script: "cat <<$\"EOF\"\na $x\nEOF", stdout: "a $x\n"},
		{name: "here string", script: "x='a b'; cat <<<$x", stdout: "a b\n"},
		{name: "noclobber", script: "echo a >f; set -C; echo b >f; echo $?; echo c >|f; cat f", stdout: "1\nc\n", stderr: "bash: line 1: f: cannot overwrite existing file\n"},
		{name: "dev stdout", script: "echo x >/dev/stdout", stdout: "x\n"},
		{name: "ambiguous", script: "x='a b'; echo >$x; echo $?", stdout: "1\n", stderr: "bash: line 1: $x: ambiguous redirect\n"},
		// The word of a duplication must give one field too, and the error
		// names it as written, as redir4.sub of the tests of bash checks.
		{name: "ambiguous duplication", script: "unset fd; exec 3<&$fd; x='a b'; echo >&$x; echo $?",
			stdout: "1\n", stderr: "bash: line 1: $fd: ambiguous redirect\nbash: line 1: $x: ambiguous redirect\n"},
		{name: "umask", script: "echo >f; ls -l f | cut -c1-10", stdout: "-rw-r--r--\n"},
		// bash takes a word of digits after >& or <& as a descriptor, one
		// too large for an int too, and names it as redirection_error
		// guesses.
		{name: "a descriptor too large", script: "echo hi 2999999999999999999999>&20000000000000000000000; echo \"a $?\"; echo hi 2>&2147483648; echo \"b $?\"; echo hi <&99999999999999999999; echo \"c $?\"; ls\n",
			stdout: "a 1\nb 1\nc 1\n",
			stderr: "bash: line 1: 20000000000000000000000: Bad file descriptor\nbash: line 1: 2: Bad file descriptor\nbash: line 1: 99999999999999999999: Bad file descriptor\n"},
		// A move from a descriptor that is not open prints the error of
		// the duplication first.
		{name: "a move from a bad descriptor", script: "echo hi >&9-; echo \"a $?\"; fd=9; echo hi >&$fd-; echo \"b $?\"\n",
			stdout: "a 1\nb 1\n",
			stderr: "bash: redirection error: cannot duplicate fd: Bad file descriptor\nbash: line 1: 9: Bad file descriptor\nbash: redirection error: cannot duplicate fd: Bad file descriptor\nbash: line 1: 1: Bad file descriptor\n"},
		{name: "a process substitution as the word of for and case", script: "for f in <(echo hi) x; do case $f in x) echo x;; *) read l <$f; echo \"$l\";; esac; done; case <(:) in /dev/fd/*|/tmp/sh-np.*) echo fd;; esac\n",
			stdout: "hi\nx\nfd\n", windows: "a process substitution is a temporary file on Windows"},
		// A shell that ends waits until each job runs a program or ends,
		// as the job of bash goes on after the shell.
		{name: "a process substitution that runs in hail ends before the shell", script: "echo hi > >(read l; echo \"got $l\")\n",
			stdout: "got hi\n"},
		{name: "a job that runs in hail ends before the shell", script: "{ echo a; echo b; } &\n",
			stdout: "a\nb\n"},
	})
}

// TestJobReadsShellPipeAtEnd checks that a shell that ends closes its
// descriptors before it waits for a job that runs in hail, so that a
// process substitution that reads a descriptor of the shell sees its end,
// as when the process of bash ends. The wait would last busyWait without
// that.
func TestJobReadsShellPipeAtEnd(t *testing.T) {
	start := time.Now()
	got := run(t, t.TempDir(), "exec 3> >(read l; echo \"ps $l\"; read l; echo end)\necho hi >&3\n", "")
	if got.stdout != "ps hi\nend\n" || got.stderr != "" || got.status != 0 {
		t.Errorf("got %q, %q, %d", got.stdout, got.stderr, got.status)
	}
	if d := time.Since(start); d >= busyWait {
		t.Errorf("the shell ended after %v", d)
	}
}

func TestBuiltins(t *testing.T) {
	check(t, []scriptTest{
		// On Windows, "\\" separates directories too.
		{name: "cd and pwd", script: "mkdir -p a/b; cd a/b; pwd | sed 's|.*[/\\\\]||'; cd ..; echo ${PWD##*[/\\\\]}; cd - >/dev/null; echo ${PWD##*[/\\\\]}; cd /nonexistent", stdout: "b\na\nb\n", stderr: "bash: line 1: cd: /nonexistent: No such file or directory\n", status: 1},
		{name: "cd keeps the process directory", script: "cd /; pwd", stdout: "/\n"},
		{name: "cd errors", script: "cd /nonexistent; echo $?", stdout: "1\n", stderr: "bash: line 1: cd: /nonexistent: No such file or directory\n"},
		{name: "export -p", script: "unset PATH HOME SHLVL PWD; export A='x\"y'; export -p", stdout: "declare -x A=\"x\\\"y\"\ndeclare -x OLDPWD\n"},
		{name: "readonly", script: "readonly r=1; r=2; echo same\necho next $?", stdout: "next 1\n", stderr: "bash: line 1: r: readonly variable\n"},
		{name: "unset", script: "x=1; unset x; echo \"[$x]\"; f() { :; }; unset f; f", stdout: "[]\n", stderr: "bash: line 1: f: command not found\n", status: 127},
		{name: "shift", script: "set -- a b c; shift; echo $*; shift 2; echo $#; shift; echo $?", stdout: "b c\n0\n1\n"},
		{name: "set options", script: "set -eu; echo $-; set +e; echo $-", stdout: "ehuB\nhuB\n"},
		{name: "set -o", script: "set -o pipefail; set -o | grep pipefail", stdout: "pipefail       \ton\n"},
		{name: "set invalid", script: "set -Z; echo $?", stdout: "2\n", stderr: "bash: line 1: set: -Z: invalid option\nset: usage: set [-abefhkmnptuvxBCEHPT] [-o option-name] [--] [-] [arg ...]\n"},
		{name: "source", script: "echo 'echo in $1; y=2; return 4; echo no' >s.sh; . ./s.sh arg; echo $? $y $1", stdout: "in arg\n4 2 a1\n"},
		{name: "source missing", script: "source nosuch; echo $?", stdout: "1\n", stderr: "bash: line 1: nosuch: No such file or directory\n"},
		{name: "source a directory", script: "mkdir d; source d; echo $?; . .; echo $?", stdout: "1\n1\n", stderr: "bash: line 1: source: d: is a directory\nbash: line 1: .: .: is a directory\n"},
		{name: "exec", script: "exec sh -c 'exit 5'; echo no", status: 5},
	})
}

func TestOptions(t *testing.T) {
	check(t, []scriptTest{
		{name: "errexit", script: "set -e; true; false; echo no", status: 1},
		{name: "errexit in condition", script: "set -e; if false; then :; fi; false || true; ! true; echo yes", stdout: "yes\n"},
		{name: "errexit in and list", script: "set -e; false && true; echo yes; true && false; echo no", stdout: "yes\n", status: 1},
		{name: "errexit in subshell", script: "set -e; (false; echo no); echo no", status: 1},
		{name: "nounset", script: "set -u; echo $nope; echo no", stderr: "bash: line 1: nope: unbound variable\n", status: 1},
		{name: "xtrace", script: "set -x; echo 'a b' c; x=1", stdout: "a b c\n", stderr: "+ echo 'a b' c\n+ x=1\n"},
		{name: "noexec", script: "set -n; echo no", stdout: ""},
	})
}

func TestSyntaxErrors(t *testing.T) {
	check(t, []scriptTest{
		{name: "runs until the error", script: "echo a\nfi\necho b", stdout: "a\n", stderr: "bash: line 2: syntax error near unexpected token `fi'\nbash: line 2: `fi'\n", status: 2},
		{name: "reserved word after a command", script: "echo a; fi", status: 2,
			stderr: "bash: line 1: syntax error near unexpected token `fi'\nbash: line 1: `echo a; fi'\n"},
		{name: "reserved word in a body", script: "if true; then fi", status: 2,
			stderr: "bash: line 1: syntax error near unexpected token `fi'\nbash: line 1: `if true; then fi'\n"},
		{name: "reserved word after a case item", script: "case x in x) ;; x) done esac", status: 2,
			stderr: "bash: line 1: syntax error near unexpected token `done'\nbash: line 1: `case x in x) ;; x) done esac'\n"},
		{name: "parenthesis after for", script: "for (){ :; }", status: 2,
			stderr: "bash: line 1: syntax error near unexpected token `('\nbash: line 1: `for (){ :; }'\n"},
		{name: "end of file", script: "if true; then", stderr: "bash: line 2: syntax error: unexpected end of file from `if' command on line 1\n", status: 2},
		{name: "quote", script: "echo \"abc", stderr: "bash: line 1: unexpected EOF while looking for matching `\"'\n", status: 2},
		{name: "multiline command", script: "for i in 1 2\ndo\n  echo $i\ndone", stdout: "1\n2\n"},
		{name: "line continuation", script: "echo a \\\nb", stdout: "a b\n"},
		{name: "trailing backslash", script: "echo \\", stdout: "\\\n"},
		{name: "here document at the end", script: "cat <<EOF\nbody", stdout: "body\n", stderr: "bash: line 2: warning: here-document at line 1 delimited by end-of-file (wanted `EOF')\n"},
		{name: "quoted here document at the end", script: "cat <<'EOF'\nbody", stdout: "body\n", stderr: "bash: line 2: warning: here-document at line 1 delimited by end-of-file (wanted `EOF')\n"},
		{name: "ANSI-C here document at the end", script: "cat <<$'E\\x4fF'\nbody", stdout: "body\n", stderr: "bash: line 2: warning: here-document at line 1 delimited by end-of-file (wanted `EOF')\n"},
		// After an error in the value of an array, bash drops the rest of
		// the line and goes on with the next line, with status 1.
		{name: "array goes on", script: "a=(x & y); echo same\necho $?", stdout: "1\n",
			stderr: "bash: line 1: syntax error near unexpected token `&'\nbash: line 1: `a=(x & y); echo same'\n"},
		{name: "array in a construct", script: "if true; then\n a=(x ; y)\n echo in\nfi\n",
			stdout: "in\n", status: 2,
			stderr: "bash: line 2: syntax error near unexpected token `;'\nbash: line 2: ` a=(x ; y)'\n" +
				"bash: line 4: syntax error near unexpected token `fi'\nbash: line 4: `fi'\n"},
		{name: "array in eval", script: "eval $'a=(x | y)\\necho next'; echo $?", stdout: "next\n0\n",
			stderr: "bash: eval: line 1: syntax error near unexpected token `|'\nbash: eval: line 1: `a=(x | y)'\n"},
		{name: "array in POSIX mode", script: "set -o posix\na=(x & y)\necho no", status: 1,
			stderr: "bash: line 2: syntax error near unexpected token `&'\nbash: line 2: `a=(x & y)'\n"},
		// A line of the tag and the ")" of a command substitution ends a
		// here-document in it, with a warning.
		{name: "here document closed by the command substitution", script: "echo a\nx=$(cat <<EOF\nhi\nEOF)\necho $x",
			stdout: "a\nhi\n", stderr: "bash: line 4: warning: here-document at line 2 delimited by end-of-file (wanted `EOF')\n"},
	})
}

func TestStdinScript(t *testing.T) {
	// A command that reads standard input reads the rest of a script that
	// comes from standard input.
	var stdout bytes.Buffer
	in := strings.NewReader("echo first\nhead -1\nthis line is data\necho last\n")
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"PATH=" + os.Getenv("PATH")},
		Dir:    t.TempDir(),
		Stdin:  in,
		Stdout: &stdout,
	})
	sh.SetStdinMode(true)
	if status := sh.RunStdin(); status != 0 {
		t.Errorf("status = %d", status)
	}
	// A reader that is not a file goes to the child through a pipe, which
	// takes all of the input. So only the first line is certain.
	if !strings.HasPrefix(stdout.String(), "first\n") {
		t.Errorf("stdout = %q", stdout.String())
	}
}
