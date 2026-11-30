package interp

import "testing"

// TestOilsParseCompat runs the cases of the parser that the spec tests of
// Oils found, with what bash 5.3 printed for each script on 2026-11-30.
func TestOilsParseCompat(t *testing.T) {
	check(t, []scriptTest{
		{
			name:   "a reserved word after an assignment or a redirection is a command name",
			script: "FOO=bar for; echo $?\na=1 }; echo $?\n>/dev/null if; echo $?\nFOO=bar [[ a == a ]]; echo $?",
			stdout: "127\n127\n127\n127\n",
			stderr: "bash: line 1: for: command not found\nbash: line 2: }: command not found\nbash: line 3: if: command not found\nbash: line 4: [[: command not found\n",
		},
		{
			name:   "a } after an assignment closes no group",
			script: "{ a=1 }",
			stderr: "bash: line 2: syntax error: unexpected end of file from `{' command on line 1\n",
			status: 2,
		},
		{
			name:   "the ( of an array must touch the =",
			script: "a= (1 '2 3'); echo not run",
			stderr: "bash: line 1: syntax error near unexpected token `('\nbash: line 1: `a= (1 '2 3'); echo not run'\n",
			status: 2,
		},
		{
			name:   "${###} and ${##2} remove a pattern from $#",
			script: "set -- {1..25}; echo ${###} ${####} ${##2} ${###2} ${##} ${#}",
			stdout: "25 25 5 5 2 25\n",
		},
		{
			name:   "a subscript with brackets and blanks in it",
			script: "i=(0 1 2); a[ i[1] ]=1; a[ i[1]+i[2] ]=3; a[ a[0]=5 ]=X; declare -p a",
			stdout: "declare -a a=([0]=\"5\" [1]=\"1\" [3]=\"3\" [5]=\"X\")\n",
		},
		{
			name:   "a regular expression is one word",
			script: "[[ 'a  b' =~ (a  b) ]] && echo one\n[[ 'a b' =~ (a  b) ]] || echo two\n[[ a =~ a||b ]] && echo three\n[[ a =~ || ]] && echo four\n[[ a =~ a || b ]] && echo five",
			stdout: "one\ntwo\nthree\nfour\nfive\n",
		},
		{
			name:   "a word after the regular expression",
			script: "[[ a =~ c a ]]; echo not run",
			stderr: "bash: line 1: syntax error in conditional expression: unexpected token `a'\nbash: line 1: syntax error near `a'\nbash: line 1: `[[ a =~ c a ]]; echo not run'\n",
			status: 2,
		},
		{
			name:   "a blank in a bracket of a regular expression",
			script: "[[ a =~ [a b] ]]; echo not run",
			stderr: "bash: line 1: syntax error in conditional expression: unexpected token `b]'\nbash: line 1: syntax error near `b]'\nbash: line 1: `[[ a =~ [a b] ]]; echo not run'\n",
			status: 2,
		},
		{
			name:   "an operator after =~",
			script: "[[ ';' =~ ; ]]",
			stderr: "bash: line 1: syntax error in conditional expression: unexpected token `;'\nbash: line 1: syntax error near `;'\nbash: line 1: `[[ ';' =~ ; ]]'\n",
			status: 2,
		},
		{
			name:   "a regular expression with a character of UTF-8",
			script: "[[ μ =~ μ ]] && echo mu\n[[ xμy =~ xμ ]] && echo mu2\n[[ μ =~ \\μ ]] && echo mu3",
			stdout: "mu\nmu2\nmu3\n",
		},
		{
			name:   "${x:} is a bad substitution",
			script: "s=123; a=(1 2); echo \"${s: }|${s::}|${a[@]: }\"; echo ${s:}; echo not run",
			stdout: "123||1 2\n",
			stderr: "bash: line 1: ${s:}: bad substitution\n",
			status: 1,
		},
		{
			name:   "a # in (( )) starts no comment",
			script: "(( a = 3 + 4  # c\n)); echo \"$? [$a]\"\n(( b = 1 # 2 )); echo \"$? [$b]\"",
			stdout: "1 []\n1 []\n",
			stderr: "bash: line 2: ((: a = 3 + 4  # c\n: arithmetic syntax error: invalid arithmetic operator (error token is \"# c\n\")\nbash: line 3: ((: b = 1 # 2 : arithmetic syntax error: invalid arithmetic operator (error token is \"# 2 \")\n",
		},
		{
			name:   "a # in $(( )) starts no comment",
			script: "echo $(( 1 + 2 # c\n)); echo not run",
			stderr: "bash: line 1: 1 + 2 # c\n: arithmetic syntax error: invalid arithmetic operator (error token is \"# c\n\")\n",
			status: 1,
		},
		{
			name:   "arithmetic stops at a character that is no operator",
			script: "a=0; (( a = 5 $ )); echo \"[$a]\"\nlet 'b = 5 @'; echo \"[${b-unset}]\"\nx=0; (( x++ @ )); echo \"[$x]\"\necho $(( (1) $ ))",
			stdout: "[0]\n[unset]\n[1]\n",
			stderr: "bash: line 1: ((: a = 5 $ : arithmetic syntax error: invalid arithmetic operator (error token is \"$ \")\nbash: line 2: let: b = 5 @: arithmetic syntax error: invalid arithmetic operator (error token is \"@\")\nbash: line 3: ((: x++ @ : arithmetic syntax error: invalid arithmetic operator (error token is \"@ \")\nbash: line 4: (1) $ : arithmetic syntax error: operand expected (error token is \"$ \")\n",
			status: 1,
		},
		{
			name:   "a $'...' in arithmetic stays in single quotes",
			script: "(( i = $'3' )); echo \"[${i-unset}]\"\nfor ((i = $\"3\"; i < 5; i++)); do echo $i; done\necho $(( $'4' + 1 ))",
			stdout: "[unset]\n3\n4\n",
			stderr: "bash: line 1: ((: i = '3' : arithmetic syntax error: operand expected (error token is \"'3' \")\nbash: line 3: '4' + 1 : arithmetic syntax error: operand expected (error token is \"'4' + 1 \")\n",
			status: 1,
		},
		{
			name:   "an error of (( )) names the line of its ))",
			script: "echo hi\n(( 1 +\n2 $\n))",
			stdout: "hi\n",
			stderr: "bash: line 4: ((: 1 +\n2 $\n: arithmetic syntax error: invalid arithmetic operator (error token is \"$\n\")\n",
			status: 1,
		},
		{
			name:   "the end of the input after a redirection",
			script: "echo >",
			stderr: "bash: line 1: syntax error near unexpected token `newline'\nbash: line 1: `echo >'\n",
			status: 2,
		},
		{
			name:   "a { that starts no brace expression in a member",
			script: "echo -{a,{b}}- {a,{1...3}} {a,b}{} {a,{b} x{a,{b},c}y",
			stdout: "-a- -{b}- a {1...3} a{} b{} {a,{b} xay x{b}y xcy\n",
		},
		{
			name:   "a ` of a sequence of characters",
			script: "echo {Z..a}\necho -{Z..a}-\necho after $?",
			stdout: "Z [  ] ^ _ ` a\nafter 1\n",
			stderr: "bash: line 2: bad substitution: no closing \"`\" in `-\n",
		},
	})
}

