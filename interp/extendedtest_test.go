package interp

import "testing"

// TestTestBuiltin runs test and [ with the rules and the errors of bash.
func TestTestBuiltin(t *testing.T) {
	check(t, []scriptTest{
		{name: "strings", script: `test a = a; echo $?; [ a != a ]; echo $?; [ -n "" ]; echo $?; [ -z "" ]; echo $?`,
			stdout: "0\n1\n1\n0\n"},
		{name: "integers", script: `[ 1 -lt 2 ]; echo $?; test " 3 " -eq 3; echo $?`, stdout: "0\n0\n"},
		{name: "integer expected", script: `[ a -eq 1 ]; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: [: a: integer expected\n"},
		{name: "missing bracket", script: `[ 1 = 1; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: [: missing `]'\n"},
		{name: "too many arguments", script: `test a b c d e; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: test: too many arguments\n"},
		{name: "binary operator expected", script: `test a b c; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: test: b: binary operator expected\n"},
		{name: "unary operator expected", script: `test -l a; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: test: -l: unary operator expected\n"},
		{name: "parentheses", script: `test '(' a -a b ')'; echo $?; test '(' a b c; echo $?`,
			stdout: "0\n2\n", stderr: "bash: line 1: test: `)' expected, found b\n"},
		{name: "not", script: `test ! a; echo $?; test ! ! a; echo $?; test ! -n ""; echo $?`, stdout: "1\n0\n0\n"},
		{name: "and or", script: `test a -a "" -o b; echo $?`, stdout: "0\n"},
		// ln of Git for Windows copies the file, unless MSYS asks for a
		// link of Windows.
		{name: "files", script: `: > f; mkdir d; MSYS=winsymlinks:nativestrict ln -s f l; test -f f -a -d d -a -h l -a -e l; echo $?; test -s f; echo $?; test -r f; echo $?`,
			stdout: "0\n1\n0\n"},
		{name: "option", script: `set -u; test -o nounset; echo $?; test -o nosuch; echo $?`, stdout: "0\n1\n"},
		{name: "variable", script: `x=1; a=(1 2); test -v x; echo $?; test -v 'a[1]'; echo $?; test -v 'a[5]'; echo $?; test -v y; echo $?`,
			stdout: "0\n0\n1\n1\n"},
	})
}

// TestExtendedTest runs [[ ]].
func TestExtendedTest(t *testing.T) {
	check(t, []scriptTest{
		{name: "pattern", script: `[[ abc == a* ]]; echo $?; [[ abc == "a*" ]]; echo $?; [[ abc != a?c ]]; echo $?`,
			stdout: "0\n1\n1\n"},
		{name: "extglob always", script: `p='@(abc|x)'; [[ abc == $p ]]; echo $?`, stdout: "0\n"},
		// bash reads the pattern after ==, = and != with extended globs
		// on, and leaves the option off.
		{name: "extglob pattern read", script: `[[ ab == @(a|x)b && $(shopt extglob) == *off ]] && echo yes; [[ ab != !(c) ]]; echo $?; shopt -q extglob; echo $?`,
			stdout: "yes\n1\n1\n"},
		{name: "nocasematch", script: `shopt -s nocasematch; [[ ABC == abc ]]; echo $?`, stdout: "0\n"},
		{name: "regex", script: `[[ abc =~ ^a(b)(c)$ ]]; echo $? "${BASH_REMATCH[@]}"`, stdout: "0 abc b c\n"},
		{name: "regex no match", script: `[[ abc =~ z ]]; echo $? ${#BASH_REMATCH[@]}`, stdout: "1 0\n"},
		{name: "regex quoted", script: `[[ abc =~ 'a.c' ]]; echo $?; [[ a.c =~ 'a.c' ]]; echo $?`, stdout: "1\n0\n"},
		{name: "regex newline", script: `[[ $'\n' =~ . ]]; echo $?; s=$'a\nb'; [[ $s =~ ^b ]]; echo $?`, stdout: "0\n1\n"},
		{name: "regex longest", script: `[[ xabcabc =~ (abc)+ ]]; echo "${BASH_REMATCH[0]}"`, stdout: "abcabc\n"},
		// A character that is not ASCII matches itself, and a class holds
		// the letters that are not ASCII in a UTF-8 locale only, as in bash
		// 5.3 with glibc. modernish calls this DBLBRACKETERE.
		{name: "regex in UTF-8", script: "LC_ALL=C.UTF-8\n[[ ONÉ =~ ^ONÉ$ ]]; echo $?\n[[ é =~ ^[[:alpha:]]$ ]]; echo $?\n" +
			"[[ 'ñ,' =~ ^[[:punct:][:lower:]]{2}$ ]]; echo $?\n[[ Ö =~ ^[[:upper:]]$ ]]; echo $?\n[[ é =~ ^[é]$ ]]; echo $?\n" +
			"[[ ü =~ ^\\ü$ ]]; echo $?\n[[ ü =~ ^[[.ü.]]$ ]]; echo $?\n[[ ü =~ ^[^[:alpha:]]$ ]]; echo $?\nLC_ALL=C\n[[ é =~ ^[[:alpha:]]$ ]]; echo $?\n",
			stdout: "0\n0\n0\n0\n0\n0\n2\n1\n1\n", stderr: "bash: line 8: [[: invalid regular expression `^[[.ü.]]$': Invalid collation character\n"},
		{name: "invalid regex", script: `re='(b'; [[ abc =~ $re ]]; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: [[: invalid regular expression `(b': Unmatched ( or \\(\n"},
		{name: "arithmetic", script: `[[ 1+2 -eq 3 ]]; echo $?; x=4; [[ x -gt 3 ]]; echo $?`, stdout: "0\n0\n"},
		{name: "arithmetic error", script: `[[ 1 -eq 1+ ]]; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: [[: 1+: arithmetic syntax error: operand expected (error token is \"+\")\n"},
		{name: "sort", script: `[[ a < b ]]; echo $?; [[ b < a ]]; echo $?`, stdout: "0\n1\n"},
		{name: "and or not", script: `[[ -n a && ( -z "" || x ) && ! -z a ]]; echo $?`, stdout: "0\n"},
		{name: "-v", script: `a=(1); [[ -v a[0] ]]; echo $?; [[ -v a[1] ]]; echo $?`, stdout: "0\n1\n"},
		{name: "trace", script: "set -x\n[[ a == b* ]]\n[[ -n \"x y\" ]]\n[[ abc =~ ^a.c$ ]]\n",
			stdout: "", status: 0,
			stderr: "+ [[ a == b* ]]\n+ [[ -n x y ]]\n+ [[ abc =~ ^a.c$ ]]\n"},
	})
}

// TestTranslateRegex checks the translation of an extended regular
// expression into the syntax of Go, and the messages of the C library.
func TestTranslateRegex(t *testing.T) {
	for re, want := range map[string]string{
		"a.b":         `a.b`,
		"[]a]":        `[\]a]`,
		`[\]`:         `[\\]`,
		"a{2,3}":      `a{2,3}`,
		"a**":         `(?:a*)*`,
		"(a))":        `(a)\)`,
		`\<a\>`:       `\ba\b`,
		"[[:digit:]]": `[[:digit:]]`,
	} {
		got, err := translateRegex(re, false)
		if err != nil || got != want {
			t.Errorf("translateRegex(%q) = %q, %v, want %q", re, got, err, want)
		}
	}
	for re, msg := range map[string]string{
		"(a":        `Unmatched ( or \(`,
		"*a":        "Invalid preceding regular expression",
		"a{":        `Unmatched \{`,
		"a{2,1}":    `Invalid content of \{\}`,
		"[b-a]":     "Invalid range end",
		"[[:foo:]]": "Invalid character class name",
		"[a":        "Unmatched [, [^, [:, [., or [=",
		`a\`:        "Trailing backslash",
	} {
		if _, err := translateRegex(re, false); err == nil || err.Error() != msg {
			t.Errorf("translateRegex(%q) error = %v, want %q", re, err, msg)
		}
	}
	// The package regexp of Go has no back references (docs/DESIGN.md). This records
	// where they fail.
	if _, err := translateRegex(`(a)\1`, false); err != errBackReference {
		t.Errorf("a back reference gives %v, want errBackReference", err)
	}
}
