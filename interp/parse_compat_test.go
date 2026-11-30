package interp

import "testing"

// TestParseCompat runs the syntax errors and the quoting of the parser
// chain, with what bash 5.3 printed for each script on 2026-11-30.
func TestParseCompat(t *testing.T) {
	check(t, []scriptTest{
		{
			name: "a command substitution that the shell parses when it expands it",
			script: "a=4\n" +
				"echo \"${a+'$('\\'}\"; echo not run\n" +
				"echo \"s=$?\"\n" +
				"x=\"${a-'$(case x in x)'}\"\n" +
				"echo \"s=$? x=$x\"\n" +
				"read y <<EOF\n$(seq 3\nEOF\n" +
				"echo \"s=$? y=$y\"\n" +
				"cat <<EOF; echo same\n$(if)\nEOF\n" +
				"echo end",
			stdout: "s=1\ns=0 x=4\ns=1 y=\nsame\nend\n",
			stderr: "bash: command substitution: line 4: unexpected EOF while looking for matching `)'\n" +
				"bash: command substitution: line 8: unexpected EOF while looking for matching `)'\n" +
				"bash: command substitution: line 11: syntax error near unexpected token `)'\n" +
				"bash: command substitution: line 11: `if)'\n",
		},
		{
			name:   "a (( that is two subshells holds an array that does not end",
			script: "((X=([))]",
			stderr: "bash: line 1: unexpected EOF while looking for matching `)'\n",
			status: 1,
		},
		{
			name:   "a (( that is two subshells",
			script: "((echo a);echo b)\n((echo c) )\n((1+(2*3))) && echo d",
			stdout: "a\nb\nc\nd\n",
		},
		{
			name:   "the end of the input in the value of an array",
			script: "X=(a\nb",
			stderr: "bash: line 1: unexpected EOF while looking for matching `)'\n",
			status: 1,
		},
		{
			name:   "the end of the input in a ((",
			script: "echo hi\n((x\ny",
			stdout: "hi\n",
			stderr: "bash: line 2: unexpected EOF while looking for matching `)'\n",
			status: 2,
		},
		{
			name: "a \\001 in the key of an indexed array escapes the next character",
			script: "array=( [x$'\\001'z]=foo [$'x\\001yz']=bar ); declare -p array\n" +
				"array=( [$'x\\001y\\177z']=foo )",
			stdout: "declare -a array=([0]=\"bar\")\n",
			stderr: "bash: line 2: xy\u007fz: arithmetic syntax error: invalid arithmetic operator (error token is \"\u007fz\")\n",
			status: 1,
		},
		{
			name:   "a word that is no name and = before (",
			script: "declare -a ''=(a 'b c')",
			stderr: "bash: line 1: syntax error near unexpected token `('\nbash: line 1: `declare -a ''=(a 'b c')'\n",
			status: 2,
		},
		{
			name:   "the name of a function with quotes or $",
			script: "''=() { echo f; }; echo $?\n'f'() { echo f; }; echo $?\nf$x() { echo f; }; echo $?\n1=() { echo g; }; declare -F",
			stdout: "1\n1\n1\ndeclare -f 1=\n",
			stderr: "bash: line 1: `''=': not a valid identifier\nbash: line 2: `'f'': not a valid identifier\nbash: line 3: `f$x': not a valid identifier\n",
		},
		{
			name: "a brace expression after a quote in a ${...} in double quotes",
			script: "letters=( {0..9} )\necho \"${letters[\"{2..6}\"]}\"\n" +
				"echo \"${x:-\"{a,b}\"}\" \"${x:-'{a,b}'}\"\necho \"$(echo \"{1,2}\")\" \"`echo \"{1,2}\"`\"",
			stdout: "2 3 4 5 6\na b '{a,b}'\n{1,2} 1 2\n",
		},
		{
			name:   "the end of the input names the innermost compound command",
			script: "echo a; { (echo b)",
			stderr: "bash: line 2: syntax error: unexpected end of file from `{' command on line 1\n",
			status: 2,
		},
		{
			name:   "the end of the input in a pattern of case",
			script: "case x in x) {",
			stderr: "bash: line 2: syntax error: unexpected end of file from `{' command on line 1\n",
			status: 2,
		},
		{
			name:   "a backslash at the end of the input counts a line",
			script: "eval 'X() { (a)>\\'; echo $?",
			stdout: "2\n",
			stderr: "bash: eval: line 3: syntax error: unexpected end of file from `{' command on line 1\n",
		},
		{
			name:   "esac where a pattern can start ends the case",
			script: ": $(case x in esac|in) foo;; esac)",
			stderr: "bash: line 1: syntax error near unexpected token `in' while looking for matching `)'\nbash: line 1: `: $(case x in esac|in) foo;; esac)'\n",
			status: 2,
		},
		{
			name: "a declaration builtin is the name of the command as written",
			script: "v=\"a b\"\ndeclare x=$v; declare -p x\n\"declare\" y=$v; declare -p y\n\\declare z=$v; declare -p z\n" +
				"cmd=declare\n$cmd w=$v; declare -p w\ne=\n$e declare u=$v; declare -p u\nset -o posix\n" +
				"command declare b=$v\ncommand command declare c=$v\ncommand -- declare d=$v\ndeclare -p b c d",
			stdout: "declare -- x=\"a b\"\ndeclare -- y=\"a\"\ndeclare -- z=\"a\"\ndeclare -- w=\"a\"\ndeclare -- u=\"a\"\n" +
				"declare -- b=\"a b\"\ndeclare -- c=\"a b\"\ndeclare -- d=\"a\"\n",
		},
		{
			name: "a function that shadows a declaration builtin gets the name of an array",
			script: "declare() { echo \"shadow: [$*]\"; }\ndeclare a=(1 2) b=3 -A c=([k]=v) d+=(x)\nunset -f declare\n" +
				"declare -p a b c d\nlocal() { echo \"local: [$*]\"; }\nf() { local e=(1 2); declare -p e; }\nf\nunset -f local\n" +
				"export() { echo \"export: [$*]\"; }\ng() { export h=(1 2); }\ng\ndeclare -p h",
			stdout: "shadow: [a b=3 -A c d]\ndeclare -a a=([0]=\"1\" [1]=\"2\")\ndeclare -A c=([k]=\"v\" )\ndeclare -A d=([x]=\"\" )\n" +
				"local: [e]\ndeclare -a e=([0]=\"1\" [1]=\"2\")\nexport: [h]\ndeclare -a h=([0]=\"1\" [1]=\"2\")\n",
			stderr: "bash: line 4: declare: b: not found\n",
		},
		{
			name:   "more than 16 here-documents on a line",
			script: "cat <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A <<A\necho not reached",
			stderr: "bash: line 1: maximum here-document count exceeded\n",
			status: 2,
		},
	})
}
