package interp

// The tests of this file check builtins and the search of PATH against
// what bash 5.3 prints. Each want holds the answer of the pinned bash for
// the same script, run as bash -c script bash a1 a2.

import "testing"

func TestBuiltinsAndPathAsBash(t *testing.T) {
	check(t, []scriptTest{
		{
			name: "compgen -W matches its word dequoted, as bash-completion's umount needs",
			script: `compgen -W 'ab "a b" a\ c' -- 'a\ '
compgen -W 'ab "a b"' -- '"a '
compgen -W 'ab "a b"' -- "'a "
compgen -W "'x\\ y' x" -- 'x\\ '
`,
			stdout: "a b\na c\na b\na b\nx\\ y\n",
		},
		{
			// The grep of OpenBSD prints -- between the groups of -A.
			name: "set prints values with no $'...' in POSIX mode",
			script: `x=$'a\tb\nc' y="it's" z=$'\001' q="'" p=plain
(set -o posix; set | grep -a -A1 '^[xyzqp]=' | grep -av '^--$')
set | grep -a '^[zq]='
`,
			stdout: "p=plain\nq=\\'\nx='a\tb\nc'\ny='it'\\''s'\nz=\x01\nq=\\'\nz=$'\\001'\n",
		},
		{
			name: "alias quotes, takes -- and a compound value as bash does",
			script: `shopt -s expand_aliases
alias q1=\' q2="a'b" -- -a=b
alias q1 q2; alias -- -a; alias =x
alias a=(1 2) b=c; echo rc=$?; declare -p a
BASH_ALIASES['\$']=xx; echo rc=$?
set -o posix; alias; alias -p
alias z='echo 0'
z>&2
`,
			stdout: "alias q1=\\'\nalias q2='a'\\''b'\nalias -- -a='b'\nrc=1\ndeclare -a a=([0]=\"1\" [1]=\"2\")\nrc=0\n-a='b'\nb='c'\nq1=\\'\nq2='a'\\''b'\nalias -- -a='b'\nalias b='c'\nalias q1=\\'\nalias q2='a'\\''b'\n",
			stderr: "bash: line 2: alias: --: not found\nbash: line 3: alias: =x: not found\nbash: line 4: alias: a: not found\nbash: line 5: `\\$': invalid alias name\n0\n",
		},
		{
			name: "declare -f -p reports a name that is no function",
			script: `f1() { echo f1; }
unset f1
declare -f -p f1; echo rc=$?
declare -f f1; echo rc=$?
declare -F f1; echo rc=$?
typeset -fp nosuch v; echo rc=$?
`,
			stdout: "rc=1\nrc=1\nrc=1\nrc=1\n",
			stderr: "bash: line 3: declare: f1: not found\nbash: line 6: typeset: nosuch: not found\nbash: line 6: typeset: v: not found\n",
		},
		{
			name: "pushd -n rotates as bash does, and DIRSTACK sets the stack",
			script: `cd /
pushd -n /usr >/dev/null; pushd -n /etc >/dev/null; pushd -n /tmp >/dev/null
pushd -n +0; pushd -n; echo rc=$?; dirs
pushd -n +1; echo rc=$?; dirs; pwd
dirs +9; dirs -9; pushd +9
DIRSTACK[1]=/bin; DIRSTACK[0]=/x; DIRSTACK[7]=/y; dirs; echo "${DIRSTACK[@]}"
( DIRSTACK[1]=/sub; dirs ); dirs
`,
			stdout:  "rc=0\n/ /tmp /etc /usr\nrc=0\n/ /etc /usr /\n/\n/ /bin /usr /\n/ /bin /usr /\n/ /sub /usr /\n/ /bin /usr /\n",
			stderr:  "bash: line 5: dirs: 9: directory stack index out of range\nbash: line 5: dirs: 9: directory stack index out of range\nbash: line 5: pushd: +9: directory stack index out of range\n",
			windows: "the script names the directories of Unix",
		},
		{
			name:    "pushd -- swaps the top directories, and pushd -n alone does nothing",
			script:  "cd /; pushd /tmp >/dev/null\npushd --; pushd -n; echo \"rc=$?\"; pushd -- >/dev/null; dirs\n",
			stdout:  "/ /tmp\nrc=0\n/tmp /\n",
			windows: "the script names the directories of Unix",
		},
		{
			name: "mapfile ends a line at a NUL and wraps the index at 32 bits",
			script: `printf 'ab\0cd\nx\n' | { mapfile A; declare -p A; }
printf 'abc\0def\0' | { mapfile -C echo -c 1 -d '' A; declare -p A; }
printf 'abc\0def\0' | { mapfile -t -d '' A; declare -p A; }
mapfile -t -O 4294967295 arr <<< $'a\nb\nc'; echo "rc=$?"; declare -p arr
mapfile -n 4294967296 arr < /dev/null; echo "rc=$?"
mapfile -c 4294967296 arr < /dev/null; echo "rc=$?"
mapfile -s 4294967295 arr < /dev/null; echo "rc=$?"
`,
			stdout: "declare -a A=([0]=\"ab\" [1]=$'x\\n')\n0 abc\n1 def\ndeclare -a A=([0]=\"abc\" [1]=\"def\")\ndeclare -a A=([0]=\"abc\" [1]=\"def\")\nrc=0\ndeclare -a arr=([0]=\"b\" [1]=\"c\" [4294967295]=\"a\")\nrc=1\nrc=1\nrc=0\n",
			stderr: "bash: line 5: mapfile: 4294967296: invalid line count\nbash: line 6: mapfile: 4294967296: invalid callback quantum\n",
		},
		{
			name: "hash and command search PATH and the working directory as bash does",
			script: `mkdir -p a b d1 fb sub/bin
printf '#!/bin/sh\necho "prog in a"\n' > a/prog
printf '#!/bin/sh\necho "prog in fb"\n' > fb/prog
printf '#!/bin/sh\necho "0=$0"\n' > sub/bin/prog
printf '#!/bin/sh\n:\n' > d1/ex
touch d1/only
chmod +x a/prog fb/prog sub/bin/prog d1/ex
P=$PATH
PATH=":$PWD/fb:$P"
cd a; prog; hash -t prog
cd ../b; prog; { hash -t prog; type prog; } | sed "s|${PWD%/b}|DIR|"
cd ../a; prog; type prog
cd ..; PATH=bin; cd sub; prog; hash -t prog; cd ..
PATH="./:$PWD/fb"; hash -r; cd b; prog; cd ../a; prog; hash -t prog; cd ..
PATH="d1:$P"; hash -r
command -V only ex | sed "s|$PWD|DIR|"; type only; command -v only
command -V -v nosuch; echo rc=$?
hash -p /nonexistent/cat cat; command -p -v cat; command -p -V cat
hash -p ./sub/bin/prog p; p; hash -t p
hash only; echo rc=$?
hash -d; echo rc=$?; hash -r -t; echo rc=$?; hash -p x; echo rc=$?
hash -t cat
unset PATH; hash -t cat; echo rc=$?
`,
			stdout:  "prog in a\n./prog\nprog in fb\nDIR/fb/prog\nprog is hashed (DIR/fb/prog)\nprog in a\nprog is hashed (./prog)\n0=bin/prog\n./bin/prog\nprog in fb\nprog in a\n./prog\nonly is DIR/d1/only\nex is DIR/d1/ex\nonly is d1/only\nd1/only\nrc=1\n/nonexistent/cat\ncat is hashed (/nonexistent/cat)\n0=./sub/bin/prog\n./sub/bin/prog\nrc=1\nrc=1\nrc=1\nrc=2\n/nonexistent/cat\nrc=1\n",
			stderr:  "bash: line 20: hash: only: not found\nbash: line 21: hash: -d: option requires an argument\nbash: line 21: hash: -t: option requires an argument\nhash: usage: hash [-lr] [-p pathname] [-dt] [name ...]\nbash: line 23: hash: cat: not found\n",
			windows: "the script runs scripts of sh, and the test of the working directory needs inodes",
		},
		{
			name: "cd, umask, times, set, echo, export and declare follow bash",
			script: `declare -p OLDPWD; echo "${OLDPWD-unset}"
cd / --help; echo "rc=$?"
{ cd --help >&-; echo "rc=$?"; } 2>&1
umask 022; umask ug=o-w; umask; umask 027; umask o=gr-r; umask
umask u; echo "rc=$?"; umask 'u+r,'; echo "rc=$?"; umask ''; echo "rc=$?"; umask
times -x; echo "rc=$?"
set -o -Z | head -1; echo "${PIPESTATUS[0]}"
(set -o posix; shopt -s xpg_echo; echo -n 'a\tb'; echo -e 'c')
export -a BASH_SUBSHELL+=2; declare -p BASH_SUBSHELL
f() { local v=1; export -a v=new; declare -p v; }; f; declare -p v
declare -a RANDOM; [[ ${RANDOM[0]} =~ ^[0-9]+$ ]]; echo "number: $?"
export "e[0]=1" 2>/dev/null | cat; echo "pipeline: ${PIPESTATUS[0]}"
declare "a-b" 2>/dev/null | cat; echo "pipeline: ${PIPESTATUS[0]}"
export "e[0]=1" 2>/dev/null; echo "direct: $?"
`,
			stdout:  "declare -x OLDPWD\nunset\nrc=2\nrc=2\n0222\n0026\nrc=1\nrc=1\nrc=1\n0026\nrc=2\n2\n-n a\tb\n-e c\ndeclare -ax BASH_SUBSHELL=([0]=\"02\")\ndeclare -ax v=([0]=\"new\")\ndeclare -ax v=()\nnumber: 0\npipeline: 4\npipeline: 4\ndirect: 1\n",
			stderr:  "bash: line 2: cd: too many arguments\nbash: line 5: umask: `\x00': invalid symbolic mode operator\nbash: line 5: umask: `\x00': invalid symbolic mode operator\nbash: line 5: umask: `\x00': invalid symbolic mode operator\nbash: line 6: times: -x: invalid option\ntimes: usage: times\nbash: line 7: set: -Z: invalid option\nset: usage: set [-abefhkmnptuvxBCEHPT] [-o option-name] [--] [-] [arg ...]\n",
			windows: "the script pipes to head and cat",
		},
		{
			name:    "pwd -P in a removed directory reports getcwd as bash does",
			script:  "mkdir d; cd d; rmdir ../d; pwd -P; echo \"rc=$?\"\n",
			stdout:  "rc=1\n",
			stderr:  "pwd: error retrieving current directory: getcwd: cannot access parent directories: No such file or directory\n",
			windows: "Windows does not remove a directory that is in use",
		},
	})
}
