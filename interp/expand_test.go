package interp

import "testing"

// The tests of this file give the output of bash 5.3 for each script,
// checked against bash 5.3 on 2026-11-28.

// arrayTests are scripts with arrays.
var arrayTests = []scriptTest{
	{name: "indexed", script: `a=(x "y z" ""); echo ${#a[@]} "${a[1]}" "${a[-2]}"; declare -p a`,
		stdout: "3 y z y z\ndeclare -a a=([0]=\"x\" [1]=\"y z\" [2]=\"\")\n"},
	{name: "sparse", script: `a[5]=b; a[1]=a; a+=(c); echo "${!a[@]}"; declare -p a`,
		stdout: "1 5 6\ndeclare -a a=([1]=\"a\" [5]=\"b\" [6]=\"c\")\n"},
	{name: "element append", script: `a=(1 2); a[1]+=x; a+=([0]+=y); declare -p a`,
		stdout: "declare -a a=([0]=\"1y\" [1]=\"2x\")\n"},
	{name: "element append in the value", script: `a=([0]=1 [0]+=2 [3]+=x); declare -A m=([k]=v); m+=([k]+=w [j]+=u); declare -p a m`,
		stdout: "declare -a a=([0]=\"12\" [3]=\"x\")\ndeclare -A m=([k]=\"vw\" [j]=\"u\" )\n"},
	{name: "scalar to array", script: `x=1; x[2]=3; declare -p x; echo "${x[@]}"`,
		stdout: "declare -a x=([0]=\"1\" [2]=\"3\")\n1 3\n"},
	{name: "negative set", script: `a=(1 2 3); a[-1]=z; echo "${a[*]}"`, stdout: "1 2 z\n"},
	// bash reads the subscript of an assignment as one piece of the word.
	{name: "subscript with blanks", script: `a[7 + 8]="test 2"; c[(1)]=x; b=([1 + 1]=y); declare -A m; m[a b]=1; echo a[1 2]; declare -p a b c m`,
		stdout: "a[1 2]\ndeclare -a a=([15]=\"test 2\")\ndeclare -a b=([2]=\"y\")\ndeclare -a c=([1]=\"x\")\ndeclare -A m=([\"a b\"]=\"1\" )\n"},
	{name: "array after a name that takes none", script: "echo a=(1 2)\necho no", status: 2,
		stderr: "bash: line 1: syntax error near unexpected token `('\nbash: line 1: `echo a=(1 2)'\n"},
	{name: "bad negative set", script: "a=(1 2 3); a[-4]=x; echo same\necho next $?",
		stdout: "next 1\n", stderr: "bash: line 1: a[-4]: bad array subscript\n"},
	{name: "bad negative read", script: `a=(1 2 3); echo "[${a[-4]}]" $?`,
		stdout: "[] 0\n", stderr: "bash: line 1: a: bad array subscript\n"},
	{name: "unset element", script: `a=(1 2 3); unset 'a[1]' 'a[-1]'; declare -p a; unset 'a[@]'; declare -p a`,
		stdout: "declare -a a=([0]=\"1\")\ndeclare -a a=()\n"},
	{name: "associative order", script: `declare -A A=([x]=1 [y]=2 [z]=3 [hello]=4 [world]=5 [a]=6 [b]=7 [abc]=8); echo "${!A[@]}"; declare -p A`,
		stdout: "z y hello x b a world abc\ndeclare -A A=([z]=\"3\" [y]=\"2\" [hello]=\"4\" [x]=\"1\" [b]=\"7\" [a]=\"6\" [world]=\"5\" [abc]=\"8\" )\n"},
	{name: "associative pairs", script: `declare -A B=(k1 v1 k2 v2 k3); declare -p B`,
		stdout: "declare -A B=([k1]=\"v1\" [k2]=\"v2\" [k3]=\"\" )\n"},
	{name: "associative keys", script: `declare -A A; k="a b"; A[$k]=1; A[x]+=2; A[x]+=3; echo "${A[a b]} ${A[x]}"`,
		stdout: "1 23\n"},
	{name: "array read before assignment", script: `a=(1 2); a=(0 "${a[@]}"); echo "${a[@]}"`, stdout: "0 1 2\n"},
	{name: "quoted compound", script: `X='a b'; declare -a arr='(${X} c)'; declare -p arr`,
		stdout: "declare -a arr=([0]=\"a\" [1]=\"b\" [2]=\"c\")\n"},
	{name: "convert errors", script: "declare -A A; declare -a A\na=(1); declare -A a",
		stderr: "bash: line 1: declare: A: cannot convert associative to indexed array\nbash: line 2: declare: a: cannot convert indexed to associative array\n", status: 1},
	{name: "local array", script: `f() { local -a l=(1 2); declare -p l; }; f; declare -p l`,
		stdout: "declare -a l=([0]=\"1\" [1]=\"2\")\n", stderr: "bash: line 1: declare: l: not found\n", status: 1},
	{name: "attributes", script: `declare -i i=1+2; i+=3; declare -l l=ABC; declare -u u=abc; declare -c c=hELLO; declare -p i l u c`,
		stdout: "declare -i i=\"6\"\ndeclare -l l=\"abc\"\ndeclare -u u=\"ABC\"\ndeclare -c c=\"Hello\"\n"},
	{name: "integer array", script: `declare -ai n=(1+1 2*3); declare -p n`,
		stdout: "declare -ai n=([0]=\"2\" [1]=\"6\")\n"},
	{name: "readonly array", script: "readonly -a r=(1); r[1]=2\necho $?",
		stdout: "1\n", stderr: "bash: line 1: r: readonly variable\n"},
	{name: "unset local", script: `v=g; f() { local v=l; unset v; echo "[${v-unset}]"; }; f; echo $v`,
		stdout: "[unset]\ng\n"},
	{name: "PIPESTATUS", script: `false | true; echo "${PIPESTATUS[*]}"; ! false; echo "${PIPESTATUS[@]}"`,
		stdout: "1 0\n1\n"},
	{name: "BASH_VERSINFO", script: `echo "${BASH_VERSINFO[0]}.${BASH_VERSINFO[1]} ${#BASH_VERSINFO[@]}"`,
		stdout: "5.3 6\n"},
	{name: "FUNCNAME", script: "f() { echo \"${FUNCNAME[*]}|${BASH_LINENO[*]}\"; }\ng() { f; }\ng\necho \"[${FUNCNAME[*]}]\"",
		stdout: "f g|2 3\n[]\n"},
}

