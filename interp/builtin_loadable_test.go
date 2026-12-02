package interp

import "testing"

// TestEnableLoadable runs enable -f and enable -d with the loadable builtin
// strmatch. The answers are those of bash 5.3 on 2026-11-30, with the
// shared object that the bash test glob-bracket builds. hail does not read
// the file, so an empty file stands in for it.
func TestEnableLoadable(t *testing.T) {
	check(t, []scriptTest{
		{name: "hidden until loaded", script: `type strmatch; enable -a | grep -c strmatch; echo $?`,
			stdout: "0\n1\n", stderr: "bash: line 1: type: strmatch: not found\n"},
		{name: "no file with a slash", script: `enable -f nodir/x.so strmatch; echo $?`,
			stdout: "1\n",
			stderr: "bash: line 1: enable: cannot open shared object nodir/x.so: nodir/x.so: cannot open shared object file: No such file or directory\n"},
		{name: "no file", script: `enable -f nonexist.so strmatch; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: enable: cannot open shared object nonexist.so: (null)\n"},
		{name: "no file in BASH_LOADABLES_PATH", script: `: > s.so; BASH_LOADABLES_PATH=/nonexistent enable -f s.so strmatch; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: enable: cannot open shared object s.so: (null)\n"},
		{name: "load", script: `: > s.so; enable -f ./s.so strmatch; echo $?; type strmatch; enable -a | grep strmatch; compgen -b strm`,
			stdout: "0\nstrmatch is a shell builtin\nenable strmatch\nstrmatch\n"},
		{name: "help", script: `: > s.so; enable -f s.so strmatch; help strmatch; help -d strmatch; strmatch --help; echo $?`,
			stdout: "strmatch: strmatch string pattern\n    This is a builtin to test the behavior of strmatch\nstrmatch - This is a builtin to test the behavior of strmatch\n2\n"},
		{name: "match", script: `: > s.so; enable -f s.so strmatch; strmatch a/b '*'; echo $?; strmatch a/b 'a**'; echo $?; strmatch x; echo $?; strmatch x y z; echo $?`,
			stdout: "0\n1\n2\n1\n"},
		{name: "disabled and unloaded", script: `: > s.so; enable -f s.so strmatch; enable -n strmatch; enable -a | grep strmatch; strmatch a a; echo $?; enable -d strmatch; echo $?; enable -d strmatch; echo $?`,
			stdout: "enable -n strmatch\n127\n0\n1\n",
			stderr: "bash: line 1: strmatch: command not found\nbash: line 1: enable: strmatch: not a shell builtin\n"},
		{name: "enable name loads a file of that name", script: `enable strmatch; echo $?; : > strmatch; enable strmatch; echo $?; type strmatch`,
			stdout: "1\n0\nstrmatch is a shell builtin\n", stderr: "bash: line 1: enable: strmatch: not a shell builtin\n"},
		{name: "a subshell unloads its own copy", script: `: > s.so; enable -f s.so strmatch; (enable -d strmatch; type strmatch); type strmatch`,
			stdout: "strmatch is a shell builtin\n", stderr: "bash: line 1: type: strmatch: not found\n"},
		{name: "slash in a name", script: `: > s.so; enable -f ./s.so x/strmatch; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: enable: x/strmatch: builtin names may not contain slashes\n"},
		{name: "no file name", script: `enable -f; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: enable: -f: option requires an argument\nenable: usage: enable [-a] [-dnps] [-f filename] [name ...]\n"},
		{name: "another builtin", script: `: > s.so; enable -f ./s.so cat; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: enable: cannot open shared object: hail does not load builtins\n"},
	})
}
