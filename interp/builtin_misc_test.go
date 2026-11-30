package interp

import (
	"bytes"
	"strings"
	"testing"
)

// TestGetopts runs getopts.
func TestGetopts(t *testing.T) {
	check(t, []scriptTest{
		{name: "options", script: `set -- -a -bfoo -c x; while getopts ab:c o; do echo "$o ${OPTARG-}"; done; echo "$OPTIND"`,
			stdout: "a \nb foo\nc \n4\n"},
		{name: "bundled", script: `while getopts ab o -ab; do echo $o; done`, stdout: "a\nb\n"},
		{name: "illegal", script: `getopts a o -z; echo "$o"`,
			stdout: "?\n", stderr: "bash: illegal option -- z\n"},
		{name: "silent", script: `getopts :a: o -z; echo "$o $OPTARG"; OPTIND=1; getopts :a: o -a; echo "$o $OPTARG"`,
			stdout: "? z\n: a\n"},
		{name: "end", script: `getopts a o x; echo "$? $o $OPTIND"`, stdout: "1 ? 1\n"},
		{name: "double dash", script: `getopts a o -- -a; echo "$? $OPTIND"`, stdout: "1 2\n"},
		// A function with a local OPTIND starts getopts again, and gives
		// back the place in the word of the caller, as getopts8.sub of the
		// tests of bash checks. hail once read the same word without end.
		// A read-only OPTARG is an error, and the option is still set, as
		// getopts10.sub of the tests of bash checks.
		{name: "read-only OPTARG", script: `readonly OPTARG; getopts :x x -a; echo "$? [$x]"`,
			stdout: "0 [?]\n", stderr: "bash: line 1: OPTARG: readonly variable\n"},
		{name: "local OPTIND in a recursive function",
			script: `f() { typeset OPTIND=1 opt; while getopts :abcxyz opt; do echo $opt; [[ $opt = y ]] && f -abc; done; }; f -xyz`,
			stdout: "x\ny\na\nb\nc\nz\n", status: 1},
		// A subshell and a command substitution go on from the place in
		// the word of the parent, and the parent keeps its place, as in
		// bash. hail once started the word again in the subshell.
		{name: "place in a subshell",
			script: `getopts abc o -abc; (getopts abc o -abc; echo "($o)"); echo "$(getopts abc o -abc; echo "$o")"; getopts abc o -abc; echo $o`,
			stdout: "(b)\nb\nb\n"},
		// OPTIND=1 starts getopts again when OPTIND is already 1, as
		// sv_optind of bash does. So do declare, local without a value,
		// and an assignment before a command.
		{name: "OPTIND=1 again",
			script: `getopts ab o -ab; OPTIND=1; getopts ab o -ab; echo $o; declare OPTIND; getopts ab o -ab; echo $o; OPTIND=1 true; getopts ab o -ab; echo $o`,
			stdout: "a\na\na\n"},
		{name: "local OPTIND without a value",
			script: `f() { local OPTIND; getopts abc o -abc; echo "f $o"; }; getopts abc o -abc; f; getopts abc o -abc; echo $o`,
			stdout: "f a\nb\n"},
		// A function without a local OPTIND moves the place of its caller.
		{name: "global OPTIND in a function",
			script: `f() { getopts abc o -abc; echo "f $o"; }; getopts abc o -abc; f; getopts abc o -abc; echo $o`,
			stdout: "f b\nc\n"},
	})
}

