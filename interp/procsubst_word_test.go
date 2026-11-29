package interp

import "testing"

// TestProcessSubstitutionInWord runs a process substitution that follows
// the text of a word, which bash reads as part of the word. The answers
// are those of bash 5.3.
func TestProcessSubstitutionInWord(t *testing.T) {
	check(t, []scriptTest{
		{name: "argument", script: `f() { cat "${1#x}"; }; f x<(echo in-word)`, stdout: "in-word\n"},
		{name: "text after", script: `f() { [[ $1 == x/*y ]] && echo one; }; f x<(true)y`, stdout: "one\n"},
		{name: "assignment as an argument", script: `eval f=<(echo test4) "; cat \$f"`, stdout: "test4\n"},
		{name: "assignment", script: `x=a<(true)b; [[ $x == a/*b ]] && echo set`, stdout: "set\n"},
		{name: "declaration", script: `declare d=<(true); [[ $d == /* ]] && echo set`, stdout: "set\n"},
		{name: "before the name", script: `f=<(echo pre) eval 'cat $f'`, stdout: "pre\n"},
		{name: "write", script: `f() { echo out >"${1#x}"; }; f x>(cat); wait $!`, stdout: "out\n"},
		{name: "for", script: `for f in x<(echo loop); do cat "${f#x}"; done`, stdout: "loop\n"},
		{name: "case", script: `case x<(:) in x/*) echo match;; esac`, stdout: "match\n"},
		{name: "in quotes", script: `echo "a<(true)" "${u:-<(true)}"`, stdout: "a<(true) <(true)\n"},
		{name: "in a default", script: `f() { cat "$1"; }; f ${u:-<(echo dflt)}`, stdout: "dflt\n"},
		{name: "descriptor closes after the command", script: `true x<(:); echo x >&63`,
			stderr: "bash: line 1: 63: Bad file descriptor\n", status: 1},
	})
}
