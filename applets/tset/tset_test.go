package tset

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of tset and compares the answers with tset of
// ncurses.
func TestGolden(t *testing.T) { applettest.Golden(t, Tset) }

// TestGoldenReset does so for reset.
func TestGoldenReset(t *testing.T) { applettest.Golden(t, Reset) }

// answer is what a run gave.
type answer struct {
	stdout, stderr string
	status         int
	terms          *applettest.Terms
}

// runWith runs the applet cmd on a system without a database of terminals. Its
// standard error is a terminal with the speed speed when tty is true.
func runWith(cmd *applet.Command, tty bool, speed uint32, env []string, stdin string, args ...string) answer {
	var stdout, stderr bytes.Buffer
	terms := applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80})
	if tty {
		terms.Files = []any{&stderr}
	}
	terms.Mode.Ospeed = speed
	inv := &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Env: applet.Environ(env), Host: applet.Host{Terms: terms},
	}
	res := cmd.Run(context.Background(), inv)
	return answer{stdout.String(), stderr.String(), res.Status, terms}
}

// TestNoDatabase resets a terminal of a type that the system does not know. The
// strings are those that reset of ncurses 6.6 writes for vt100.
func TestNoDatabase(t *testing.T) {
	const strs = "\x1b<\x1b>\x1b[?3;4;5l\x1b[?7;8h\x1b[r"
	got := runWith(Reset, true, 38400, []string{"TERM=vt100"}, "")
	if got.status != 0 || got.stdout != "" || !strings.HasPrefix(got.stderr, strs+"\r") {
		t.Errorf("got %q, %q, %d; want the strings %q", got.stdout, got.stderr, got.status, strs)
	}
	if got.terms.Mode.Cc[2] != 0x7f {
		t.Errorf("the erase character is %#x, want 0x7f", got.terms.Mode.Cc[2])
	}
}

// TestSane resets a terminal whose modes a program left without echo and
// without lines.
func TestSane(t *testing.T) {
	var stdout, stderr bytes.Buffer
	terms := applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &stderr)
	want := terms.Mode
	terms.Mode.Lflag, terms.Mode.Oflag, terms.Mode.Iflag, terms.Mode.Cc[0] = 0, 0, 0, 0
	inv := &applet.Invocation{
		Args: []string{"reset", "-I", "-Q", "xterm"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Host: applet.Host{Terms: terms},
	}
	if res := Reset.Run(context.Background(), inv); res.Status != 0 || stderr.Len() != 0 {
		t.Fatalf("got %q, %d", stderr.String(), res.Status)
	}
	const lflag, oflag = 0x1 | 0x2 | 0x8 | 0x10 | 0x20, 0x1 | 0x4 // isig, icanon, echo, echoe and echok, and opost and onlcr
	if m := terms.Mode; m.Lflag&lflag != lflag || m.Oflag&oflag != oflag || m.Iflag&0x100 == 0 || m.Cc[0] != want.Cc[0] {
		t.Errorf("the modes are %+v", m)
	}
}

// TestNoTerminal runs reset without a terminal.
func TestNoTerminal(t *testing.T) {
	got := runWith(Reset, false, 0, []string{"TERM=vt100"}, "")
	if !strings.HasPrefix(got.stderr, "reset: terminal attributes: ") || got.status != 6 {
		t.Errorf("got %q, %d; want an error and the status 6", got.stderr, got.status)
	}
}

// TestMapping finds the type of the terminal through mappings.
func TestMapping(t *testing.T) {
	tests := []struct {
		name  string
		speed uint32
		env   []string
		stdin string
		args  []string
		want  string
	}{
		{"a type for any port", 9600, []string{"TERM=dumb"}, "", []string{"-m", "vt100"}, "vt100"},
		{"a port", 9600, []string{"TERM=dumb"}, "", []string{"-m", "dumb:vt100"}, "vt100"},
		{"another port", 9600, []string{"TERM=dumb"}, "", []string{"-m", "linux:vt100"}, "dumb"},
		{"a speed that fits", 9600, []string{"TERM=dumb"}, "", []string{"-m", "dumb>1200:vt100"}, "vt100"},
		{"a speed that does not", 9600, []string{"TERM=dumb"}, "", []string{"-m", "dumb<1200:vt100"}, "dumb"},
		{"not a speed", 9600, []string{"TERM=dumb"}, "", []string{"-m", "dumb!>9600:vt100"}, "vt100"},
		{"the same speed", 9600, []string{"TERM=dumb"}, "", []string{"-m", "@9600:vt100"}, "vt100"},
		{"the first that fits", 9600, []string{"TERM=dumb"}, "", []string{"-m", "<300:ansi", "-m", ">=B300:vt220", "-m", "vt100"}, "vt220"},
		{"an old flag", 9600, []string{"TERM=dialup"}, "", []string{"-d", "vt100"}, "vt100"},
		{"a question with the default", 9600, []string{"TERM=dumb"}, "\n", []string{"-m", "?vt100"}, "vt100"},
		{"a question with an answer", 9600, []string{"TERM=dumb"}, "linux\n", []string{"-m", "?vt100"}, "linux"},
		{"a second question", 9600, []string{"TERM=dumb"}, "bogus\nlinux\n", []string{"-m", "?vt100"}, "linux"},
		{"an operand", 9600, []string{"TERM=dumb"}, "", []string{"-m", "vt100", "linux"}, "linux"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := runWith(Tset, true, test.speed, test.env, test.stdin, append([]string{"-q"}, test.args...)...)
			if got.stdout != test.want+"\n" || got.status != 0 {
				t.Errorf("got %q, %q, %d; want %q", got.stdout, got.stderr, got.status, test.want)
			}
		})
	}
}

// TestQuestions gives an unknown type to each question. The run must end.
func TestQuestions(t *testing.T) {
	got := runWith(Tset, true, 9600, []string{"TERM=bogus"}, strings.Repeat("bogus\n", 10*maxAnswers))
	if got.status != 1 || strings.Count(got.stderr, "Terminal type? ") > maxAnswers+1 {
		t.Errorf("got %d questions, status %d", strings.Count(got.stderr, "Terminal type? "), got.status)
	}
}

// TestMessage gives a name with a control character, which must not reach the
// terminal (D82).
func TestMessage(t *testing.T) {
	got := runWith(Tset, true, 9600, nil, "", "a\x1b]0;x\ab")
	if strings.ContainsAny(got.stderr, "\x1b\a") || got.status != 1 {
		t.Errorf("got %q, %d", got.stderr, got.status)
	}
}