// TestShopt runs shopt.
func TestShopt(t *testing.T) {
	check(t, []scriptTest{
		{name: "set and query", script: `shopt -s nullglob; shopt nullglob; shopt -q nullglob; echo $?; shopt -u nullglob; shopt -p nullglob`,
			stdout: "nullglob            \ton\n0\nshopt -u nullglob\n", status: 1},
		{name: "invalid", script: `shopt -s nosuch; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: shopt: nosuch: invalid shell option name\n"},
		{name: "both", script: `shopt -s -u extglob; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: shopt: cannot set and unset shell options simultaneously\n"},
		{name: "set -o", script: `shopt -so errexit; shopt -po errexit; set +e`, stdout: "set -o errexit\n"},
		{name: "nullglob drives globbing", script: `shopt -s nullglob; echo x*y`, stdout: "\n"},
		{name: "lastpipe", script: `shopt -s lastpipe; echo hi | read v; echo "[$v]"`, stdout: "[hi]\n"},
	})
}

// TestTypeCommand runs type, command, builtin and enable.
func TestTypeCommand(t *testing.T) {
	check(t, []scriptTest{
		{name: "type kinds", script: "shopt -s expand_aliases\nf() { :; }\nalias a=b\ntype -t if f echo a nosuch; echo $?",
			stdout: "keyword\nfunction\nbuiltin\nalias\n1\n"},
		{name: "type function", script: "f() { :; }\ntype f",
			stdout: "f is a function\nf () \n{ \n    :\n}\n"},
		{name: "type not found", script: "type nosuch; echo $?",
			stdout: "1\n", stderr: "bash: line 1: type: nosuch: not found\n"},
		{name: "command skips functions", script: "echo() { builtin echo f; }\necho x\ncommand echo y",
			stdout: "f\ny\n"},
		{name: "command -v", script: "f() { :; }\ncommand -v f echo if", stdout: "f\necho\nif\n"},
		{name: "builtin", script: "builtin nosuch; echo $?",
			stdout: "1\n", stderr: "bash: line 1: builtin: nosuch: not a shell builtin\n"},
		{name: "enable -n", script: "enable -n echo; type -t echo; enable echo; type -t echo",
			stdout: "file\nbuiltin\n"},
	})
}

// TestAlias runs alias and unalias.
func TestAlias(t *testing.T) {
	check(t, []scriptTest{
		{name: "define and list", script: `alias b='x y' a=1; alias; alias a`,
			stdout: "alias a='1'\nalias b='x y'\nalias a='1'\n"},
		{name: "not found", script: `alias nosuch; echo $?; unalias nosuch; echo $?`,
			stdout: "1\n1\n", stderr: "bash: line 1: alias: nosuch: not found\nbash: line 1: unalias: nosuch: not found\n"},
		{name: "expand", script: "shopt -s expand_aliases\nalias say='echo said'\nsay it", stdout: "said it\n"},
		// The name is no program of any system: macOS has a say.
		{name: "no expansion by default", script: "alias zzsay='echo said'\nzzsay it 2>/dev/null; echo $?", stdout: "127\n"},
	})
}

// TestDirStack runs cd, pwd, dirs, pushd and popd.
func TestDirStack(t *testing.T) {
	check(t, []scriptTest{
		{name: "pushd and popd", script: `cd /; pushd /usr >/dev/null; dirs; echo ~1; popd >/dev/null; pwd`,
			stdout: "/usr /\n/\n/\n", windows: "/usr is a directory of Unix, which Windows does not have"},
		{name: "dirs -v", script: `cd /; pushd -n /usr >/dev/null; dirs -v`, stdout: " 0  /\n 1  /usr\n", windows: "/usr is a directory of Unix, which Windows does not have"},
		{name: "empty stack", script: `popd; echo $?`, stdout: "1\n", stderr: "bash: line 1: popd: directory stack empty\n"},
		// A word that starts with + or - and is no option must be a
		// number, as dstack.tests of the tests of bash checks.
		{name: "invalid number", script: `pushd -m; echo $?; popd +x; echo $?; dirs -lv; echo $?; dirs x; echo $?`,
			stdout: "2\n2\n2\n2\n",
			stderr: "bash: line 1: pushd: -m: invalid number\npushd: usage: pushd [-n] [+N | -N | dir]\n" +
				"bash: line 1: popd: +x: invalid number\npopd: usage: popd [-n] [+N | -N]\n" +
				"bash: line 1: dirs: -lv: invalid number\ndirs: usage: dirs [-clpv] [+N] [-N]\n" +
				"bash: line 1: dirs: x: invalid option\ndirs: usage: dirs [-clpv] [+N] [-N]\n"},
		{name: "DIRSTACK", script: `cd /; pushd /usr >/dev/null; echo "${DIRSTACK[@]}"`, stdout: "/usr /\n", windows: "/usr is a directory of Unix, which Windows does not have"},
		// ln of Git for Windows copies the directory, unless MSYS asks for
		// a link of Windows. On Windows, "\\" separates directories too.
		{name: "cd -P", script: `mkdir real; MSYS=winsymlinks:nativestrict ln -s real link; cd link; p=$(pwd); echo "${p##*[/\\]}"; p=$(pwd -P); echo "${p##*[/\\]}"; cd -P ../link; echo "${PWD##*[/\\]}"`,
			stdout: "link\nreal\nreal\n"},
		{name: "CDPATH", script: `mkdir -p a/b; CDPATH=$PWD/a; cd b | sed 's|.*/a[/\\]|/a/|'`, stdout: "/a/b\n"},
	})
}

// TestUmaskUlimit runs umask and ulimit.
func TestUmaskUlimit(t *testing.T) {
	check(t, []scriptTest{
		{name: "octal", script: `umask 027; umask; umask -S; umask -p`, stdout: "0027\nu=rwx,g=rx,o=\numask 0027\n"},
		{name: "symbolic", script: `umask 022; umask g+w; umask; umask a-x; umask; umask o=u; umask`,
			stdout: "0002\n0113\n0111\n"},
		{name: "X", script: `umask 077; umask g+X; umask`, stdout: "0067\n"},
		{name: "invalid", script: `umask 999; echo $?; umask q=r; echo $?`, stdout: "1\n1\n",
			stderr: "bash: line 1: umask: 999: octal number out of range\nbash: line 1: umask: `q': invalid symbolic mode operator\n"},
		{name: "file mode", script: `umask 077; : > f; ls -l f | cut -c1-10`, stdout: "-rw-------\n",
			windows: "a file of Windows has no mode bits for the umask to clear"},
		// The umask of the shell keeps the write bit of the group, which the
		// umask of the process, 022, clears. A new file gets the bit, and a
		// file that exists keeps its mode.
		{name: "file mode looser than the process", script: `umask 002; : > f; echo x >> h; ls -l f h | cut -c1-10; umask 022; : > k; ls -l k | cut -c1-10`,
			stdout:  "-rw-rw-r--\n-rw-rw-r--\n-rw-r--r--\n",
			windows: "a file of Windows has no mode bits for the umask to clear"},
		{name: "ulimit set", script: `ulimit -n 100; ulimit -n; ulimit -Sn 99; ulimit -Sn; ulimit -Hn`, stdout: "100\n99\n100\n",
			windows: "Windows has no limit of open files that ulimit can set"},
		{name: "ulimit invalid", script: `ulimit -n abc; echo $?`, stdout: "1\n", stderr: "bash: line 1: ulimit: abc: invalid number\n",
			windows: "Windows has no limit of open files that ulimit can set"},
	})
}

// TestHashKill runs hash and kill.
func TestHashKill(t *testing.T) {
	check(t, []scriptTest{
		{name: "empty", script: `hash`, stdout: "hash: hash table empty\n"},
		{name: "path", script: `hash -p /bin/sh xx; hash -t xx; hash -l; hash -r; hash`,
			stdout: "/bin/sh\nbuiltin hash -p /bin/sh xx\nhash: hash table empty\n"},
		{name: "kill errors", script: `kill -FOO 1; echo $?; kill abc; echo $?; kill; echo $?`,
			stdout: "1\n1\n2\n",
			stderr: "bash: line 1: kill: FOO: invalid signal specification\nbash: line 1: kill: `abc': not a pid or valid job spec\nkill: usage: kill [-s sigspec | -n signum | -sigspec] pid | jobspec ... or kill -l [sigspec]\n"},
		{name: "kill -0", script: `kill -0 $$; echo $?`, stdout: "0\n"},
	})
}

// TestEval runs eval.
func TestEval(t *testing.T) {
	check(t, []scriptTest{
		{name: "runs", script: `eval 'x=1; echo $x'`, stdout: "1\n"},
		{name: "line numbers", script: "echo a\neval 'echo $LINENO'", stdout: "a\n2\n"},
		{name: "syntax error", script: "eval 'a b )'; echo $?",
			stdout: "2\n", stderr: "bash: eval: line 1: syntax error near unexpected token `)'\nbash: eval: line 1: `a b )'\n"},
		{name: "return from function", script: `f() { eval 'return 4'; echo no; }; f; echo $?`, stdout: "4\n"},
	})
}

// TestUnderscoreEnvironment checks the _ that a child gets, as in bash: a
// program gets its own path, exec gets the exported _ only, and each
// command takes the export away from _.
func TestUnderscoreEnvironment(t *testing.T) {
	check(t, []scriptTest{
		// On Windows, the path is that of printenv.exe, with "\\".
		{name: "program", script: `printenv _ | sed 's|.*[/\\]||; s|\.exe$||'`, stdout: "printenv\n"},
		{name: "exec", script: `exec printenv _`, status: 1},
		{name: "exec after export", script: `export _=x; exec printenv _`, status: 1},
		{name: "exec -c", script: `exec -c printenv _`, status: 1},
	})
}

// TestEvalInteractive checks that a fatal error in eval, in an interactive
// shell, abandons only the command of eval that runs, as in bash, and that
// a subshell still ends at it.
func TestEvalInteractive(t *testing.T) {
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"HOME=" + t.TempDir()},
		Dir:    "/",
		Stdout: &stdout,
		Stderr: &stderr,
	})
	sh.SetInteractive(true)
	for _, line := range []string{
		`set -u; eval $'echo "$nosuch"\necho second'; echo "eval: $?"`,
		`(eval 'echo "$nosuch"'; echo "in the subshell"); echo "subshell: $?"`,
		`eval 'echo "$nosuch"'; echo "last: $?"`,
	} {
		if sh.RunInteractive(line + "\n") {
			t.Fatalf("the shell ended at %q", line)
		}
	}
	if got, want := stdout.String(), "second\neval: 0\nsubshell: 1\nlast: 1\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got, want := stderr.String(), strings.Repeat("bash: nosuch: unbound variable\n", 3); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

