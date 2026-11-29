package interp

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/xo/inputrc"
)

// fakeBinder is a KeyBinder that records each call, as "bind keymap seq
// name", "unbind keymap seq", "shell keymap seq command" and "set name
// value".
type fakeBinder struct {
	calls []string
	vars  map[string]string
	// unknown names the functions that the editor does not have.
	unknown map[string]bool
}

func newFakeBinder() *fakeBinder {
	return &fakeBinder{vars: map[string]string{"editing-mode": "emacs"}, unknown: map[string]bool{}}
}

func (f *fakeBinder) Bind(keymap, seq, name string) error {
	if f.unknown[name] {
		return ErrUnknownFunction
	}
	f.calls = append(f.calls, "bind "+keymap+" "+seq+" "+name)
	return nil
}

func (f *fakeBinder) Unbind(keymap, seq string) error {
	f.calls = append(f.calls, "unbind "+keymap+" "+seq)
	return nil
}

func (f *fakeBinder) BindShellCommand(keymap, seq, command string) error {
	f.calls = append(f.calls, "shell "+keymap+" "+seq+" "+command)
	return nil
}

func (f *fakeBinder) SetVariable(name, value string) error {
	f.calls = append(f.calls, "set "+name+" "+value)
	f.vars[name] = value
	return nil
}

func (f *fakeBinder) Variables() map[string]string {
	return f.vars
}

// newBindShell returns a shell with no inputrc file, and its standard
// output and error.
func newBindShell(t *testing.T) (*Shell, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	dir := t.TempDir()
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "INPUTRC=/dev/null"},
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   self,
	})
	return sh, &stdout, &stderr
}

// changesScript makes one change of each kind.
const changesScript = `bind '"\C-t": abort' '"\ex": "macro\C-m"' 2>/dev/null
bind -x '"\C-o": echo hi' 2>/dev/null
bind -r '\C-a' 2>/dev/null
bind -m vi-command '"z": vi-append-eol' 2>/dev/null
bind -u clear-display 2>/dev/null
bind 'set bell-style none' 2>/dev/null
set -o vi`

// changesCalls are the calls of changesScript.
var changesCalls = []string{
	`bind emacs \C-t abort`,
	`bind emacs \ex "macro\r"`,
	`shell emacs \C-o echo hi`,
	`unbind emacs \C-a`,
	`bind vi-move z vi-append-eol`,
	`unbind emacs \e\C-l`,
	`set bell-style none`,
	`set editing-mode vi`,
}

// TestKeyChangesWaitForTheEditor makes changes before the editor starts,
// as a startup file does, and checks that they reach it when it starts,
// after the bindings that bash adds to those of readline.
func TestKeyChangesWaitForTheEditor(t *testing.T) {
	sh, _, _ := newBindShell(t)
	sh.RunString(changesScript)
	f := newFakeBinder()
	sh.SetKeyBinder(f)
	for _, want := range []string{
		`bind emacs \e/ complete-filename`,
		`bind emacs \C-x\C-e edit-and-execute-command`,
		`bind vi-move v vi-edit-and-execute-command`,
	} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("no call %q in %q", want, f.calls)
		}
	}
	if n := len(changesCalls); len(f.calls) < n || !slices.Equal(f.calls[len(f.calls)-n:], changesCalls) {
		t.Errorf("the last calls are %q, want %q", f.calls[max(0, len(f.calls)-n):], changesCalls)
	}
}

// TestKeyChangesGoToTheEditor makes changes while the editor runs, and
// checks that each one reaches it at once, and that a subshell changes
// nothing in it.
func TestKeyChangesGoToTheEditor(t *testing.T) {
	sh, _, _ := newBindShell(t)
	f := newFakeBinder()
	sh.SetKeyBinder(f)
	f.calls = nil
	sh.RunString(changesScript)
	if !slices.Equal(f.calls, changesCalls) {
		t.Errorf("calls = %q, want %q", f.calls, changesCalls)
	}
	f.calls = nil
	sh.RunString(`(bind '"\C-t": abort') 2>/dev/null; x=$(bind '"\C-t": abort' 2>&1)`)
	if len(f.calls) != 0 {
		t.Errorf("a subshell changed the editor: %q", f.calls)
	}
}

