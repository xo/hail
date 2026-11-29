package interp

import (
	"os"
	"path/filepath"
	"testing"
)

// readTests are scripts that show that the shell reads one complete command
// at a time, as bash does, and runs it before it reads the next (W28).
// brush reads the whole program first. bash 5.3 gave each answer.
var readTests = []scriptTest{
	{name: "late syntax error", script: "echo one\necho two\nif then\necho never\n", stdout: "one\ntwo\n", stderr: "bash: line 3: syntax error near unexpected token `then'\nbash: line 3: `if then'\n", status: 2},
	{name: "exit before a syntax error", script: "echo one\nexit 3\nif then fi )\n", stdout: "one\n", stderr: "", status: 3},
	{name: "an error runs nothing of its line", script: "echo a; echo b; )\necho c\n", stdout: "", stderr: "bash: line 1: syntax error near unexpected token `)'\nbash: line 1: `echo a; echo b; )'\n", status: 2},
	{name: "error in a long construct", script: "echo a\nif true; then\n  echo b\n  )\nfi\n", stdout: "a\n", stderr: "bash: line 4: syntax error near unexpected token `)'\nbash: line 4: `  )'\n", status: 2},
	{name: "here-document with its command", script: "cat <<EOF; echo $LINENO\nbody $LINENO\nEOF\necho $LINENO\n", stdout: "body 1\n1\n4\n", stderr: "", status: 0},
	{name: "LINENO and BASH_LINENO", script: "echo $LINENO\nf() {\n  echo in f $LINENO ${BASH_LINENO[0]}\n}\n\nf\necho $LINENO\n", stdout: "1\nin f 3 6\n7\n", stderr: "", status: 0},
	{name: "unterminated quote names its line", script: "echo start\necho \"a\nb\n", stdout: "start\n", stderr: "bash: line 2: unexpected EOF while looking for matching `\"'\n", status: 2},
	{name: "unterminated backquote names its line", script: "echo start\necho `a\nb\n", stdout: "start\n", stderr: "bash: line 2: unexpected EOF while looking for matching ``'\n", status: 2},
	{name: "here-document at the end names the last line", script: "echo a\ncat <<EOF\nl1\nl2\n", stdout: "a\nl1\nl2\n", stderr: "bash: line 4: warning: here-document at line 2 delimited by end-of-file (wanted `EOF')\n", status: 0},
	{name: "error in a sourced file names the file", script: "printf 'echo s $LINENO\\nfi\\necho not\\n' > s.sub\n. ./s.sub\necho after $?\n", stdout: "s 1\nafter 2\n", stderr: "./s.sub: line 2: syntax error near unexpected token `fi'\n./s.sub: line 2: `fi'\n", status: 0},
	{name: "eval reads one command at a time", script: "eval 'echo e1\necho e2 $LINENO\nif'\necho after $?\n", stdout: "e1\ne2 2\nafter 2\n", stderr: "bash: eval: line 4: syntax error: unexpected end of file from `if' command on line 3\n", status: 0},
	{name: "extglob takes effect from the next command", script: "shopt -s extglob\necho @(a|b)\n", stdout: "@(a|b)\n", stderr: "", status: 0},
}