// TestInteractiveFunctionLines checks that the lines of the commands in a
// function count from the start of the function in an interactive shell,
// outside ., as ADJUST_LINE_NUMBER of bash does, for LINENO, BASH_LINENO
// and caller, and under PROMPT_COMMAND too. The output is that of bash 5.3
// with the same lines on its standard input.
func TestInteractiveFunctionLines(t *testing.T) {
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"HOME=" + t.TempDir()},
		Dir:    "/",
		Stdout: &stdout,
		Stderr: &stderr,
	})
	sh.SetInteractive(true)
	lines := []string{
		"echo start",
		"",
		"",
		"f() {\n" +
			"  echo \"a $LINENO\"\n" +
			"  (( x = LINENO )); echo \"b $x\"\n" +
			"  [[ $LINENO -gt 0 ]] && echo \"c $LINENO\"\n" +
			"  for ((i = LINENO; i < LINENO + 1; i++)); do echo \"d $i\"; done\n" +
			"  for j in $LINENO; do echo \"e $j\"; done\n" +
			"  g\n" +
			"  echo \"h ${BASH_LINENO[*]}\"\n" +
			"}",
		"g() { echo \"g $LINENO ${BASH_LINENO[*]}\"; caller; }",
		"f",
		"trap 'echo \"err $LINENO\"' ERR",
		"k() {\n  :\n  false\n}",
		"k",
		"trap - ERR",
		"PROMPT_COMMAND=g",
	}
	for _, line := range lines {
		if sh.RunInteractive(line + "\n") {
			t.Fatalf("the shell ended at %q", line)
		}
	}
	if sh.BeforePrompt() {
		t.Fatal("the shell ended in PROMPT_COMMAND")
	}
	want := "start\na 2\nb 3\nc 4\nd 5\nd 6\nd 7\nd 8\ne 9\ng 1 7 14\n7 main\nh 14\nerr 20\ng 1 22\n22 NULL\n"
	if got := stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

