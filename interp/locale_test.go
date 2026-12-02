package interp

import "testing"

// TestBig5Locale runs commands in the locale zh_TW.big5, whose Greek alpha
// is 0xa3 0x5c, with a trail byte of "\". The answers are those of bash 5.3
// on 2026-11-30. The locale is set on a line of its own, because bash
// reads $'...' as it parses a line, and hail as it expands a word.
func TestBig5Locale(t *testing.T) {
	check(t, []scriptTest{
		{name: "read splits a character whole", script: "LC_ALL=zh_TW.big5\nread a b c <<< $'\\u3b1 b c'; echo \"[$a][$b][$c]\"",
			stdout: "[\xa3\\][b][c]\n"},
		{name: "IFS of a character", script: "LC_ALL=zh_TW.big5\na=$'\\u3b1'; IFS=$a read x y z <<< \"A${a}B${a}C\"; echo \"[$x][$y][$z]\"",
			stdout: "[A][B][C]\n"},
		{name: "read -a with an escape", script: "LC_ALL=zh_TW.big5\na=$'\\u3b1'; read -a arr <<< \"$a $a\\\\ x\"; echo ${#arr[@]} \"[${arr[1]}]\"",
			stdout: "2 [\xa3\\ x]\n"},
		{name: "read -n counts characters", script: "LC_ALL=zh_TW.big5\na=$'\\u3b1'; read -n 2 r <<< \"$a$a$a\"; echo \"[$r]\"",
			stdout: "[\xa3\\\xa3\\]\n"},
		{name: "read -r keeps the trail byte", script: "LC_ALL=zh_TW.big5\nread -r a <<< $'\\u3b1\\\\'; echo \"[$a]\"",
			stdout: "[\xa3\\\\]\n"},
		{name: "ANSI-C quotes write Big5", script: "LC_ALL=zh_TW.big5\necho $'\\u3b1\\u3a9\\u3b2' $'x\\u3b1\\n' $'\\U0001F600' $'\\ue9'",
			stdout: "\xa3\\\xa3[\xa3] x\xa3\\\n \\U0001F600 \\u00E9\n"},
		{name: "echo -e and printf write Big5", script: "LC_ALL=zh_TW.big5\necho -e '\\u3b1\\ue9'; printf '\\u3b1\\ue9\\n'",
			stdout: "\xa3\\\\u00E9\n\xa3\\\\u00E9\n"},
		{name: "length and substring", script: "LC_ALL=zh_TW.big5\na=$'\\u3b1'; echo \"${a@E}\" ${#a}; x=\"a${a}b${a}\"; echo ${#x} \"${x:1:1}\" \"${x:2}\"",
			stdout: "\xa3\\ 1\n4 \xa3\\ b\xa3\\\n"},
		{name: "removal and replacement", script: "LC_ALL=zh_TW.big5\nx=a$'\\u3b1'b$'\\u3b1'; echo \"${x#a?}\" \"${x%?}\" \"${x/b/X}\" \"${x//$'\\u3b1'/Y}\"",
			stdout: "b\xa3\\ a\xa3\\b a\xa3\\X\xa3\\ a\xa3\\b\xa3\\\n"},
		{name: "patterns", script: "LC_ALL=zh_TW.big5\na=$'\\u3b1'; [[ $a = $a ]] && echo ok; [[ $a = \"$a\" ]] && echo ok; case $a in \"$a\") echo ok;; esac; [[ $a == ? ]] || echo split",
			stdout: "ok\nok\nok\nsplit\n"},
		{name: "field splitting on a character", script: "LC_ALL=zh_TW.big5\na=$'\\u3b1'; IFS=$a; set -- A${a}B; echo $# \"[$1][$2]\"",
			stdout: "2 [A][B]\n"},
		{name: "case of a character", script: "LC_ALL=zh_TW.big5\nx=$'\\u3a9'; echo \"${x,,}\" \"${x^^}\"",
			stdout: "\xa3s \xa3[\n"},
		{name: "eval reads characters", script: "LC_ALL=zh_TW.big5\neval $'[[ \\u3b1 = \\u3b1 ]]' && echo ok",
			stdout: "ok\n"},
		{name: "zh_TW.BIG5", script: "LC_ALL=zh_TW.BIG5\necho $'\\u3b1'",
			stdout: "\xa3\\\n"},
		{name: "LC_CTYPE", script: "LC_ALL= LC_CTYPE=zh_TW.big5\necho $'\\u3b1';",
			stdout: "\xa3\\\n"},
		{name: "bytes that are not UTF-8", script: "eval $'x=\\xa3y'; echo \"$x\" ${#x}; case $'\\xa3' in $'\\xa3') echo m;; esac",
			stdout: "\xa3y 2\nm\n"},
	})
}
