package interp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The expected answers of these tests come from bash 5.3.

// histShell returns a shell named bash in dir, with HOME and the
// directory both dir, and its standard output and error.
func histShell(t *testing.T, dir string, env ...string) (*Shell, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}, env...),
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

// readTestFile returns the text of the file name in dir, or "<none>".
func readTestFile(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "<none>"
	}
	return string(data)
}

func TestHistoryOfAScript(t *testing.T) {
	tests := []struct {
		name   string
		script string
		stdout string
		file   string
	}{
		{
			name:   "each line",
			script: ": a\n\n   \n# c\nhistory\n",
			stdout: "    1  : a\n    2     \n    3  # c\n    4  history\n",
			file:   ": a\n   \n# c\nhistory\n",
		},
		{
			name: "commands of several lines",
			script: "if true\nthen :\nfi\nfor i\nin 1; do :; done\ncase x in\nx) :;;\nesac\n(\n:\n)\nf()\n{\n:\n}\n" +
				"echo a \\\nb\ncat <<EOF >/dev/null\nx\nEOF\na=(\n1\n2\n)\nif true; then\n: # c\nfi\nhistory\n",
			stdout: "a b\n    1  if true; then :; fi\n    2  for i in 1; do :; done\n    3  case x in x) :;; esac\n" +
				"    4  ( :; )\n    5  f() { :; }\n    6  echo a b\n    7  cat <<EOF >/dev/null\nx\nEOF\n\n" +
				"    8  a=( 1 2 )\n    9  if true; then : # c\nfi\n   10  history\n",
		},
		{
			name:   "lithist keeps the new lines",
			script: "shopt -s lithist\nif true\nthen :\nfi\nhistory 1\n",
			stdout: "    3  history 1\n",
			file:   "shopt -s lithist\nif true\nthen :\nfi\nhistory 1\n",
		},
		{
			name:   "set +o history",
			script: ": a\nset +o history\n: b\nset -o history\n: c\nhistory\n",
			stdout: "    1  : a\n    2  set +o history\n    3  : c\n    4  history\n",
		},
		{
			name:   "HISTCONTROL from the environment is ignored, an assignment is not",
			script: ": a\n: a\nHISTCONTROL=ignoredups\n: b\n: b\nhistory\n",
			stdout: "    1  : a\n    2  : a\n    3  HISTCONTROL=ignoredups\n    4  : b\n    5  history\n",
		},
		{
			name:   "HISTSIZE numbers as readline does",
			script: ": a\n: b\n: c\nHISTSIZE=2\nhistory\n",
			stdout: "    3  HISTSIZE=2\n    4  history\n",
		},
		{
			name:   "HISTCMD",
			script: "echo $HISTCMD\nhistory -d 1\necho $HISTCMD\n",
			stdout: "1\n2\n",
		},
		{
			name:   "history -s and -p",
			script: "history -s a; history -s b; history; history -p !! '!-2'\nhistory -c -s z\nhistory\n",
			stdout: "    1  a\n    2  b\nb\na\n    1  history\n",
		},
		{
			name:   "history -d with a range",
			script: ": a\n: b\n: c\nhistory -d 2-3\nhistory -d 0-1\nhistory\n",
			stdout: "    1  history -d 2-3\n    2  history -d 0-1\n    3  history\n",
		},
		{
			name:   "the file at the end",
			script: ": a\nhistory -a\n: b\nhistory -w\n: c\n",
			file:   ": a\nhistory -a\n: b\nhistory -w\n: b\nhistory -w\n: c\n",
		},
		{
			name:   "HISTFILESIZE cuts the file",
			script: "HISTFILESIZE=2\n: a\n: b\n: c\n",
			file:   ": b\n: c\n",
		},
		{
			name:   "a subshell keeps its changes",
			script: ": a\n(history -c; history -s x; history)\necho $(history -d 1; history | wc -l)\nhistory\n",
			stdout: "2\n    1  : a\n    2  (history -c; history -s x; history)\n    3  echo $(history -d 1; history | wc -l)\n    4  history\n",
		},
		{
			name:   "a job changes its own history",
			script: ": a\n{ history -c; history -s x; history -d 1 2>/dev/null; } &\nhistory -s y\nwait\nhistory\n",
			stdout: "    1  : a\n    2  { history -c; history -s x; history -d 1 2>/dev/null; } &\n    3  y\n    4  wait\n    5  history\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			sh, stdout, stderr := histShell(t, dir, "HISTFILE=hf", "HISTCONTROL=ignoredups", "HISTSIZE=1")
			if err := sh.SetOption("history", true); err != nil {
				t.Fatal(err)
			}
			sh.RunString(tt.script)
			if got := stdout.String(); got != tt.stdout {
				t.Errorf("stdout = %q, want %q", got, tt.stdout)
			}
			if stderr.Len() > 0 {
				t.Errorf("stderr = %q", stderr.String())
			}
			if tt.file != "" {
				if got := readTestFile(t, dir, "hf"); got != tt.file {
					t.Errorf("hf = %q, want %q", got, tt.file)
				}
			}
		})
	}
}

