package interp

import "testing"

// TestSelect runs the select command. Each answer is what bash 5.3 gives.
func TestSelect(t *testing.T) {
	check(t, []scriptTest{
		{name: "choices", script: `select x in a bb ccc; do echo "x=[$x] R=[$REPLY]"; done; echo "status $?"`,
			stdin:  "2\n\n7\nfoo\n1\n",
			stdout: "x=[bb] R=[2]\nx=[] R=[7]\nx=[] R=[foo]\nx=[a] R=[1]\n\nstatus 1\n",
			stderr: "1) a\n2) bb\n3) ccc\n#? #? 1) a\n2) bb\n3) ccc\n#? #? #? #? "},
		{name: "positional parameters and PS3", script: `PS3='pick: '; set -- one two; select y; do echo "y=$y"; break; done; echo "status $?"`,
			stdin: "2\n", stdout: "y=two\nstatus 0\n", stderr: "1) one\n2) two\npick: "},
		{name: "columns", script: `COLUMNS=30; select z in 1 2 3 4 5 6 7 8 9 10 11 12; do echo $z; break; done`,
			stdin: "12\n", stdout: "12\n",
			stderr: "1) 1\t 5) 5\t 9) 9\n2) 2\t 6) 6\t10) 10\n3) 3\t 7) 7\t11) 11\n4) 4\t 8) 8\t12) 12\n#? "},
		{name: "no words", script: `set -- a; select w in; do echo no; done; echo "empty $?"`, stdout: "empty 0\n"},
		{name: "bad name", script: `select 1 in a; do :; done; echo "bad $?"`, stdout: "bad 1\n",
			stderr: "bash: line 1: `1': not a valid identifier\n"},
		{name: "return", script: `f() { select q in a b; do echo $q; return 3; done; }; f; echo "f $?"`,
			stdin: "1\n", stdout: "a\nf 3\n", stderr: "1) a\n2) b\n#? "},
		{name: "readonly in POSIX mode", script: `readonly v; (set -o posix; select v in 1; do :; done; echo no); echo $?`,
			stdin: "1\n", stdout: "1\n", stderr: "1) 1\n#? bash: line 1: v: readonly variable\n"},
		{name: "name reference", script: `declare -n r; select r in /; do echo in; done; echo "x $?"`,
			stdin: "1\n", stdout: "x 1\n", stderr: "1) /\n#? bash: line 1: `/': not a valid identifier\n"},
		{name: "printed", script: `f() { select q in a b; do echo $q; done; }; declare -f f`,
			stdout: "f () \n{ \n    select q in a b;\n    do\n        echo $q;\n    done\n}\n"},
	})
}

// TestForEmptyIn runs a for loop with an "in" and no words. bash runs it
// over no words, and not over the positional parameters.
func TestForEmptyIn(t *testing.T) {
	check(t, []scriptTest{
		{name: "no words", script: `set -- a b; for x in; do echo $x; done; echo end`, stdout: "end\n"},
		{name: "name reference", script: `declare -n r; for r in /; do echo in; done; echo "s=$?"`,
			stdout: "s=1\n", stderr: "bash: line 1: `/': not a valid identifier\n"},
		{name: "readonly in POSIX mode", script: `readonly v; (set -o posix; for v in 1; do :; done; echo no); echo $?`,
			stdout: "1\n", stderr: "bash: line 1: v: readonly variable\n"},
	})
}
