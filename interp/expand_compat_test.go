package interp

// The tests of expansion, the names of functions, start-up, $_ and history
// that the compatibility chain fixed. Each states what bash 5.3 prints.

import (
	"runtime"
	"testing"
)

// expandCompatTests are scripts of expansion, function names, $_ and
// history.
var expandCompatTests = []scriptTest{
	{name: "a function name cannot hold a quote or an expansion",
		script: "function sys$read { :; }; echo $?; 'a b c' () { :; }; echo $?; a\\=2 () { :; }; echo $?; declare -F",
		stdout: "1\n1\n1\n",
		stderr: "bash: line 1: `sys$read': not a valid identifier\n" +
			"bash: line 1: `'a b c'': not a valid identifier\n" +
			"bash: line 1: `a\\=2': not a valid identifier\n"},
	{name: "a process substitution is a function name that bash rejects",
		script: "<(:) () { echo x; }; echo $?; type '<(:)'",
		stdout: "1\n",
		stderr: "bash: line 1: `<(:)': not a valid identifier\nbash: line 1: type: <(:): not found\n",
		status: 1},
	{name: "a function name can be an assignment or digits",
		script: "function a=2 { :; }; function 11111 { :; }; declare -F",
		stdout: "declare -f 11111\ndeclare -f a=2\n"},
	{name: "the error of a function name names the line of the shell",
		script: "{\nf$x() {\n:\n}\necho\n}",
		stdout: "\n",
		stderr: "bash: line 6: `f$x': not a valid identifier\n"},
	{name: "a function cannot have the name of a special builtin in POSIX mode",
		script: "set -o posix; break() { :; }; echo after",
		stderr: "bash: line 1: `break': is a special builtin\n",
		status: 2},
	{name: "a bad function name ends a shell in POSIX mode",
		script: "set -o posix; f$x() { :; }; echo after",
		stderr: "bash: line 1: `f$x': not a valid identifier\n",
		status: 2},
	{name: "type finds a special builtin before a function in POSIX mode",
		script: "break() { echo fn; }; set -o posix; type break; type -t break; command -v break; command -V break; type -a break; break; echo $?",
		stdout: "break is a special shell builtin\nbuiltin\nbreak\nbreak is a special shell builtin\n" +
			"break is a special shell builtin\nbreak is a function\nbreak () \n{ \n    echo fn\n}\n0\n"},
	{name: "a status of 2 from return or eval does not end a shell in POSIX mode",
		script: "set -o posix; f() { var=3 return 2; }; f; echo $? $var; eval '(exit 2)'; echo $?",
		stdout: "2 3\n2\n"},
	{name: "a syntax error in eval ends a shell in POSIX mode",
		script: "set -o posix; eval 'if'; echo $?",
		stderr: "bash: eval: line 2: syntax error: unexpected end of file from `if' command on line 1\n",
		status: 2},
	{name: "return outside a function ends a shell in POSIX mode",
		script: "set -o posix; return 2; echo $?",
		stderr: "bash: line 1: return: can only `return' from a function or sourced script\n",
		status: 2},
	{name: "an assignment removes quote marks from a substring of $*",
		script: "set -- $'a\\001\\177b\\001' x; v=${*:1}; printf \"%q\\n\" \"$v\"; v=${x:-${*:1}}; printf \"%q\\n\" \"$v\"; " +
			"v=\"${*:1}\"; printf \"%q\\n\" \"$v\"; declare d=${*:1}; printf \"%q\\n\" \"$d\"; unset u; : ${u=${*:1}}; printf \"%q\\n\" \"$u\"; " +
			"a=([0]=${*:1}); printf \"%q\\n\" \"${a[0]}\"",
		stdout: "$'a\\177b x'\n$'a\\177b x'\n$'a\\001\\177b\\001 x'\n$'a\\001\\177b\\001 x'\n$'a\\177b x'\n$'a\\001\\177b\\001 x'\n"},
	{name: "an assignment removes quote marks from a substring of an array with *",
		script: "IFS=; a=($'a\\177b' x); v=${a[*]:0}; printf \"%q\\n\" \"$v\"; v=${a[@]:0}; printf \"%q\\n\" \"$v\"; v=${a[*]}; printf \"%q\\n\" \"$v\"",
		stdout: "abx\n$'a\\177b x'\n$'a\\177bx'\n"},
	{name: "set -o emacs turns on line editing for a prompt",
		script: "P='\\[\\a\\]x\\n'; printf \"%q\\n\" \"${P@P}\"; set -o emacs; printf \"%q\\n\" \"${P@P}\"; set +o vi; printf \"%q\\n\" \"${P@P}\"; " +
			"set +o emacs; printf \"%q\\n\" \"${P@P}\"; set -o vi; printf \"%q\\n\" \"${P@P}\"",
		stdout: "$'\\ax\\n'\n$'\\001\\a\\002x\\r\\n'\n$'\\001\\a\\002x\\r\\n'\n$'\\ax\\n'\n$'\\001\\a\\002x\\r\\n'\n"},
	{name: "export -n takes the export attribute from a readonly variable",
		script: "readonly x=1; export x; export -n x; echo $?; declare -p x; export BASHOPTS; export -n BASHOPTS; declare -p BASHOPTS | cut -c1-20; export -n x=2; echo $?",
		stdout: "0\ndeclare -r x=\"1\"\ndeclare -r BASHOPTS=\n1\n",
		stderr: "bash: line 1: x: readonly variable\n"},
	{name: "\\u and \\U give the old forms of UTF-8 past U+10FFFF",
		// The od of macOS pads its columns, so tr makes one form of both.
		script: "export LC_ALL=en_US.UTF-8; o() { od -An -to1 | tr -s ' \\n' ' '; echo; }; " +
			"printf '\\ud800\\U00110000\\U7fffffff\\U80000000|' | o; " +
			"x=$'\\U0010ffff\\U00200000\\U04000000'; printf %s \"$x\" | o; echo -e '\\U001fffff' | o",
		stdout: " 355 240 200 364 220 200 200 375 277 277 277 277 277 174 \n" +
			" 364 217 277 277 370 210 200 200 200 374 204 200 200 200 200 \n" +
			" 367 277 277 277 012 \n"},
	{name: "exec of a directory says that it cannot execute it",
		script: "mkdir -p sub; PATH=; exec sub; echo after",
		stderr: "bash: line 1: exec: sub: cannot execute: Is a directory\n",
		status: 126},
	{name: ". drops NUL bytes as bash does, and refuses a binary file",
		script: "printf 'echo a\\0b\\n' > f; for i in {1..257}; do printf '\\0'; done > g; for i in {1..257}; do printf 'x\\0'; done > h; " +
			"printf 'echo a\\0\\0b\\necho c\\n' > k; . ./f; echo $?; . ./g; echo $?; . ./h; echo $?; . ./k; echo $?",
		stdout: "ab\n0\n0\n126\na\n0\n",
		stderr: "bash: line 1: .: ./h: cannot execute binary file\n"},
	{name: "the POSIX mode follows POSIXLY_CORRECT",
		script: "POSIXLY_CORRECT=1 true; shopt -o posix; set -o posix; declare -p POSIXLY_CORRECT; POSIXLY_CORRECT=x; set +o posix; " +
			"declare -p POSIXLY_CORRECT; f() { local POSIXLY_CORRECT=1; shopt -o posix; }; f; shopt -o posix; POSIX_PEDANTIC=1; shopt -o posix; " +
			"shopt -s expand_aliases; POSIXLY_CORRECT=1 true; shopt expand_aliases shift_verbose",
		stdout: "posix               \toff\ndeclare -- POSIXLY_CORRECT=\"y\"\nposix               \ton\nposix               \toff\n" +
			"posix               \toff\nexpand_aliases      \ton\nshift_verbose       \toff\n",
		stderr: "bash: line 1: declare: POSIXLY_CORRECT: not found\n",
		status: 1},
	{name: "$_ starts as the name of the shell, and declare -p _ follows it",
		script: "echo \"[$_]\"; declare -p _; export _=iv; echo first last; declare -p _",
		stdout: "[bash]\ndeclare -- _=\"[bash]\"\nfirst last\ndeclare -- _=\"last\"\n"},
	{name: "COMP_WORDBREAKS holds @ while hostcomplete is on",
		script: "printf '%q\\n' \"$COMP_WORDBREAKS\"; shopt -u hostcomplete; printf '%q\\n' \"$COMP_WORDBREAKS\"; " +
			"COMP_WORDBREAKS=ab; shopt -s hostcomplete; printf '%q\\n' \"$COMP_WORDBREAKS\"",
		stdout: "$' \\t\\n\"\\'@><=;|&(:'\n$' \\t\\n\"\\'><=;|&(:'\n@ab\n"},
	{name: "set -a exports an array only in some ways",
		script: "set -a; x=1; x[1]=2; declare -p x; declare -A c=([k]=v); declare -p c; v=(a); declare -p v; declare w=(b) u=c; declare -p w u; " +
			"f() { declare l=(1); declare -p l; local -i k=(2) m=3; declare -p k m; declare -g g=(3); declare -p g; }; f; " +
			"a=(1); a=x; declare -p a; b=(1); b[0]=y; declare -p b; e=(1); e+=z; declare -p e",
		stdout: "declare -ax x=([0]=\"1\" [1]=\"2\")\ndeclare -A c=([k]=\"v\" )\ndeclare -a v=([0]=\"a\")\ndeclare -ax w=([0]=\"b\")\ndeclare -x u=\"c\"\n" +
			"declare -a l=([0]=\"1\")\ndeclare -ai k=([0]=\"2\")\ndeclare -ix m=\"3\"\ndeclare -ax g=([0]=\"3\")\n" +
			"declare -ax a=([0]=\"x\")\ndeclare -a b=([0]=\"y\")\ndeclare -ax e=([0]=\"1z\")\n"},
	{name: "an array before a command is a string in parentheses",
		script: "d=( 1   \"a  b\" [3]=y [4]+=z ) declare -p d; x=1 d=(a b) declare -p d x; f() { declare -p d; }; d=(q) f; d=() env | grep ^d=",
		stdout: "declare -x d=\"(1 a  b [3]=y [4]+=z)\"\ndeclare -x d=\"(a b)\"\ndeclare -x x=\"1\"\ndeclare -x d=\"(q)\"\nd=()\n"},
	{name: "set -x shows a quoted pattern of [[ ]] as bash quotes it",
		script: "v='a*b.c:d=e-f!g^h%i#j~k/l+m@(n|o)p[q]r?s\\t+u@v'; set -x; [[ x == \"$v\" ]]; [[ x == $v ]]; [[ x != *\"a b\"* ]]",
		stderr: "+ [[ x == a\\*b\\.c\\:d\\=e\\-f\\!g\\^h\\%i\\#j~k/l+m@\\(n\\|o\\)p\\[q\\]r\\?s\\\\t+u@v ]]\n" +
			"+ [[ x == a*b.c:d=e-f!g^h%i#j~k/l+m@(n|o)p[q]r?s\\t+u@v ]]\n+ [[ x != *a b* ]]\n"},
	{name: "a quoted hyphen or caret in a bracket expression is a member",
		script: "for x in - \"*\" a b f; do [[ $x == [a\\-\\*] ]] && echo \"1 $x\"; case $x in [a\\-\\*]) echo \"2 $x\";; esac; " +
			"[[ $x == [\"a-f\"] ]] && echo \"3 $x\"; done; [[ \"^\" == [\\^] ]] && echo 4; [[ \"b\" == [\\^a] ]] || echo 5; x=a-b^c; echo \"${x//[\\-\\^]/_}\"",
		stdout: "1 -\n2 -\n3 -\n1 *\n2 *\n1 a\n2 a\n3 a\n3 f\n4\n5\na_b_c\n"},
}

func TestExpandCompat(t *testing.T) {
	check(t, expandCompatTests)
}

// TestFileNameNotUTF8 checks a file name that is not UTF-8. Windows keeps
// its names in UTF-16, and APFS of macOS takes UTF-8 names only.
func TestFileNameNotUTF8(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the file system takes only names in Unicode")
	}
	check(t, []scriptTest{
		{name: "a file name need not be UTF-8, and an error quotes it",
			script: "p=$'5\\247@'; \"$p\"; mkdir \"$p\"; cd \"$p\" && echo in; cd ..; echo hi > \"$p/f\"; cat \"$p/f\"; cd $'x\\001'; rm -r \"$p\"",
			stdout: "in\nhi\n",
			stderr: "bash: line 1: $'5\\247@': command not found\nbash: line 1: cd: $'x\\001': No such file or directory\n"},
	})
}
