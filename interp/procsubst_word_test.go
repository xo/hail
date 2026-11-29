package interp

import "testing"

// TestProcessSubstitutionInWord runs a process substitution that follows
// the text of a word, which bash reads as part of the word. The answers
// are those of bash 5.3. On Windows the name is a path such as
// C:\Users\me\x (D12), so a pattern takes either form of an absolute path.
func TestProcessSubstitutionInWord(t *testing.T) {
	check(t, []scriptTest{
		{name: "argument", script: `f() { cat "${1#x}"; }; f x<(echo in-word)`, stdout: "in-word\n"},
		{name: "text after", script: `f() { [[ $1 =~ ^x([A-Z]:)?[/\\].*y$ ]] && echo one; }; f x<(true)y`, stdout: "one\n"},
		{name: "assignment as an argument", script: `eval f=<(echo test4) "; cat \$f"`, stdout: "test4\n",
			windows: `the name of the file holds "\", which eval reads as a quote`},
		{name: "assignment", script: `x=a<(true)b; [[ $x =~ ^a([A-Z]:)?[/\\].*b$ ]] && echo set`, stdout: "set\n"},
		{name: "declaration", script: `declare d=<(true); [[ $d =~ ^([A-Z]:)?[/\\] ]] && echo set`, stdout: "set\n"},
		{name: "before the name", script: `f=<(echo pre) eval 'cat $f'`, stdout: "pre\n"},
		{name: "write", script: `f() { echo out >"${1#x}"; }; f x>(cat); wait $!`, stdout: "out\n"},
		{name: "for", script: `for f in x<(echo loop); do cat "${f#x}"; done`, stdout: "loop\n"},
		{name: "case", script: "shopt -s extglob\ncase x<(:) in x@(/|?:[/\\\\])*) echo match;; esac", stdout: "match\n"},
		{name: "in quotes", script: `echo "a<(true)" "${u:-<(true)}"`, stdout: "a<(true) <(true)\n"},
		{name: "in a default", script: `f() { cat "$1"; }; f ${u:-<(echo dflt)}`, stdout: "dflt\n"},
		// A process substitution that starts a word is one word with the
		// text that touches it (W41).
		{name: "text after one that starts a word", script: `f() { [[ $1 =~ ^([A-Z]:)?[/\\].*x$ ]] && echo one; }; f <(true)x`, stdout: "one\n"},
		{name: "two in one word", script: `set -- <(true)<(true); echo $#`, stdout: "1\n"},
		{name: "element of an array", script: `a=(<(true) b); [[ ${a[0]} =~ ^([A-Z]:)?[/\\] ]] && echo set; echo ${#a[@]}`, stdout: "set\n2\n"},
		{name: "descriptor closes after the command", script: `true x<(:); echo x >&63`,
			stderr: "bash: line 1: 63: Bad file descriptor\n", status: 1},
	})
}
