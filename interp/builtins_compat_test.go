package interp

// The tests of this file check builtins against what bash 5.3 prints, as
// the tests of bash in tests/ show it. Each want holds the answer of the
// pinned bash for the same script.

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runScriptFile runs script as the script file ./t.sh, in dir, as bash
// runs a script that it reads from a file, and returns what it printed and
// its status. Its standard output and standard error go to the same
// buffer, as 2>&1 sends them.
func runScriptFile(t *testing.T, dir, script string, env ...string) (string, int) {
	t.Helper()
	var out bytes.Buffer
	sh := New(Config{
		Name:   "./t.sh",
		Env:    append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}, env...),
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &out,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   self,
		Script: true,
	})
	status := sh.RunString(script)
	sh.close()
	return out.String(), status
}

// scriptFileTest is a script file and what it prints on both outputs.
type scriptFileTest struct {
	name, script, want string
	// files are files to make in the directory of the test first.
	files map[string]string
	// env holds more variables of the environment.
	env []string
	// windows, when it is set, skips the test on Windows, and says why.
	windows string
}

// checkScripts runs each test as a script file in a directory of its own.
func checkScripts(t *testing.T, tests []scriptFileTest) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && tt.windows != "" {
				t.Skip(tt.windows)
			}
			dir := t.TempDir()
			for name, text := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, _ := runScriptFile(t, dir, tt.script, tt.env...)
			if got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHistoryOfAScriptAsBash checks the history of a script that turns it
// on, as histexp.tests and history.tests of bash do.
func TestHistoryOfAScriptAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			// set -o history reads HISTFILE when the session has added no
			// line yet, and set -H expands the lines of the script.
			name:   "set -o history reads the file, and set -H expands lines",
			files:  map[string]string{"hl": "echo old\n"},
			script: "HISTFILE=hl\nset -o history\nhistory -p '!!'\nset -H\n!!\necho a b\necho !$ !#\n",
			want:   "echo old\nset -H\na b\necho b echo b \nb echo b\n",
		},
		{
			// A line with an error of expansion, or with :p, does not run,
			// and does not count in the numbers of the lines.
			name:   "a failed expansion drops the line",
			script: "set -o history -H\necho e\n!e:z\n!e:gz\n!!:p\nhistory -p '!!:z'\n",
			want: "e\n./t.sh: line 3: z: unrecognized history modifier\n" +
				"./t.sh: line 3: z: unrecognized history modifier\necho e\n" +
				"./t.sh: line 3: history: !!:z: history expansion failed\n",
		},
		{
			name:   "word designators and the search of !?",
			script: "set -o history -H\nshopt a b c d 2>/dev/null\necho !shopt-1\necho !shopt*\necho x.c y.o\necho !?.o?:%:r\n",
			want: "echo shopt a\nshopt a\necho a b c d 2> /dev/null\na b c d\nx.c y.o\n" +
				"echo y\ny\n",
		},
		{
			name:   "quotes, comments and substitutions hide !",
			script: "set -o history -H\necho a\necho '!!' \"$( echo '!' )\" # !!\necho $((1+2))\necho !!:1\n",
			want:   "a\n!! !\n3\necho $((1+2))\n3\n",
		},
		{
			// bash reads the body of a here-document with no expansion.
			name:   "here-document",
			script: "set -o history -H\necho a\ncat <<EOF\n!!\nEOF\n",
			want:   "a\n!!\n",
		},
		{
			// HISTCONTROL and HISTIGNORE of the environment take effect
			// once set -o history runs.
			name:   "set -o history and HISTIGNORE of the environment",
			env:    []string{"HISTIGNORE=history*"},
			script: "set -o history\necho a\nhistory\n",
			want:   "a\n    1  echo a\n",
		},
		{
			name:   "history -d of a range out of range names its start",
			script: "set -o history\necho a\nhistory -d 16-40\nhistory -d 1-40\n",
			want: "a\n./t.sh: line 3: history: 16: history position out of range\n" +
				"./t.sh: line 4: history: 40: history position out of range\n",
		},
		{
			// A history file with timestamps, read while HISTTIMEFORMAT
			// is set, gives entries of more than one line.
			name:   "history -r with timestamps",
			files:  map[string]string{"hf": "#1\necho a\n\n\nb\n#2\n\necho c\n\n"},
			script: "HISTTIMEFORMAT=\nHISTFILE=hf\nhistory -c\nhistory -r\nhistory\n",
			want:   "    1  echo a\n\n\nb\n    2  echo c\n\n",
		},
		{
			name:   "history -r without timestamps drops blank lines",
			files:  map[string]string{"hf": "echo a\n\necho b\n"},
			script: "HISTFILE=hf\nhistory -c\nhistory -r\nhistory\n",
			want:   "    1  echo a\n    2  echo b\n",
		},
		{
			// fc -s prints a new line after a command that ends with one.
			name:   "fc -s of a here-document",
			script: "set -o history\ncat <<!\none\n!\nfc -s cat\n",
			want:   "one\ncat <<!\none\n!\n\none\n",
		},
		{
			// A number past the newest entry starts a range at the first
			// entry, and ends one at the newest, as fc_gethnum of bash.
			name:   "fc -l out of range",
			script: "set -o history\nhistory -c\necho a\necho b\nfc -l 3\nfc -l 99 1\n",
			want:   "a\nb\n1\t echo a\n2\t echo b\n1\t echo a\n",
		},
	})
}