// TestNameRefs runs name references.
func TestNameRefs(t *testing.T) {
	check(t, []scriptTest{
		{name: "read and write", script: `t=a; declare -n r=t; echo $r; r=b; echo $t; r+=c; echo $t`, stdout: "a\nb\nbc\n"},
		{name: "chain", script: `u=v; declare -n m=u; declare -n top=m; echo $top; echo ${!top}`, stdout: "v\nu\n"},
		{name: "element", script: `a=(x y z); declare -n r='a[1]'; echo $r; r=Y; echo ${a[@]}`, stdout: "y\nx Y z\n"},
		{name: "function", script: `f() { local -n l=$1; l+=(x); }; arr=(1); f arr; declare -p arr`,
			stdout: "declare -a arr=([0]=\"1\" [1]=\"x\")\n"},
		{name: "unset through", script: `t=1; declare -n r=t; unset r; echo ${t-gone}; declare -p r`,
			stdout: "gone\ndeclare -n r=\"t\"\n"},
		{name: "unset -n", script: `t=1; declare -n r=t; unset -n r; echo $t; echo ${r-gone}`, stdout: "1\ngone\n"},
		{name: "self reference", script: `declare -n s=s; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: declare: s: nameref variable self references not allowed\n"},
		{name: "for loop", script: `declare -n r; for r in x y; do :; done; declare -p r`, stdout: "declare -n r=\"y\"\n"},
		{name: "test -R", script: `declare -n r=t; [[ -R r ]]; echo $?`, stdout: "0\n"},
	})
}

// TestFunctionsDeclare runs declare -f and -F and export -f.
func TestFunctionsDeclare(t *testing.T) {
	check(t, []scriptTest{
		{name: "declare -F", script: "g() { :; }\nf() { :; }\ndeclare -F; declare -F f", stdout: "declare -f f\ndeclare -f g\nf\n"},
		{name: "declare -f", script: "f() { echo hi; }\ndeclare -f f", stdout: "f () \n{ \n    echo hi\n}\n"},
		{name: "readonly function", script: "f() { :; }\nreadonly -f f\nf() { echo x; }\necho $?\nunset -f f; echo $?",
			stdout: "1\n1\n", stderr: "bash: line 3: f: readonly function\nbash: line 5: unset: f: cannot unset: readonly function\n"},
		{name: "export -f", script: "f() { echo hi; }\nexport -f f\ndeclare -F f; declare -pF f",
			stdout: "f\ndeclare -fx f\n"},
	})
	f := &function{}
	sh := New(Config{Name: "bash", Dir: "/", Path: "/bin/hail",
		Env: []string{"BASH_FUNC_g%%=() {  echo imported\n}"}})
	if fn := sh.funcs["g"]; fn == nil || !fn.exported {
		t.Fatalf("the function of the environment was not imported: %v", sh.funcs)
	}
	_ = f
	env := strings.Join(sh.environ(), "\n")
	if !strings.Contains(env, "BASH_FUNC_g%%=() {  echo imported\n}") {
		t.Errorf("environ() = %q, want the function g", env)
	}
}

// TestDynamicVars checks the variables that the shell computes.
func TestDynamicVars(t *testing.T) {
	check(t, []scriptTest{
		{name: "RANDOM seeded", script: `RANDOM=1; echo $RANDOM $RANDOM $RANDOM; RANDOM=42; echo $RANDOM`,
			stdout: "16807 10791 19566\n17772\n"},
		{name: "SECONDS", script: `SECONDS=10; echo $SECONDS`, stdout: "10\n"},
		{name: "BASHPID", script: `[[ $BASHPID == $$ ]]; echo $?; ( [[ $BASHPID != $$ ]]; echo $? )`, stdout: "0\n0\n"},
		{name: "system", script: `[[ -n $HOSTTYPE && -n $OSTYPE && -n $MACHTYPE && $UID == "$EUID" ]]; echo $?`, stdout: "0\n"},
		{name: "EPOCHREALTIME", script: `[[ $EPOCHREALTIME =~ ^[0-9]+\.[0-9]{6}$ ]]; echo $?`, stdout: "0\n"},
		{name: "caller", script: "f() { caller 0; echo $?; caller; }\nf", stdout: "1\n2 NULL\n"},
	})
}