func TestHistoryOfAnInteractiveShell(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".bash_history"), []byte("#1700000000\nold\n#1700000001\n: dup\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh, stdout, _ := histShell(t, dir, "HISTCONTROL=ignoreboth", "HISTIGNORE=ls*:&", "HISTTIMEFORMAT=%Y ", "TZ=UTC")
	sh.SetInteractive(true)
	_ = sh.SetOption("history", true)
	sh.startHistory()
	sh.loadHistory()
	for _, line := range []string{": dup", " : hidden", "ls -l", ": a", ": a", "for x in 1; do\n  : in\ndone"} {
		sh.AddHistory(line)
	}
	want := []string{"old", ": dup", ": a", "for x in 1; do   : in; done"}
	if got := sh.History(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("History() = %q, want %q", got, want)
	}
	sh.RunString("history 1\n")
	if got := stdout.String(); !strings.HasPrefix(got, "    5  20") || !strings.HasSuffix(got, " history 1\n") {
		t.Errorf("history 1 = %q, want the year after the number", got)
	}
	sh.saveHistory()
	got := readTestFile(t, dir, ".bash_history")
	// The entries of the session follow those of the file, each with its
	// timestamp, and RunString added history 1 last.
	if !strings.HasPrefix(got, "#1700000000\nold\n#1700000001\n: dup\n#") || !strings.Contains(got, "\nfor x in 1; do   : in; done\n#") || !strings.HasSuffix(got, "\nhistory 1\n") {
		t.Errorf(".bash_history = %q", got)
	}
}

func TestHistoryExpansion(t *testing.T) {
	tests := []struct {
		line, want, stderr string
		run                bool
	}{
		{"echo x", "echo x", "", true},
		{"!!", "echo one two three", "echo one two three\n", true},
		{"!!:p", "echo one two three", "echo one two three\n", false},
		{"!e:2", "two", "two\n", true},
		{"echo !$ !^ !*", "echo three one one two three", "echo three one one two three\n", true},
		{"^two^2^", "echo one 2 three", "echo one 2 three\n", true},
		{"!?thr?:0-1", "echo one", "echo one\n", true},
		{"!-1:gs/o/0/", "ech0 0ne tw0 three", "ech0 0ne tw0 three\n", true},
		{"echo !#", "echo echo ", "echo echo \n", true},
		{"!l:s/c.c/X.c/:t", "X.c", "X.c\n", true},
		{"!l:h", "ls a/b", "ls a/b\n", true},
		{"!l:r", "ls a/b/c", "ls a/b/c\n", true},
		{"!l:e", ".c", ".c\n", true},
		{"!l:q", "'ls a/b/c.c'", "'ls a/b/c.c'\n", true},
		{"!l:x", "'ls' 'a/b/c.c'", "'ls' 'a/b/c.c'\n", true},
		{"echo '!!' \\!! \"!\" ${!x} $!", "echo '!!' \\!! \"!\" ${!x} $!", "", true},
		{"!r:2-3 !r:2- !r:$", "> /dev/null > /dev/null 2>&1", "> /dev/null > /dev/null 2>&1\n", true},
		{"!zz", "", "bash: !zz: event not found\n", false},
		{"!e:9", "", "bash: :9: bad word specifier\n", false},
		{"!e:s/zz/y/", "", "bash: :s/zz/y/: substitution failed\n", false},
		{"!e:z", "", "bash: z: unrecognized history modifier\n", false},
	}
	dir := t.TempDir()
	sh, _, stderr := histShell(t, dir)
	sh.SetInteractive(true)
	_ = sh.SetOption("history", true)
	_ = sh.SetOption("histexpand", true)
	for _, line := range []string{"r /tmp >/dev/null 2>&1", "ls a/b/c.c", "echo one two three"} {
		sh.AddHistory(line)
	}
	for _, tt := range tests {
		stderr.Reset()
		got, run := sh.ExpandHistory(tt.line)
		if got != tt.want || run != tt.run || stderr.String() != tt.stderr {
			t.Errorf("ExpandHistory(%q) = %q, %v, stderr %q, want %q, %v, stderr %q", tt.line, got, run, stderr.String(), tt.want, tt.run, tt.stderr)
		}
	}
}