// aliasTests are scripts that show that the shell expands an alias while it
// reads a command, as bash does (W24). brush expands an alias when it runs
// a simple command. bash 5.3 gave each answer.
var aliasTests = []scriptTest{
	{name: "same line and next line", script: "shopt -s expand_aliases\nalias e=echo; e same\ne next\n", stdout: "next\n", stderr: "bash: line 2: e: command not found\n", status: 0},
	{name: "trailing blank", script: "shopt -s expand_aliases\nalias cmd='echo ' other='replaced ' otherother=also-replaced\ncmd other otherother\n", stdout: "replaced also-replaced\n", stderr: "", status: 0},
	{name: "start of a construct", script: "shopt -s expand_aliases\nalias begin='if true; then'\nbegin echo yes; fi\n", stdout: "yes\n", stderr: "", status: 0},
	{name: "quoting stops expansion", script: "shopt -s expand_aliases\nalias e=echo\n\\e a; \"e\" b; e'' c; e d\n", stdout: "d\n", stderr: "bash: line 3: e: command not found\nbash: line 3: e: command not found\nbash: line 3: e: command not found\n", status: 0},
	{name: "function body read with its definition", script: "shopt -s expand_aliases\nalias e=echo; f() { e hi; }; f\nf\n", stdout: "", stderr: "bash: line 2: e: command not found\nbash: line 2: e: command not found\n", status: 127},
	{name: "command substitution reads at run time", script: "shopt -s expand_aliases\nalias e=echo; echo $(e hi)\n", stdout: "hi\n", stderr: "", status: 0},
	{name: "command substitution reads a command at a time", script: "shopt -s expand_aliases\nalias e=echo\nx=$(alias e=printf\ne '%s-' a b); echo $x\n", stdout: "a-b-\n", stderr: "", status: 0},
	{name: "eval", script: "shopt -s expand_aliases\neval 'alias e=echo; e one'\neval 'alias f=echo\nf two'\n", stdout: "two\n", stderr: "bash: line 2: e: command not found\n", status: 0},
	{name: "case patterns", script: "shopt -s expand_aliases\nalias e=echo\ncase e in e) e matched;; esac\n", stdout: "matched\n", stderr: "", status: 0},
	{name: "new line in an alias", script: "shopt -s expand_aliases\nalias nl=$'echo a\\n'\nnl b\n", stdout: "a\n", stderr: "bash: line 3: b: command not found\n", status: 127},
	{name: "here-document in an alias", script: "shopt -s expand_aliases\nalias h='cat <<EOF'\nh\nbody\nEOF\necho after\n", stdout: "body\nafter\n", stderr: "", status: 0},
	{name: "two aliases that name each other", script: "shopt -s expand_aliases\nalias a=b b=a\na\n", stdout: "", stderr: "bash: line 3: a: command not found\n", status: 127},
	{name: "alias of itself", script: "shopt -s expand_aliases\nalias echo='echo x'\necho y\n", stdout: "x y\n", stderr: "", status: 0},
	{name: "off in a script", script: "alias e=echo\ne x\ntype e\necho $?\n", stdout: "1\n", stderr: "bash: line 2: e: command not found\nbash: line 3: type: e: not found\n", status: 0},
	{name: "turned off on the line that runs", script: "shopt -s expand_aliases\nalias e=echo\nshopt -u expand_aliases; e x\ne y\n", stdout: "x\n", stderr: "bash: line 4: e: command not found\n", status: 127},
	{name: "alias defined by a function", script: "shopt -s expand_aliases\nf() { alias g=echo; }\nf; g same\ng next\n", stdout: "next\n", stderr: "bash: line 3: g: command not found\n", status: 0},
	{name: "after an assignment and a redirection", script: "shopt -s expand_aliases\nalias e=echo\nx=1 e a\n2>/dev/null e b\nx=1 2>/dev/null e c\n", stdout: "a\nb\n", stderr: "", status: 127},
	{name: "reserved word as an alias", script: "shopt -s expand_aliases\nalias myalias=if\nmyalias true; then echo t; fi\n", stdout: "t\n", stderr: "", status: 0},
	{name: "posix mode keeps reserved words", script: "set -o posix\nshopt -s expand_aliases\nalias if=echo\nif true; then echo t; fi\n", stdout: "t\n", stderr: "", status: 0},
	{name: "no alias in a pattern of [[ ]]", script: "shopt -s expand_aliases\nalias foo=bar\n[[ foo == bar ]]; echo $?\n", stdout: "1\n", stderr: "", status: 0},
	{name: "alias with a trailing blank that names itself", script: "shopt -s expand_aliases\nalias a='a '\na a a\n", stdout: "", stderr: "bash: line 3: a: command not found\n", status: 127},
}

func TestReadOneCommandAtATime(t *testing.T) {
	check(t, readTests)
}

func TestAliasWhileReading(t *testing.T) {
	check(t, aliasTests)
}

// TestReadAndAliasAgainstBash runs the scripts of readTests and aliasTests
// under bash 5.3, when it is on the path, and checks that bash still gives
// the answers of the tests. The shell runs bash, with the script as its
// standard input, as hail runs the script.
func TestReadAndAliasAgainstBash(t *testing.T) {
	if !bashOnPath() {
		t.Skip("bash is not on the path")
	}
	if got := run(t, t.TempDir(), "bash -c 'echo ${BASH_VERSINFO[0]}.${BASH_VERSINFO[1]}'", ""); got.stdout != "5.3\n" {
		t.Skipf("bash on the path is %q, not 5.3", got.stdout)
	}
	for _, tt := range append(append([]scriptTest(nil), readTests...), aliasTests...) {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, t.TempDir(), "bash", tt.script)
			if got.stdout != tt.stdout || got.stderr != tt.stderr || got.status != tt.status {
				t.Errorf("bash gave %q, %q, status %d; the test wants %q, %q, status %d",
					got.stdout, got.stderr, got.status, tt.stdout, tt.stderr, tt.status)
			}
		})
	}
}

// bashOnPath returns true if a file named bash is in a folder of PATH.
func bashOnPath() bool {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		if fi, err := os.Stat(filepath.Join(dir, "bash")); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}