// TestCallerAsBash checks caller, as dbg-support.tests of bash does.
func TestCallerAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			name:   "outside a function",
			script: "caller; echo $?\ncaller 0; echo $?\ncaller -z; echo $?\ncaller x; echo $?\n",
			want: "0 NULL\n0\n1\n./t.sh: line 3: caller: -z: invalid option\ncaller: usage: caller [expr]\n2\n" +
				"./t.sh: line 4: caller: x: invalid number\ncaller: usage: caller [expr]\n2\n",
		},
		{
			name:   "in functions",
			script: "f() { caller; caller 0; caller ' 1 '; }\ng() { f; }\ng\n",
			want:   "2 ./t.sh\n2 g ./t.sh\n3 main ./t.sh\n",
		},
	})
}

// TestTrapsOfFunctionsAsBash checks the traps DEBUG and RETURN around
// functions and files of ., as dbg-support.tests of bash does.
func TestTrapsOfFunctionsAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			// The traps see the line where the body starts, and a function
			// that the trap DEBUG calls runs no trap RETURN.
			name: "LINENO and the trap RETURN",
			script: "shopt -s extdebug\nd() { echo \"d $1 ${FUNCNAME[1]}\"; }\nr() { echo \"r $1 ${FUNCNAME[1]}\"; }\n" +
				"f()\n{\n  :\n}\ntrap 'd $LINENO' DEBUG\ntrap 'r $LINENO' RETURN\nf\ntrap - DEBUG RETURN\n",
			want: "d 9 main\nd 10 main\nd 5 f\nd 6 f\nd 5 f\nd 3 r\nd 3 r\nr 5 f\nd 11 main\n",
		},
		{
			// set +T turns off what shopt -s extdebug turned on.
			name:   "set +T after extdebug",
			script: "shopt -s extdebug\nset +T\nf() { :; }\ntrap 'echo d $LINENO' DEBUG\nf\ntrap - DEBUG\n",
			want:   "d 5\nd 6\n",
		},
		{
			// A file of . does not inherit the trap DEBUG without set -T,
			// and its trap RETURN runs on the line of ., outside the file.
			name:   "a file of .",
			files:  map[string]string{"s": ":\n:\n"},
			script: "trap 'echo d $LINENO' DEBUG\ntrap 'echo r $LINENO ${FUNCNAME[0]-none}' RETURN\n. ./s\ntrap - DEBUG RETURN\n",
			want:   "d 2\nd 3\nr 3 none\nd 4\n",
		},
		{
			name:   "for, case and for ((",
			script: "trap 'echo \"$LINENO: $BASH_COMMAND\"' DEBUG\nfor i in a\ndo :\ndone\ncase x in\nx) :;;\nesac\nfor (( i=0 ;\n i < 1 ; i++ )); do :; done\ntrap - DEBUG\n",
			want: "2: for i in a\n3: :\n5: case x in \n6: :\n8: ((i=0 ))\n8: ((\n i < 1 ))\n" +
				"9: :\n8: ((i++ ))\n8: ((\n i < 1 ))\n10: trap - DEBUG\n",
		},
	})
}