func TestArrays(t *testing.T) {
	check(t, arrayTests)
}

// expansionTests are scripts with the expansions of W7.
var expansionTests = []scriptTest{
	{name: "default and assign", script: `echo ${u:-d} ${u-} "${u:=x y}"; echo $u`, stdout: "d x y\nx y\n"},
	{name: "error", script: "echo ${u:?no u}; echo not", stderr: "bash: line 1: u: no u\n", status: 1},
	{name: "alternative", script: `x=1; echo "${x:+alt}" "[${u:+alt}]"`, stdout: "alt []\n"},
	{name: "length", script: `x=hello; set -- a b c; echo ${#x} ${#@} ${#}`, stdout: "5 3 3\n"},
	{name: "remove", script: `y=a.b.c; echo ${y%.*} ${y%%.*} ${y#*.} ${y##*.}`, stdout: "a.b a b.c c\n"},
	{name: "substring", script: `x=abcdef; echo ${x:2} ${x: -2} ${x:1:3} ${x:1:-1}`, stdout: "cdef ef bcd bcde\n"},
	{name: "substring error", script: "x=abc; echo ${x:2:-2}; echo same\necho next",
		stdout: "next\n", stderr: "bash: line 1: -2: substring expression < 0\n"},
	// An error of the arithmetic names the parameter, as new-exp.tests of
	// the tests of bash checks.
	{name: "substring arithmetic error", script: "x=abc; echo ${x:1+}\nset -- abc; echo ${1:1:2+}\na=(abc); echo ${a[@]:1/0}",
		stderr: "bash: line 1: x: 1+: arithmetic syntax error: operand expected (error token is \"+\")\n" +
			"bash: line 2: 1: 2+: arithmetic syntax error: operand expected (error token is \"+\")\n" +
			"bash: line 3: a[@]: 1/0: division by 0 (error token is \"0\")\n", status: 1},
	{name: "replace", script: `x=abcabc; echo ${x/b/X} ${x//b/X} ${x/#a/X} ${x/%c/X} ${x//b/<&>}`,
		stdout: "aXcabc aXcaXc Xbcabc abcabX a<b>ca<b>c\n"},
	{name: "case", script: `m=aBc; echo ${m^} ${m^^} ${m,} ${m,,} ${m~} ${m~~}`, stdout: "ABc ABC aBc abc ABc AbC\n"},
	{name: "transform", script: `x="it's"; a=(1 2); echo ${x@Q} "${a[@]@Q}" ${x@U} "${a@a}" "${x@A}"`,
		stdout: "'it'\\''s' '1' '2' IT'S a x='it'\\''s'\n"},
	{name: "indirect", script: `x=y; y=5; a=(p q); n='a[1]'; echo ${!x} ${!n} ${!a*}`, stdout: "5 q a\n"},
	{name: "bad substitution", script: "echo ${x!}; echo same\necho next $?",
		stdout: "next 1\n", stderr: "bash: line 1: ${x!}: bad substitution\n"},
	{name: "last background job", script: "echo \"[${!-none}]\"; true & wait; [ \"${!}\" = \"$!\" ] && echo same; echo ${!:+set}",
		stdout: "[none]\nsame\nset\n"},
	{name: "nested bad substitution", script: "x=1; echo ${x:-${y!}}; echo ${u:-${y!}}; echo same\necho next $?",
		stdout: "1\nnext 1\n", stderr: "bash: line 1: ${y!}: bad substitution\n"},
	{name: "unquoted array with IFS", script: `IFS=:; a=("" 2 ""); set -- ${a[@]}; echo $#`, stdout: "2\n"},
	{name: "braces", script: `echo a{b,c}d {1..10..3} {01..3} {z..x} x{,y}`, stdout: "abd acd 1 4 7 10 01 02 03 z y x x xy\n"},
	{name: "tilde", script: `HOME=/h; OLDPWD=/o; x=~:~/b; echo ~ ~/x ~- $x a:~`, stdout: "/h /h/x /o /h:/h/b a:~\n"},
	{name: "glob", script: "touch b.txt a.txt .h.txt; echo *.txt; echo .*.txt; echo nomatch*; set -f; echo *.txt",
		stdout: "a.txt b.txt\n.h.txt\nnomatch*\n*.txt\n"},
	{name: "case patterns", script: `for w in abc x.go '*'; do case $w in a*) echo A;; *.go) echo GO;; \*) echo STAR;; esac; done`,
		stdout: "A\nGO\nSTAR\n"},
	// The answers of bash 5.3 for the length of a special parameter, and
	// the forms near it that are bad substitutions.
	{name: "length of $- and $?", script: "set --; x=$-; [ ${#-} = ${#x} ] && echo same; false; echo ${#?} ${#-x}; echo ${#%}; echo same\necho ${#/}\necho ${#^x}",
		stdout: "same\n1 0\n", stderr: "bash: line 1: ${#%}: bad substitution\nbash: line 2: ${#/}: bad substitution\nbash: line 3: ${#^x}: bad substitution\n", status: 1},
	// In the POSIX mode, a "'" in ${x+word} in double quotes is text.
	{name: "quote in POSIX mode", script: "set -o posix\necho \"${IFS+'}'z}\" \"foo ${IFS+'bar} baz\"; x=ab; echo \"${x#'a'}\"",
		stdout: "''z} foo 'bar baz\nb\n"},
	// An indirect expansion of a parameter that is not set is not set. Of
	// a variable that does not exist, it is an error.
	{name: "indirect of unset", script: "set --; echo \"[${!*}][${!@}][${!9:-n}]\"; declare d; a=(); echo \"[${!d}][${!a[1]-z}][${!a[@]-DEF}][${!a[*]+ALT}]\"\necho ${!nosuch[@]-x}\necho ${!nosuch}\nset -u; x=nosuch; echo ${!x#a}",
		stdout: "[][][n]\n[][z][DEF][]\n", status: 1,
		stderr: "bash: line 2: nosuch[@]: invalid indirect expansion\nbash: line 3: nosuch: invalid indirect expansion\nbash: line 4: !x: unbound variable\n"},
	// An unquoted $* in a pattern keeps its pattern characters, and so
	// does the first character of IFS that joins its fields.
	{name: "unquoted $* in a pattern", script: `set a c; IFS=?; foo=abcd; echo "${foo#$*}" ${foo#$*} ${foo#"$*"}`,
		stdout: "d d abcd\n"},
	// Double quotes that hold a "$@" with no parameters make no field when
	// the rest of what they hold expands to nothing too.
	{name: "empty $@ in quotes", script: `n() { echo -n "$# "; }; set --; e=; n "$e$@"; n "$(true)$@"; n "$*$@"; n "$e""$@"; n "$((0))$@"; set -- ""; n "${@:+x}"; echo`,
		stdout: "0 0 0 1 1 1 \n"},
	// An unquoted $* with an empty IFS makes the word split on spaces, and
	// text that expands while IFS is empty is not split.
	{name: "unquoted $* with an empty IFS", script: `set -f -- a b c; unset IFS; printf "<%s> " ${*}${IFS=}${*}${IFS:=-}"${*}"; echo; x="p q"; IFS=; printf "<%s>" $x${IFS=" "}; echo`,
		stdout: "<a> <b> <ca> <b> <c-a-b-c> \n<p q>\n"},
	// A message that expands to nothing is still the message of ${x:?}.
	{name: "empty message", script: `e=; (: ${u:?$e}); (: ${u:?})`,
		stderr: "bash: line 1: u: \nbash: line 1: u: parameter null or not set\n", status: 1},
	// In the unquoted word of ${x:-word}, with an IFS that does not start
	// with a space, the values of $@ are not split, and spaces join them.
	{name: "unquoted $@ in a word with IFS", script: `set -- "p  q" r "" c; IFS=:; f() { printf "<%s>" "$@"; echo; }; f ${u:-$@} ${1:+x$@y}; IFS=": "; f ${u:-$@}`,
		stdout: "<p  q r  c><xp  q r  cy>\n<p  q><r><><c>\n"},
	// The transformations @A and @a of the positional parameters, of
	// arrays with no element, and of an indirection through an array.
	{name: "transform @A and @a", script: `f() { printf "<%s>" "$@"; echo; }; set --; f "${@@A}"; set -- a "b c"; f "${@@A}" "${*@A}"; B=(); f "${B[@]@A}"; declare -lr V; f "${V[@]@a}"; a=(); f "${a[@]@a}"; V4=(aaa bbb); n=V4; f ${!n[@]@Q}; set -u; declare -a foo=([1]=one); f ${foo@a} "${foo@A}"`,
		stdout: "<>\n<set><--><'a'><'b c'><set -- 'a' 'b c'>\n<declare><-a><B=()>\n<rl>\n<>\n<'aaa'>\n<a><declare -a foo>\n"},
	// A pattern that matches an empty value replaces it. A "/" that starts
	// the pattern of ${x//pattern} is a part of it. A ":" that ends a "?"
	// does not end the offset of ${x:offset}. The message of a negative
	// length names the length as the word writes it.
	{name: "replacement and substring", script: `var=; a=/a; s=abcdefgh; j=4; echo "${var/*/x}" "${var//*/x}" "[${var/x*/y}]" "/${a///a/}" ${s:j?1:0:j}; y=-9; echo ${s:0:y}`,
		stdout: "x x [] / bcde\n", stderr: "bash: line 1: y: substring expression < 0\n", status: 1},
	// In the POSIX mode, a bad substitution and an error of $((...)) end
	// the shell, but not in a redirection. An error in a subscript does
	// not.
	{name: "fatal errors in POSIX mode", script: "set -o posix\na=(1); echo ${a[1/0]}; echo same\ncat < $((1/0))\necho next\necho $((1/0))\necho not",
		stdout: "next\n", status: 1,
		stderr: "bash: line 2: 1/0: division by 0 (error token is \"0\")\nbash: line 3: 1/0: division by 0 (error token is \"0\")\nbash: line 5: 1/0: division by 0 (error token is \"0\")\n"},
	// ${ref@A} of a name reference names the variable that it refers to.
	{name: "transform @A of a name reference", script: `target=hello; declare -n ref=target rr=ref; arr=(1 2); declare -n r2=arr; echo "${ref@A}" "${rr@A}" "${r2[@]@A}"`,
		stdout: "target='hello' target='hello' declare -a arr=([0]=\"1\" [1]=\"2\")\n"},
	// Outside the POSIX mode, bash expands a tilde after the "=" of a word
	// that has the form of an assignment, and after a ":" in it.
	{name: "tilde after =", script: "HOME=/h; echo y=~ a=b:~ a={~,b}; for x in y=~; do echo $x; done; builtin export z=~/z; echo $z; set -o posix; echo y=~; for x in y=~; do echo $x; done",
		stdout: "y=/h a=b:/h a=~ a=b\ny=/h\n/h/z\ny=~\ny=~\n"},
}