// TestKeyChangeOfAMissingFunction binds a key to a function of bash that
// the editor does not have. The key then runs nothing in the editor, and
// the shell says why, while bind still shows the binding, as bash does.
func TestKeyChangeOfAMissingFunction(t *testing.T) {
	sh, stdout, stderr := newBindShell(t)
	f := newFakeBinder()
	f.unknown["shell-expand-line"] = true
	sh.SetKeyBinder(f)
	f.calls = nil
	sh.RunString(`bind '"\C-t": shell-expand-line'; bind -q shell-expand-line`)
	if want := []string{`unbind emacs \C-t`}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
	if want := "shell-expand-line can be invoked via \"\\C-t\", \"\\e\\C-e\".\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	if want := "bind: `shell-expand-line': hail does not support this function yet"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want it to hold %q", stderr.String(), want)
	}
}

// TestKeyEscapes checks that each byte of a key sequence and of a macro
// comes back from the escapes that the editor gets.
func TestKeyEscapes(t *testing.T) {
	var seqs []string
	for b := range 256 {
		seqs = append(seqs, string([]byte{byte(b)}))
	}
	seqs = append(seqs, "\x1b[A", "é", "\x18\x05", `\"'`)
	for _, s := range seqs {
		if got := inputrc.Unescape(untranslateSeq(s)); got != s {
			t.Errorf("sequence %q comes back as %q, through %q", s, got, untranslateSeq(s))
		}
		if got := inputrc.Unescape(inputrc.EscapeMacro(s)); got != s {
			t.Errorf("macro %q comes back as %q, through %q", s, got, inputrc.EscapeMacro(s))
		}
	}
}