func TestFc(t *testing.T) {
	check := []struct {
		name, script, stdout, stderr string
	}{
		{
			name:   "list",
			script: ": a\n: b\n: c\nfc -l\nfc -l 2\nfc -lnr\nfc -l -2 -1\nfc -l 1 2 3\nfc -l 99\n",
			stdout: "1\t : a\n2\t : b\n3\t : c\n2\t : b\n3\t : c\n4\t fc -l\n" +
				"\t fc -l 2\n\t fc -l\n\t : c\n\t : b\n\t : a\n" +
				"5\t fc -l 2\n6\t fc -lnr\n1\t : a\n2\t : b\n" +
				// bash lists from the first entry for a start past the
				// newest one.
				"1\t : a\n2\t : b\n3\t : c\n4\t fc -l\n5\t fc -l 2\n6\t fc -lnr\n7\t fc -l -2 -1\n8\t fc -l 1 2 3\n",
		},
		{
			// -0 is out of range for an edit, names no command to run
			// again, and lists the line of fc itself, as history5.sub of
			// the tests of bash checks. hail once edited the newest entry.
			name:   "minus zero",
			script: ": a\nfc -0\nfc -s -0\nfc -l -0\n",
			stdout: "4\t fc -l -0\n",
			stderr: "bash: line 2: fc: history specification out of range\nbash: line 3: fc: no command found\n",
		},
		{
			name:   "run again",
			script: "echo hello world\nfc -s hello=bye\nfc -s echo\nhistory\n",
			stdout: "hello world\nbye world\nbye world\n    1  echo hello world\n    2  echo bye world\n    3  echo bye world\n    4  history\n",
			stderr: "echo bye world\necho bye world\n",
		},
		{
			name:   "edit",
			script: "ed() { printf 'echo one\\necho two\\n' > \"$1\"; }\necho x\nfc -e ed\nfc -e false; echo $?\nhistory\n",
			stdout: "x\none\ntwo\n1\n    1  ed() { printf 'echo one\\necho two\\n' > \"$1\"; }\n    2  echo x\n    3  echo one\n    4  echo two\n    5  history\n",
			stderr: "echo one\necho two\n",
		},
	}
	for _, tt := range check {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			sh, stdout, stderr := histShell(t, dir, "TMPDIR="+dir)
			_ = sh.SetOption("history", true)
			sh.RunString(tt.script)
			if got := stdout.String(); got != tt.stdout {
				t.Errorf("stdout = %q, want %q", got, tt.stdout)
			}
			if got := stderr.String(); got != tt.stderr {
				t.Errorf("stderr = %q, want %q", got, tt.stderr)
			}
		})
	}
}
