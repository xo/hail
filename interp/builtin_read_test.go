package interp

import "testing"

// TestRead runs read with its options, and checks the splitting of IFS.
func TestRead(t *testing.T) {
	check(t, []scriptTest{
		{name: "fields", script: `read a b <<< "  x   y  z  "; echo "[$a][$b]"`, stdout: "[x][y  z]\n"},
		{name: "reply keeps blanks", script: `read <<< "  x  "; echo "[$REPLY]"`, stdout: "[  x  ]\n"},
		{name: "custom IFS", script: `IFS=: read a b <<< "1:2:"; echo "[$a][$b]"`, stdout: "[1][2]\n"},
		{name: "last keeps delimiters", script: `IFS=: read a b <<< "1:2:3:"; echo "[$a][$b]"`, stdout: "[1][2:3:]\n"},
		{name: "mixed IFS", script: `IFS=": " read a b <<< " 1 : 2 :  "; echo "[$a][$b]"`, stdout: "[1][2]\n"},
		{name: "more names than fields", script: `IFS=: read a b c <<< "1:2"; echo "[$a][$b][$c]"`, stdout: "[1][2][]\n"},
		{name: "array", script: `IFS=: read -a arr <<< "a::b:"; declare -p arr`, stdout: "declare -a arr=([0]=\"a\" [1]=\"\" [2]=\"b\")\n"},
		{name: "backslash", script: `read a b <<< 'a\ b c'; echo "[$a][$b]"`, stdout: "[a b][c]\n"},
		{name: "raw", script: `read -r a <<< 'a\ b'; echo "[$a]"`, stdout: "[a\\ b]\n"},
		{name: "continuation", script: "read a <<< $'x\\\\\\ny'; echo \"[$a]\"", stdout: "[xy]\n"},
		{name: "delimiter", script: `read -d , a <<< "x,y"; echo "[$a] $?"`, stdout: "[x] 0\n"},
		{name: "eof status", script: `printf abc | { read a; echo "[$a] $?"; }`, stdout: "[abc] 1\n"},
		{name: "count", script: `read -n 2 a <<< "abcd"; echo "[$a]"`, stdout: "[ab]\n"},
		{name: "exact count", script: `read -N 3 a <<< "a b c"; echo "[$a]"`, stdout: "[a b]\n"},
		{name: "timeout zero", script: `read -t 0 <<< x; echo $?`, stdout: "0\n"},
		{name: "invalid timeout", script: `read -t abc x <<< a; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: read: abc: invalid timeout specification\n"},
		{name: "invalid descriptor", script: `read -u 9 x; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: read: 9: invalid file descriptor: Bad file descriptor\n"},
		{name: "invalid name", script: `read 1x <<< a; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: read: `1x': not a valid identifier\n"},
		{name: "readonly", script: `readonly r; read r <<< x; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: r: readonly variable\n"},
		{name: "usage", script: `read -Z; echo $?`, stdout: "2\n",
			stderr: "bash: line 1: read: -Z: invalid option\nread: usage: read [-Eers] [-a array] [-d delim] [-i text] [-n nchars] [-N nchars] [-p prompt] [-t timeout] [-u fd] [name ...]\n"},
		{name: "rest stays", script: "read a\necho \"[$a]\"\nread b\necho \"[$b]\"\n", stdin: "", stdout: "[]\n[]\n"},
		{name: "mapfile", script: `mapfile -t a <<< $'x\ny'; declare -p a`, stdout: "declare -a a=([0]=\"x\" [1]=\"y\")\n"},
		{name: "mapfile skip and count", script: `mapfile -s 1 -n 1 e <<< $'1\n2\n3'; declare -p e`, stdout: "declare -a e=([0]=$'2\\n')\n"},
		{name: "mapfile origin", script: `f=(a b c); mapfile -O 1 f <<< z; declare -p f`, stdout: "declare -a f=([0]=\"a\" [1]=$'z\\n' [2]=\"c\")\n"},
	})
}