// TestSyncEditingMode switches the editor to vi mode, as a key does, and
// checks that bind and set -o see it, as in bash.
func TestSyncEditingMode(t *testing.T) {
	sh, stdout, _ := newBindShell(t)
	sh.RunString("set -o emacs")
	f := newFakeBinder()
	sh.SetKeyBinder(f)
	f.vars["editing-mode"] = "vi"
	// bind takes the mode from the editor itself.
	sh.RunString(`bind -v >out 2>/dev/null; grep editing-mode out; [[ -o vi ]] && echo vi on`)
	f.vars["editing-mode"] = "emacs"
	// The REPL takes it after each line, before a pipeline, whose
	// subshells have no editor, runs.
	sh.SyncEditingMode()
	sh.RunString(`bind -v 2>/dev/null | grep editing-mode; [[ -o emacs ]] && echo emacs on`)
	if want := "set editing-mode vi\nvi on\nset editing-mode emacs\nemacs on\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

// TestEditingMode checks that set -o vi and set -o emacs set the editing
// mode of readline, and that bind sets the options, as in bash.
func TestEditingMode(t *testing.T) {
	check(t, []scriptTest{
		{name: "set -o vi", script: `INPUTRC=/dev/null; set -o vi; bind -v 2>/dev/null | grep -e editing-mode -e keymap; bind -q vi-movement-mode 2>/dev/null; set -o emacs; bind -v 2>/dev/null | grep editing-mode`,
			stdout: "set editing-mode vi\nset keymap vi-insert\nvi-movement-mode can be invoked via \"\\e\".\nset editing-mode emacs\n"},
		{name: "bind without line editing", script: `INPUTRC=/dev/null; bind 'set editing-mode vi' 2>/dev/null; set -o | grep -e ^vi -e ^emacs`,
			stdout: "emacs          \toff\nvi             \toff\n"},
		{name: "bind with line editing", script: `INPUTRC=/dev/null; set -o emacs; bind 'set editing-mode vi' 2>/dev/null; set -o | grep -e ^vi -e ^emacs`,
			stdout: "emacs          \toff\nvi             \ton\n"},
		{name: "bind in vi mode", script: `INPUTRC=/dev/null; set -o vi; bind '"\C-t": "vi-t"' 2>/dev/null; bind -m vi-insert -s 2>/dev/null; bind -m emacs -s 2>/dev/null`,
			stdout: "\"\\C-t\": \"vi-t\"\n"},
		{name: "set +o vi", script: `INPUTRC=/dev/null; set -o vi; set +o vi; set -o | grep -e ^vi -e ^emacs; bind -v 2>/dev/null | grep editing-mode`,
			stdout: "emacs          \toff\nvi             \toff\nset editing-mode vi\n"},
		// The pipeline reads the inputrc file in a subshell, and the
		// shell keeps vi mode until it reads the file itself.
		{name: "inputrc after set -o vi", script: `printf 'set editing-mode emacs\n' > rc; INPUTRC=rc; set -o vi; bind -v 2>/dev/null | grep editing-mode; [[ -o vi ]] && echo vi on; bind '"\C-t": abort' 2>/dev/null; [[ -o emacs ]] && echo emacs on`,
			stdout: "set editing-mode emacs\nvi on\nemacs on\n"},
	})
}

// TestRunKeyCommand runs a command of bind -x, which changes the line,
// the cursor and the mark through READLINE_LINE, READLINE_POINT and
// READLINE_MARK, and sees the numeric argument in READLINE_ARGUMENT only
// when the user typed one.
func TestRunKeyCommand(t *testing.T) {
	sh, stdout, _ := newBindShell(t)
	got := sh.RunKeyCommand(`READLINE_LINE="sudo $READLINE_LINE"; READLINE_POINT=$((READLINE_POINT + 5)); echo "$READLINE_MARK ${READLINE_ARGUMENT-none}"`,
		KeyLine{Text: "ls -l", Point: 2, Mark: 1, Count: 1})
	if want := (KeyLine{Text: "sudo ls -l", Point: 7, Mark: 1, Count: 1}); got != want {
		t.Errorf("RunKeyCommand = %+v, want %+v", got, want)
	}
	got = sh.RunKeyCommand(`READLINE_POINT=99; READLINE_MARK=-1; echo $READLINE_ARGUMENT`,
		KeyLine{Text: "abc", Point: 1, Mark: 2, Count: 4, CountGiven: true})
	if got.Point != 3 || got.Mark != 0 {
		t.Errorf("a point past the line and a mark before it: got %d and %d, want 3 and 0", got.Point, got.Mark)
	}
	got = sh.RunKeyCommand(`READLINE_MARK=2; READLINE_LINE=x`, KeyLine{Text: "abcdef", Point: 6, Mark: 0, Count: 1})
	if got.Text != "x" || got.Point != 1 || got.Mark != 1 {
		t.Errorf("a shorter line: got %+v, want the point and the mark at 1", got)
	}
	got = sh.RunKeyCommand(`READLINE_MARK=4`, KeyLine{Text: "abcdef", Point: 6, Mark: 0, Count: -3, CountGiven: true})
	if got.Mark != 4 || got.Count != -3 || !got.CountGiven {
		t.Errorf("RunKeyCommand = %+v, want the mark at 4", got)
	}
	sh.RunString(`echo "${READLINE_LINE-unset} ${READLINE_POINT-unset} ${READLINE_MARK-unset}"`)
	if want := "1 none\n4\nunset unset unset\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

// TestIgnoreeof checks that set -o ignoreeof sets IGNOREEOF to 10 over a
// value from the environment, and that IGNOREEOF turns the option on and
// off, as in bash.
func TestIgnoreeof(t *testing.T) {
	check(t, []scriptTest{
		{name: "set -o ignoreeof", script: `IGNOREEOF=1; set +o ignoreeof; echo ${IGNOREEOF-unset}; set -o ignoreeof; echo $IGNOREEOF; set +o ignoreeof; echo ${IGNOREEOF-unset}`,
			stdout: "unset\n10\nunset\n"},
		{name: "IGNOREEOF", script: `IGNOREEOF=3; set -o | grep ignoreeof; echo $SHELLOPTS; unset IGNOREEOF; set -o | grep ignoreeof`,
			stdout: "ignoreeof      \ton\nbraceexpand:hashall:ignoreeof:interactive-comments\nignoreeof      \toff\n"},
	})
	for _, tt := range []struct {
		value string
		ends  int
	}{{"2", 3}, {"0", 1}, {"abc", 11}, {"", 11}, {"-1", 11}} {
		sh, _, stderr := newBindShell(t)
		sh.RunString("IGNOREEOF=" + tt.value)
		ends := 1
		for !sh.AtEndOfInput() && ends < 20 {
			ends++
		}
		if ends != tt.ends {
			t.Errorf("IGNOREEOF=%q: the shell ended at end of input %d, want %d", tt.value, ends, tt.ends)
		}
		if n := strings.Count(stderr.String(), `Use "exit" to leave the shell.`); n != tt.ends-1 {
			t.Errorf("IGNOREEOF=%q: %d messages, want %d", tt.value, n, tt.ends-1)
		}
	}
}