func TestExpansions(t *testing.T) {
	check(t, expansionTests)
}

// arithTests are scripts with arithmetic.
var arithTests = []scriptTest{
	{name: "expansion", script: `x=3; echo $((x * 2 + 1)) $[x+1] $(( "$x" ** 2 ))`, stdout: "7 4 9\n"},
	{name: "command", script: "(( 1 )); echo $?; (( 0 )); echo $?; (( x = 5, x * 2 )); echo $? $x", stdout: "0\n1\n0 5\n"},
	{name: "for", script: "for ((i = 0; i < 3; i++)); do echo $i; done", stdout: "0\n1\n2\n"},
	{name: "for without parts", script: "for ((;;)); do echo once; break; done", stdout: "once\n"},
	{name: "let", script: `let 'a = 2 + 3' b=a*2; echo $? $a $b; let 0; echo $?`, stdout: "0 5 10\n1\n"},
	{name: "division by zero", script: "(( 1 / 0 )); echo status: $?",
		stdout: "status: 1\n", stderr: "bash: line 1: ((: 1 / 0 : division by 0 (error token is \"0 \")\n"},
	{name: "expansion error", script: "echo $((1/0)); echo same\necho next",
		stdout: "next\n", stderr: "bash: line 1: 1/0: division by 0 (error token is \"0\")\n"},
	{name: "let error", script: "let 1/0 2; echo $?",
		stdout: "1\n", stderr: "bash: line 1: let: 1/0: division by 0 (error token is \"0\")\n"},
	{name: "arrays", script: `a=(1 2 3); i=1; (( a[i] += 10, a[-1]++ )); echo "${a[@]}" $((a[1] + a[2]))`, stdout: "1 12 4 16\n"},
	{name: "recursive values", script: `x='y + 1'; y=2; echo $((x * 2))`, stdout: "6\n"},
	// An index is evaluated once. Under set -u, a missing element of an
	// array that is set is 0, and an array that is not set is an error.
	{name: "subscripts", script: "i=0; (( a[i++]++, b[i++] += 2 )); echo $i ${a[0]} ${b[1]}; set -u; c=(1); echo $(( c[3] )); echo $(( d[0] ))",
		stdout: "2 1 2\n0\n", stderr: "bash: line 1: d: unbound variable\n", status: 1},
	// The index of an element of an indexed array is expanded as in double
	// quotes. An empty index is a warning. An error in an index is an
	// error of expansion, without the name of the command.
	{name: "index expansion", script: "a=(0); (( a[\\\" \\\"]=16 )); let 'a[\"\"]=2' 'a[\"1\"]=3'; declare -p a; (( a[]=1 )); echo st $?; echo $(( a[] + 1 ))\nlet \"a[1+]=2\"; echo same\necho next",
		stdout: "declare -a a=([0]=\"2\" [1]=\"3\")\nst 0\n1\nnext\n",
		stderr: "bash: line 1: ((: `a[]': not a valid identifier\nbash: line 1: a[]: bad array subscript\nbash: line 1: a[]: bad array subscript\nbash: line 2: 1+: arithmetic syntax error: operand expected (error token is \"+\")\n"},
	// The blanks after an expression of the arithmetic for loop stay in
	// the messages and the trace, and those before it do not.
	{name: "for with blanks", script: "for (( i=1; i < 4; 7++ )); do echo ok$i ; done; set -x; for (( j=0 ; j<1 ; j++ )); do :; done",
		stdout: "ok1\n", stderr: "bash: line 1: ((: 7++ : arithmetic syntax error: operand expected (error token is \"+ \")\n+ (( j=0  ))\n+ (( j<1  ))\n+ :\n+ (( j++  ))\n+ (( j<1  ))\n"},
	{name: "set -x", script: "set -x; (( x = 1 + 2 )); for ((i=0; i<1; i++)); do :; done",
		stderr: "+ ((  x = 1 + 2  ))\n+ (( i=0 ))\n+ (( i<1 ))\n+ :\n+ (( i++ ))\n+ (( i<1 ))\n"},
}

func TestArith(t *testing.T) {
	check(t, arithTests)
}
