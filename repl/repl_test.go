package repl

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xo/hail/interp"
)

// runPlain runs an interactive shell that reads input with no terminal,
// as hail -i does with a pipe, and returns its output, its errors and its
// status.
func runPlain(t *testing.T, input string, env ...string) (string, string, int) {
	t.Helper()
	return runPlainEditing(t, true, input, env...)
}

// runPlainEditing runs an interactive shell as runPlain does. editing is
// false for hail --noediting -i.
func runPlainEditing(t *testing.T, editing bool, input string, env ...string) (string, string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	// An interactive shell names itself in its errors by the last part
	// of the path that started it.
	sh := interp.New(interp.Config{
		Name:   "/bin/bash",
		Env:    append([]string{"HOME=" + t.TempDir(), "PS1=$ "}, env...),
		Dir:    t.TempDir(),
		Stdin:  strings.NewReader(input),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	sh.SetInteractive(true)
	sh.SetStdinMode(true)
	// An interactive bash edits its lines in emacs mode, unless
	// --noediting comes.
	if err := sh.SetOption("emacs", editing); err != nil {
		t.Fatal(err)
	}
	sh.LoadHistory()
	status := Run(sh, Config{Editing: editing})
	return stdout.String(), stderr.String(), status
}

// TestPlain runs commands, one of several lines, as an interactive shell
// with no terminal: the prompts and the lines go to standard error, and
// exit ends the shell with its status.
func TestPlain(t *testing.T) {
	stdout, stderr, status := runPlain(t, "echo hi\nif true\nthen echo x\nfi\nexit 4\necho no\n")
	if stdout != "hi\nx\n" {
		t.Errorf("stdout = %q", stdout)
	}
	if want := "$ echo hi\n$ if true\n> then echo x\n> fi\n$ exit 4\nexit\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
	if status != 4 {
		t.Errorf("status = %d, want 4", status)
	}
}

// TestPlainEnd ends the shell at the end of the input, with the status of
// the last command, and writes exit.
func TestPlainEnd(t *testing.T) {
	_, stderr, status := runPlain(t, "false\n")
	if status != 1 || !strings.HasSuffix(stderr, "$ exit\n") {
		t.Errorf("status %d, stderr %q", status, stderr)
	}
}

// TestPlainReadsAfter leaves the rest of the input to a command that reads
// it, as bash does.
func TestPlainReadsAfter(t *testing.T) {
	stdout, _, _ := runPlain(t, "read -r line\nthe line\necho \"[$line]\"\n")
	if stdout != "[the line]\n" {
		t.Errorf("stdout = %q", stdout)
	}
}

// TestPlainPromptCommand runs PROMPT_COMMAND before each prompt, and an
// exit there ends the shell.
func TestPlainPromptCommand(t *testing.T) {
	stdout, _, status := runPlain(t, "PROMPT_COMMAND='echo pc; exit 7'\necho never\n", "PROMPT_COMMAND=echo first")
	if stdout != "first\npc\n" || status != 7 {
		t.Errorf("stdout %q, status %d", stdout, status)
	}
}

// TestPlainIgnoreEOF keeps the shell at the end of the input IGNOREEOF
// times, as bash does with ignoreeof. set -o ignoreeof sets IGNOREEOF to
// 10 over the value of the environment, as in bash.
func TestPlainIgnoreEOF(t *testing.T) {
	for _, tt := range []struct {
		input string
		ends  int
	}{
		{"set -o ignoreeof\n", 10},
		{"set -o ignoreeof\nIGNOREEOF=2\n", 2},
		{"IGNOREEOF=3\n", 3},
	} {
		_, stderr, _ := runPlain(t, tt.input, "IGNOREEOF=2")
		if n := strings.Count(stderr, `Use "exit" to leave the shell.`); n != tt.ends {
			t.Errorf("%q: the shell refused %d ends, want %d: %q", tt.input, n, tt.ends, stderr)
		}
	}
}

// TestPlainEcho writes each line that the shell reads after its prompt, as
// readline does in bash on a file that is not a terminal. Without line
// editing, from --noediting or set +o emacs, bash reads the lines itself
// and writes only the prompts. The expectations come from bash 5.3 with
// the same input on a pipe.
func TestPlainEcho(t *testing.T) {
	tests := []struct {
		name    string
		editing bool
		input   string
		stdout  string
		stderr  string
	}{
		{"editing", true, "echo a\nif true\nthen echo x\nfi\n", "a\nx\n", "$ echo a\n$ if true\n> then echo x\n> fi\n$ exit\n"},
		{"noediting", false, "echo a\nif true\nthen echo x\nfi\n", "a\nx\n", "$ $ > > $ exit\n"},
		{"set +o emacs", true, "echo a\nset +o emacs\necho b\n", "a\nb\n", "$ echo a\n$ set +o emacs\n$ $ exit\n"},
		// bash reads ahead on a pipe without readline, and loses what it
		// read ahead when set -o emacs starts readline. This answer of
		// bash came with one line at a time on the pipe.
		{"set -o emacs", false, "echo a\nset -o emacs\necho b\nset +o emacs\necho c\n", "a\nb\nc\n", "$ $ $ echo b\n$ set +o emacs\n$ $ exit\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, _ := runPlainEditing(t, tt.editing, tt.input, "PS2=> ")
			if stdout != tt.stdout || stderr != tt.stderr {
				t.Errorf("stdout %q, stderr %q, want %q, %q", stdout, stderr, tt.stdout, tt.stderr)
			}
		})
	}
}

// TestPlainLastLine runs a last line that has no new line, as bash does:
// the line is whole, and the shell then finds the end of the input. A
// command that the end of the input leaves open is a syntax error. The
// expectations come from bash 5.3 with the same input on a pipe.
func TestPlainLastLine(t *testing.T) {
	tests := []struct {
		name, input, stdout, stderr string
		status                      int
	}{
		{"command", "echo hi", "hi\n", "$ echo hi\n$ exit\n", 0},
		{"open", "if true", "", "$ if true\n> bash: syntax error: unexpected end of file from `if' command on line 1\nexit\n", 2},
		{"open after lines", "echo a\necho b\n\nif true\n", "a\nb\n", "$ echo a\n$ echo b\n$ \n$ if true\n> bash: syntax error: unexpected end of file from `if' command on line 4\nexit\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, status := runPlain(t, tt.input, "PS2=> ")
			if stdout != tt.stdout || stderr != tt.stderr || status != tt.status {
				t.Errorf("stdout %q, stderr %q, status %d, want %q, %q, %d", stdout, stderr, status, tt.stdout, tt.stderr, tt.status)
			}
		})
	}
}

// TestPlainErrors checks the syntax errors of an interactive shell, which
// name the shell by the last part of its path and no line, and the trap
// that runs, and exit in a trap, which writes nothing. The expectations
// come from bash 5.3 with the same input on a pipe.
func TestPlainErrors(t *testing.T) {
	input := "echo $(if)\neval \"echo \\$(if)\"\ntrap \"echo )\" ERR\nfalse\ntrap - ERR\ntrap \"exit 4\" ERR\nfalse\n"
	want := "$ echo $(if)\n" +
		"bash: syntax error near unexpected token `)'\n" +
		"bash: syntax error\n" +
		"$ eval \"echo \\$(if)\"\n" +
		"bash: syntax error near unexpected token `)'\n" +
		"$ trap \"echo )\" ERR\n" +
		"$ false\n" +
		"bash: error trap: line 4: syntax error near unexpected token `)'\n" +
		"bash: error trap: line 4: `echo )'\n" +
		"$ trap - ERR\n" +
		"$ trap \"exit 4\" ERR\n" +
		"$ false\n"
	_, stderr, status := runPlain(t, input)
	if stderr != want || status != 4 {
		t.Errorf("stderr %q, status %d, want %q, 4", stderr, status, want)
	}
}