// TestBuiltinsAsBash checks the messages and statuses of builtins against
// bash.
func TestBuiltinsAsBash(t *testing.T) {
	checkScripts(t, []scriptFileTest{
		{
			// Too many arguments of return in a function abandon the whole
			// line that called the function.
			name:   "exit, return and break with bad arguments",
			script: "( exit x; echo in $? )\nf() { return 1 2; echo no; }\nf; echo f $?\nreturn 1 2; echo no\nfor i in 1; do break 1 2; echo no; done\necho end\n",
			want: "./t.sh: line 1: exit: x: numeric argument required\nin 2\n./t.sh: line 2: return: too many arguments\n" +
				"./t.sh: line 4: return: too many arguments\n./t.sh: line 5: break: too many arguments\nend\n",
		},
		{
			// A status of 2 from return, or from the commands that . and
			// eval run, is no error of the special builtin in POSIX mode,
			// as in func3.sub of the tests of bash. A syntax error in eval
			// is, and ends the shell.
			name: "special builtins with status 2 in POSIX mode",
			script: "set -o posix\necho '(exit 2)' > rf.sh\n. ./rf.sh; echo \"a $?\"\nf() { var=3 return 2; }; f; echo \"b $? $var\"\n" +
				"g() { eval 'return 2'; }; g; echo \"c $?\"\neval '(exit 2)'; echo \"d $?\"\neval 'if'; echo no\n",
			want: "a 2\nb 2 3\nc 2\nd 2\n./t.sh: eval: line 8: syntax error: unexpected end of file from `if' command on line 7\n",
		},
		{
			name:   "eval takes no option",
			script: "eval -i 'echo x'; echo $?\n",
			want:   "./t.sh: line 1: eval: -i: invalid option\neval: usage: eval [arg ...]\n2\n",
		},
		{
			name:   "source -p and a file that is not found",
			script: "mkdir -p d; echo 'echo in f' > d/f\n. -p d f\n. -p d nothere; echo $?\nset -o posix\ncommand . nothere; echo $?\n",
			want:   "in f\n./t.sh: line 3: .: nothere: file not found\n1\n./t.sh: line 5: .: nothere: file not found\n1\n",
		},
		{
			name:   "set in a file of . with arguments",
			files:  map[string]string{"s": "set -- m n\n"},
			script: "set -- a b\n. ./s x y\necho \"$@\"\n",
			want:   "m n\n",
		},
		{
			name:   "enable -d",
			script: "enable -d nosuch test; echo $?\n",
			want:   "./t.sh: line 1: enable: nosuch: not a shell builtin\n./t.sh: line 1: enable: test: not dynamically loaded\n1\n",
		},
		{
			name:    "popd reads nothing after --",
			windows: "the shell of the test mounts no /tmp, which main mounts on Windows (D36)",
			script:  "cd /\npushd /tmp >/dev/null\npopd -- +8\n",
			want:    "/\n",
		},
		{
			name:    "dirs -v with an index",
			windows: "the shell of the test mounts no /tmp, which main mounts on Windows (D36)",
			script:  "cd /\npushd /tmp >/dev/null\ndirs -v +1\n",
			want:    " 1  /\n",
		},
		{
			name:   "cd with a readonly PWD",
			script: "readonly PWD\ncd /; echo $?\n",
			want:   "./t.sh: line 2: PWD: readonly variable\n1\n",
		},
		{
			name:    "hash order, hits and checkhash",
			windows: "Windows reports a hashed program that is not there in another way (W63)",
			script:  "hash -p /nosuch/x cat\nhash -p /bin/sh sh\ntype -p sh >/dev/null\nhash\ncat </dev/null; echo $?\nset +o hashall\nhash -r; echo $?\n",
			want: "hits\tcommand\n   1\t/bin/sh\n   0\t/nosuch/x\n" +
				"./t.sh: line 5: /nosuch/x: No such file or directory\n127\n./t.sh: line 7: hash: hashing disabled\n1\n",
		},
		{
			name:   "type of a special builtin in POSIX mode",
			script: "set -o posix; type break\n",
			want:   "break is a special shell builtin\n",
		},
		{
			name:   "mapfile with an empty name",
			script: "mapfile '' </dev/null; echo $?\n",
			want:   "./t.sh: line 1: mapfile: empty array variable name\n2\n",
		},
		{
			name:   "read strips escaped white space at the end",
			script: "echo ' a  b\\ ' | { read x; echo \"-$x-\"; }\nreadonly b\nread a b c <<< 'a b c'; echo $?\n",
			want:   "-a  b-\n./t.sh: line 3: b: readonly variable\n2\n",
		},
		{
			name:   "read with IFS of \\t\\r\\f\\v",
			script: "IFS=$'\\t\\r\\f\\v'\nprintf '  line\\tb \\t\\r\\f\\v\\n' | { read v1 v2; echo \"[$v1] [$v2]\"; }\n",
			want:   "[  line] [b ]\n",
		},
		{
			name:   "set -e in the stages of a pipeline",
			script: "set -e\n{ false; echo no; } | cat\n! { false; echo yes; } | cat\necho end\n",
			want:   "yes\nend\n",
		},
		{
			name: "test errors",
			script: "test \\( 1 = 2; echo $?\n[ \\( 1 = 2 ]; echo $?\ntest 4 -eq 4 -a 2 -ne 5 -a 4 -ne; echo $?\n" +
				"test -t a; echo $?\ntest x -a \\( '' \\); echo $?\n",
			want: "./t.sh: line 1: test: `)' expected\n2\n./t.sh: line 2: [: `)' expected, found ]\n2\n" +
				"./t.sh: line 3: test: syntax error: `-ne' unexpected\n2\n./t.sh: line 4: test: a: integer expected\n2\n0\n",
		},
		{
			name: "printf %n, %(...)T, \\x and missing characters",
			script: "printf 'ab%n\\n' v; echo $v\nprintf 'x\\n%n' bad-var; echo\nprintf '%(abde)Z\\n' 0\n" +
				"printf '%b\\n' '\\x'\nprintf '%10'; echo $?\n",
			want: "ab\n2\nx\n./t.sh: line 2: printf: `bad-var': not a valid identifier\n\n" +
				"./t.sh: line 3: printf: warning: `Z': invalid time format specification\n%(abde)Z\n" +
				"./t.sh: line 4: printf: missing hex digit for \\x\n\\x\n./t.sh: line 5: printf: `%10': missing format character\n1\n",
		},
		{
			name: "printf in a locale of UTF-8",
			script: "LC_ALL=en_US.UTF-8\nprintf '%d\\n' \"'À\"\nprintf '[%-4.2ls]\\n' 'ಇಳಿಕೆ'\nprintf '%q\\n' $'B\\315' é\n" +
				"LC_ALL=C printf '%q\\n' é\n",
			want: "192\n[ಇಳ  ]\n$'B\\315'\né\n$'\\303\\251'\n",
		},
		{
			name:   "printf %(...)T with a zone of POSIX in summer",
			script: "TZ=EST5EDT,M3.2.0/2,M11.1.0/2 printf '%(%H %Z)T\\n' 1275250155\n",
			want:   "16 EDT\n",
		},
		{
			// bash finds nothing to remove only once it made its table.
			name:   "complete -r and compgen -V",
			script: "complete -r nosuch; echo $?\ncomplete -W x a\ncomplete -r nosuch; echo $?\ncompgen -V bad-name -b; echo $?\n",
			want: "0\n./t.sh: line 3: complete: nosuch: no completion specification\n1\n" +
				"./t.sh: line 4: compgen: `bad-name': not a valid identifier\n2\n",
		},
	})
}