// TestOilsArrayCompat runs the cases of arrays, of expansion and of
// variables that the spec tests of Oils found, with what bash 5.3 printed
// for each script on 2026-11-30.
func TestOilsArrayCompat(t *testing.T) {
	check(t, []scriptTest{
		{
			name:   "the indices of an array evaluate as each element is assigned",
			script: "i=1; a=([100+i++]=$((i++)) [200+i++]=$((i++))); echo ${!a[@]} / ${a[@]}\nb=([0]=1+2 [b[0]]=x [b[3]]=y); echo ${!b[@]} / ${b[@]}\nc=(old1 old2); old1=7; c+=([0]=new [c[0]]=\"${c[0]}\"); declare -p c\nset -x; declare -a d=([1+1]=y z)",
			stdout: "103 204 / 1 2\n0 3 / y x\ndeclare -a c=([0]=\"old1\" [1]=\"old2\")\n",
			stderr: "+ d=(['1+1']='y' 'z')\n+ declare -a d\n",
		},
		{
			name:   "the key of an associative array expands before its value",
			script: "i=1; declare -A A; A=([k$((i++))]=$((i++)) [k$((i++))]=$((i++))); declare -p A",
			stdout: "declare -A A=([k1]=\"2\" [k3]=\"4\" )\n",
		},
		{
			name:   "[k]+= adds to the old value in an associative array",
			script: "declare -A A=([k]=old); A=([k]=1 [k]+=2); declare -p A\nA=([j]=1 [k]+=2); declare -p A\nA+=([k]+=3 [k]+=4); declare -p A",
			stdout: "declare -A A=([k]=\"old2\" )\ndeclare -A A=([k]=\"old22\" [j]=\"1\" )\ndeclare -A A=([k]=\"old2234\" [j]=\"1\" )\n",
		},
		{
			name:   "a slice of an array whose highest index is the highest integer",
			script: "a=(1 2 3); a[0x7FFFFFFFFFFFFFFF]=x; a[0x7FFFFFFFFFFFFFFE]=y\necho \"[${a[@]: -1}] [${a[*]: -2}] [${a[@]: 4}] [${a[@]: 0x7FFFFFFFFFFFFFFF}]\"",
			stdout: "[] [] [y x] [x]\n",
		},
		{
			name:   "a slice of an associative array",
			script: "declare -A A=([one]=1); echo \"[${A[@]:0}] [${A[@]:1}] [${A[@]:2}] [${A[@]:0:0}] [${A[@]: -1}] [${A[@]: -2}] [${A[@]: -3}]\"",
			stdout: "[1] [1] [] [1] [1] [1] []\n",
		},
		{
			name:   "${!prefix*} and ${!a[*]} with an empty IFS",
			script: "x1=1 x2=2; a=(p q r); IFS=''\nprintf '[%s]' ${!x*} ${!a[*]} ${!x@} ${!a[@]} \"${!a[*]}\"; echo\nk=${!a[*]}; echo \"[$k]\"",
			stdout: "[x1x2][0 1 2][x1][x2][0][1][2][012]\n[012]\n",
		},
		{
			name:   "${!ref:-word} where ref holds a[@]",
			script: "ref='a[@]'; a=(); echo \"[${!ref:-w}]\"\na=(''); echo \"[${!ref:-w}] [${!ref:+p}]\"\nref='a[*]'; a=('' ''); IFS=; echo \"[${!ref:-w}]\"",
			stdout: "[w]\n[] [p]\n[]\n",
		},
		{
			name:   "$_ after a declaration of an array",
			script: "declare a=(1 2); echo \"[$_]\"\ndeclare -g d=(1); echo \"[$_]\"\ndeclare -a 'b=(1 2)'; echo \"[$_]\"",
			stdout: "[a]\n[d]\n[b=(1 2)]\n",
		},
		{
			name:   "local and the assignments before a function",
			script: "unlocal() { unset -v \"$1\"; }\nf() { local v=local; unlocal v; echo \"[${v-unset}]\"; }\nv=global; v=tempenv f\ng() { local v; echo \"[$v]\"; unset v; declare -p v; }\nv=tempenv g",
			stdout: "[global]\n[tempenv]\ndeclare -x v\n",
		},
		{
			name:   "local and the assignments before eval",
			script: "unlocal() { unset -v \"$1\"; }\nf() {\n  local v=local1\n  v=tempenv2 eval '\n    local v=local2\n    echo \"[$v]\"\n    (unset v; echo \"[${v-unset}]\")\n    (unlocal v; echo \"[${v-unset}]\")\n  '\n  echo \"[$v]\"\n}\nv=global; v=tempenv1 f\nh() { local v; echo \"[$v]\"; (unlocal v; echo \"[$v]\"); }\nv=tempenv eval h",
			stdout: "[local2]\n[unset]\n[local1]\n[local1]\n[tempenv]\n[tempenv]\n",
		},
		{
			name:   "export -p and readonly -p with names",
			script: "a=1; readonly -p a b; echo $?; declare -p a b\nf() { local c=1; export -p c; local -p c; }; f",
			stdout: "0\ndeclare -r a=\"1\"\ndeclare -r b\ndeclare -x c=\"1\"\n",
		},
		{
			name:   "an error of an assignment ends only the text of eval",
			script: "readonly x=1\neval 'x=2; echo in'; echo \"after $?\"\nf() { eval 'x=3'; echo \"f $?\"; }; f\neval 'a=([*]=1); echo in'; echo \"after $?\"\n(eval 'x=4; echo in'; echo out); echo \"sub $?\"",
			stdout: "after 1\nf 1\nafter 1\nsub 1\n",
			stderr: "bash: line 2: x: readonly variable\nbash: line 3: x: readonly variable\nbash: line 4: [*]=1: cannot assign to non-numeric index\nbash: line 5: x: readonly variable\n",
		},
		{
			name:   "set -e ends the shell after an assignment to a readonly variable",
			script: "set -e\nreadonly x=1\nx=2 || :\necho not run",
			stderr: "bash: line 3: x: readonly variable\n",
			status: 1,
		},
		{
			name:   "set -e ends the shell after a bad subscript",
			script: "set -e\na=(1)\necho ${a[-5]} || :\necho not run",
			stderr: "bash: line 3: a: bad array subscript\n",
			status: 1,
		},
		{
			name:   "set -e ends the shell after failglob",
			script: "set -e\nshopt -s failglob\nfor f in *.zz; do :; done || :\necho not run",
			stderr: "bash: line 3: no match: *.zz\n",
			status: 1,
		},
		{
			name:   "set -e ends the shell after a bad substitution",
			script: "set -e\necho ${x!} || :\necho not run",
			stderr: "bash: line 2: ${x!}: bad substitution\n",
			status: 1,
		},
		{
			name:   "a readonly array that a name reference names",
			script: "a=(1); readonly a; declare -n r=a; r+=(4); echo $?",
			stderr: "bash: line 1: r: readonly variable\n",
			status: 1,
		},
		{
			name:   "a pattern of ${x/pattern} with [^]]",
			script: "s='ab]c^'; echo ${s//[^]]/z} ${s/[!]]a/z} ${s#[^]]} ${s//[]]/z} ${s//[^a]/z}",
			stdout: "ab]c^ ab]c^ b]c^ abzc^ azzzz\n",
		},
	})
}
