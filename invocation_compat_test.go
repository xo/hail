package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/vfs"
)

// runInProcess runs hail in this process with the command line args, in
// the directory dir, and returns its output, its errors and its status.
func runInProcess(t *testing.T, dir string, env []string, args ...string) (string, string, int) {
	t.Helper()
	var out, errs bytes.Buffer
	h := &host{
		args:   append([]string{"bash"}, args...),
		env:    env,
		stdin:  strings.NewReader(""),
		stdout: &out,
		stderr: &errs,
		dir:    dir,
		ns:     vfs.OS(),
	}
	status := run(h)
	return out.String(), errs.String(), status
}

// TestInvocationCompat checks the command line of hail against what bash
// 5.3 does.
func TestInvocationCompat(t *testing.T) {
	dir := t.TempDir()
	script := "for i in 1 2 3\n{\n\tselect var in a b c; { echo $REPLY; } <<<a\n\techo answer was $REPLY\n}\n\n" +
		"for (( i=1; i <= 3; i++ ))\n{\n\techo $(( 2**$i ))\n}\n"
	for name, data := range map[string]string{
		"pp.sh":      script,
		"binary":     "\x01\x02\x00bin\n",
		"shift12.sh": "shift 1 2\necho hi $?\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		env    []string
		args   []string
		stdout string
		stderr string
		status int
	}{
		{
			name: "--pretty-print prints the program",
			args: []string{"--pretty-print", "pp.sh"},
			stdout: "for i in 1 2 3;\ndo\n    select var in a b c;\n    do\n        echo $REPLY;\n    done <<< a; echo answer was $REPLY;\ndone\n\n" +
				"for ((i=1; i <= 3; i++ ))\ndo\n    echo $(( 2**$i ));\ndone\n\n",
		},
		{
			name:   "a script that is a directory",
			args:   []string{"sub"},
			stderr: "sub: sub: Is a directory\n",
			status: 126,
		},
		{
			name:   "a script that is a binary file",
			args:   []string{"./binary"},
			stderr: "./binary: ./binary: cannot execute binary file\n",
			status: 126,
		},
		{
			name:   "a script that does not exist",
			args:   []string{"nosuch"},
			stderr: "bash: nosuch: No such file or directory\n",
			status: 127,
		},
		{
			name:   "-e makes the status of a script that does not open 1",
			args:   []string{"-e", "--", "-c", "echo hi"},
			stderr: "bash: -c: No such file or directory\n",
			status: 1,
		},
		{
			name:   "-D prints the strings of $\"...\" and runs nothing",
			args:   []string{"-D", "-c", "echo $\"a\\\"b\" \"$(echo $\"in\")\" '$\"no\"' ${x:-$\"def\"}; exit 3\ncat <<E\n$\"here\"\nE\necho $\"two\nlines\""},
			stdout: "\"a\\\"b\"\n\"in\"\n\"def\"\n\"two\nlines\"\n",
		},
		{
			name:   "--dump-po-strings prints the strings of $\"...\" as a .po file",
			args:   []string{"--dump-po-strings", "-c", "echo $\"a\\\"b\"\necho $\"two\nlines\""},
			stdout: "#: -c:1\nmsgid \"a\\\\\\\"b\"\nmsgstr \"\"\n#: -c:2\nmsgid \"\"\n\"two\\n\"\n\"lines\"\nmsgstr \"\"\n",
		},
		{
			name:   "BASH_EXECUTION_STRING holds the program of -c",
			args:   []string{"-c", "declare -p BASH_EXECUTION_STRING"},
			stdout: "declare -- BASH_EXECUTION_STRING=\"declare -p BASH_EXECUTION_STRING\"\n",
		},
		{
			name:   "-e does not change the status of a binary script",
			args:   []string{"-e", "./binary"},
			stderr: "./binary: ./binary: cannot execute binary file\n",
			status: 126,
		},
		{
			name:   "BASH_ARGV0 from the environment sets $0",
			env:    []string{"BASH_ARGV0=this-bash"},
			args:   []string{"-c", "echo $0 $BASH_ARGV0"},
			stdout: "this-bash this-bash\n",
		},
		{
			name: "SHELLOPTS and BASHOPTS from the environment turn options on",
			env:  []string{"SHELLOPTS=noglob:nosuch", "BASHOPTS=checkhash:nosuch"},
			args: []string{"+O", "checkhash", "-c", "echo $SHELLOPTS; echo $BASHOPTS"},
			stdout: "braceexpand:hashall:interactive-comments:noglob\n" +
				"checkhash:checkwinsize:cmdhist:complete_fullquote:extquote:force_fignore:globasciiranges:globskipdots:hostcomplete:interactive_comments:patsub_replacement:progcomp:promptvars:sourcepath\n",
			stderr: "bash: line 0: nosuch: invalid option name\n",
		},
		{
			name:   "an interactive shell does not edit its lines with TERM=emacs",
			env:    []string{"TERM=emacs"},
			args:   []string{"-i", "-c", "[[ -o emacs ]] && echo on || echo off"},
			stdout: "off\n",
		},
		{
			name:   "an interactive shell does not edit its lines with TERM=dumb in Emacs",
			env:    []string{"TERM=dumb", "INSIDE_EMACS=25.1,comint"},
			args:   []string{"-i", "-c", "[[ -o emacs ]] && echo on || echo off"},
			stdout: "off\n",
		},
		{
			name:   "an interactive shell does not edit its lines with TERM=dumb and EMACS=t",
			env:    []string{"TERM=dumb", "EMACS=t"},
			args:   []string{"-i", "-c", "[[ -o emacs ]] && echo on || echo off"},
			stdout: "off\n",
		},
		{
			name:   "an interactive shell edits its lines with TERM=dumb outside Emacs",
			env:    []string{"TERM=dumb", "EMACS=x"},
			args:   []string{"-i", "-c", "[[ -o emacs ]] && echo on || echo off"},
			stdout: "on\n",
		},
		{
			// no_args of bash cleans up the top level, which ends the
			// program of -c. A script goes on.
			name:   "too many arguments ends the program of -c",
			args:   []string{"-c", "for i in foo; do continue 1 extra; done\necho status=$?"},
			stderr: "bash: line 1: continue: too many arguments\n",
			status: 1,
		},
		{
			name:   "too many arguments in a script",
			args:   []string{"shift12.sh"},
			stdout: "hi 2\n",
			stderr: "shift12.sh: line 1: shift: too many arguments\n",
		},
		{
			name:   "a restricted shell takes no options from SHELLOPTS",
			env:    []string{"SHELLOPTS=noglob"},
			args:   []string{"-r", "-c", "echo $SHELLOPTS"},
			stdout: "braceexpand:hashall:interactive-comments\n",
		},
	}
	for _, tt := range tests {
		out, errs, status := runInProcess(t, dir, tt.env, tt.args...)
		if out != tt.stdout || errs != tt.stderr || status != tt.status {
			t.Errorf("%s: got stdout %q, stderr %q, status %d\nwant stdout %q, stderr %q, status %d",
				tt.name, out, errs, status, tt.stdout, tt.stderr, tt.status)
		}
	}
}
