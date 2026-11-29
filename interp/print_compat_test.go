package interp

import "testing"

// TestPrintCompat checks the printing of commands and the messages of the
// shell against what bash 5.3 prints.
func TestPrintCompat(t *testing.T) {
	check(t, []scriptTest{
		{
			name:   "declare -f prints as bash",
			script: "f() { echo a | cat; echo b &\n(( i++ )); }; declare -f f",
			stdout: "f () \n{ \n    echo a | cat;\n    echo b & (( i++ ))\n}\n",
		},
		{
			name:   "type prints a here-document after the command",
			script: "f() { cat <<EOF > /dev/null\nx\nEOF\na=1; }; type f",
			stdout: "f is a function\nf () \n{ \n    cat <<EOF > /dev/null\nx\nEOF\n\n    a=1\n}\n",
		},
		{
			name:   "export -f puts the text of bash in the environment",
			script: "m() { a & b; c; }; export -f m; printenv BASH_FUNC_m%%",
			stdout: "() {  a & b;\n c\n}\n",
		},
		{
			name:   "arithmetic for with two expressions",
			script: "for (( i=0; \"i < 3\" ))\ndo :; done; echo no",
			stderr: "bash: line 1: syntax error: arithmetic expression required\nbash: line 1: syntax error: `(( i=0; \"i < 3\" ))'\n",
			status: 2,
		},
		{
			name:   "arithmetic for with four expressions",
			script: "for ((;;;)); do :; done",
			stderr: "bash: line 1: syntax error: `;' unexpected\nbash: line 1: syntax error: `((;;;))'\n",
			status: 2,
		},
		{
			name:   "[[ with a bad unary operand",
			script: "[[ -n &",
			stderr: "bash: line 1: unexpected argument `&' to conditional unary operator\nbash: line 1: syntax error near `&'\nbash: line 1: `[[ -n &'\n",
			status: 2,
		},
		{
			name:   "[[ with no binary operator",
			script: "[[ a b ]]",
			stderr: "bash: line 1: unexpected token `b', conditional binary operator expected\nbash: line 1: syntax error near `b'\nbash: line 1: `[[ a b ]]'\n",
			status: 2,
		},
		{
			name:   "[[ with no expression",
			script: "[[ ]]",
			stderr: "bash: line 1: syntax error near `]]'\nbash: line 1: `[[ ]]'\n",
			status: 2,
		},
		{
			name:   "[[ with a new line after a word",
			script: "[[ a\n&& b ]]",
			stderr: "bash: line 1: unexpected token `newline', conditional binary operator expected\nbash: line 1: syntax error near `a'\nbash: line 1: `[[ a'\n",
			status: 2,
		},
		{
			name:   "[[ cut short by the end of the input",
			script: "[[ ( -n xx",
			stderr: "bash: line 1: unexpected token `EOF', expected `)'\nbash: line 2: syntax error: unexpected end of file from `[[' command on line 1\n",
			status: 2,
		},
		{
			name:   "[[ -t needs a number",
			script: "[[ -t X ]]; echo $?",
			stdout: "2\n",
			stderr: "bash: line 1: [[: X: integer expected\n",
		},
		{
			name:   "quoted bytes in a bracket expression of =~",
			script: `[[ "\\" =~ ["."] ]] || echo 1; [[ dog =~ ['[=d=]'].. ]] && echo 2; [[ ']' =~ [']'] ]] && echo 3`,
			stdout: "1\n2\n3\n",
		},
		{
			name:   "a here-document that ends a cut command",
			script: "(cat <<EOF\nx\nEOF)\n",
			stderr: "bash: line 3: warning: here-document at line 1 delimited by end-of-file (wanted `EOF')\n" +
				"bash: line 4: syntax error: unexpected end of file from `(' command on line 1\n",
			status: 2,
		},
		{
			name:   "a here-document left by a command substitution",
			script: "echo $(cat << EOF)\nfoo\nEOF\n",
			stdout: "foo\n",
			stderr: "bash: line 1: warning: command substitution: 1 unterminated here-document\n",
		},
		{
			name:   "set -x quotes as bash",
			script: "set -x; b=; c=$'a\\tb' g='a=~b' k='é'; echo '' $'a\\nb' a,b '^' x#",
			stdout: " a\nb a,b ^ x#\n",
			stderr: "+ b=\n+ c=$'a\\tb'\n+ g='a=~b'\n+ k=é\n+ echo '' $'a\\nb' a,b '^' x#\n",
		},
		{
			name:   "set -x prints an array as the script wrote it",
			script: "x=hi; set -x; a=( $x   \"b c\" [3]=$x ); a+=(z)",
			stderr: "+ a=($x \"b c\" [3]=$x)\n+ a+=(z)\n",
		},
		{
			name:   "set -x prints the head of case and for as written",
			script: "x=hi; set -x; case $x in *) ;; esac; for q in $x \"a b\"; do :; done",
			stderr: "+ case $x in\n+ for q in $x \"a b\"\n+ :\n+ for q in $x \"a b\"\n+ :\n",
		},
		{
			name:   "set -x traces before the redirections",
			script: "set -x; exec 4>&-; local 2>/dev/null; eval 'echo hi' >/dev/null",
			stderr: "+ exec\n+ local\n+ eval 'echo hi'\n++ echo hi\n",
		},
		{
			name:   "a command substitution over lines runs the text that bash prints again",
			script: ":\nx=$(\nnosuch2\nfor f in 1; do nosuch3; done\nnosuch4)",
			stderr: "bash: line 5: nosuch2: command not found\nbash: line 8: nosuch3: command not found\nbash: line 10: nosuch4: command not found\n",
			status: 127,
		},
		{
			name:   "select with a bad name names the line where the reading stopped",
			script: "echo a\nselect 1 in a; do :; done\nf()\n{\n  select $1 in a; do :; done\n}\nf 'a b'",
			stdout: "a\n",
			stderr: "bash: line 2: `1': not a valid identifier\nbash: line 4: `$1': not a valid identifier\n",
			status: 1,
		},
		{
			name:   "a redirection of a compound command fails on the line the shell is at",
			script: "(trap 'echo got error ERR' ERR\nwhile false; do :; done < nosuch\necho after $?)",
			stdout: "got error ERR\nafter 1\n",
			stderr: "bash: line 3: nosuch: No such file or directory\n",
		},
		{
			name:   "a job in a loop reads the input of the loop",
			script: "for x in 1 2; do { read line; echo $line; } & wait; done <<EOF\nab\ncd\nEOF",
			stdout: "ab\ncd\n",
		},
		{
			name:   "command exec keeps its redirections",
			script: "command exec 3>out; echo hi >&3; exec 3>&-; cat out",
			stdout: "hi\n",
		},
		{
			name:   "a bad descriptor named by a word",
			script: "a=42; echo x >&$a; echo x 2>&$a; echo x >&42",
			stderr: "bash: line 1: $a: Bad file descriptor\nbash: line 1: 2: Bad file descriptor\nbash: line 1: 42: Bad file descriptor\n",
			status: 1,
		},
		{
			name:   "no pattern in a redirection in POSIX mode",
			script: "set -o posix; touch r1.x; cat < r*.x",
			stderr: "bash: line 1: r*.x: No such file or directory\n",
			status: 1,
		},
		{
			name:   "the warning of a here-document names the line before its body",
			script: "cat <<EOF && grep $(\n foobar\nEOF\necho x) nofile",
			stderr: "bash: line 4: warning: here-document at line 4 delimited by end-of-file (wanted `EOF')\n" +
				"bash: line 1: foobar: command not found\nbash: line 2: EOF: command not found\ngrep: nofile: No such file or directory\n",
			status: 2,
		},
		{
			name:   "<<- with a tag that starts with a tab",
			script: "cat <<-'\tEND'\n\thello\n\tEND\necho end",
			stdout: "hello\nend\n",
		},
	})
}
