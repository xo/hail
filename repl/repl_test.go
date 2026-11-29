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
	var stdout, stderr bytes.Buffer
	sh := interp.New(interp.Config{
		Name:   "bash",
		Env:    append([]string{"HOME=" + t.TempDir(), "PS1=$ "}, env...),
		Dir:    t.TempDir(),
		Stdin:  strings.NewReader(input),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	sh.SetInteractive(true)
	sh.SetStdinMode(true)
	sh.LoadHistory()
	status := Run(sh, Config{})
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
