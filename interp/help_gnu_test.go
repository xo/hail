package interp

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// fakeGNUHelp is a set of texts in the form of the texts of GNU bash, so
// that a build without the tag gnubash tests the code of help_gnu.go. The
// lengths of the synopses sit at the edges where bash cuts them in a
// column of 10.
var fakeGNUHelp = &gnuHelpSet{
	header:    "HEADER\n\n",
	matching:  [2]string{"Matching keyword `", "Matching keywords `"},
	copyright: "COPYRIGHT",
	license:   "LICENSE\n",
	topics: []gnuTopic{
		{name: "alias", synopsis: "a1234567890", doc: []string{"Define aliases.", "", "More.\n"}},
		{name: "bg", synopsis: "bb", doc: []string{"Resume jobs."}},
		{name: "cd", synopsis: "c123456", doc: []string{"Change."}},
		{name: "dirs", synopsis: "d12345", doc: []string{"Show the stack."}},
		{name: "echo", synopsis: "e", doc: nil},
	},
}

// runGNUHelp runs script in a shell that gives the texts of fakeGNUHelp,
// with the variables of env.
func runGNUHelp(t *testing.T, script string, env ...string) result {
	t.Helper()
	saved := gnuHelp
	gnuHelp = fakeGNUHelp
	defer func() { gnuHelp = saved }()
	var stdout, stderr bytes.Buffer
	dir := t.TempDir()
	sh := New(Config{
		Name:     "bash",
		Env:      append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}, env...),
		Dir:      dir,
		Stdin:    strings.NewReader(""),
		Stdout:   &stdout,
		Stderr:   &stderr,
		Path:     "/bin/hail",
		Self:     self,
		BashHelp: true,
	})
	status := sh.RunString(script)
	sh.close()
	return result{stdout: stdout.String(), stderr: stderr.String(), status: status}
}

// TestGNUHelp runs help with texts in the form of those of GNU bash, and
// compares the output with what help.def of bash writes for them.
func TestGNUHelp(t *testing.T) {
	version := ShellVersion()
	tests := []struct {
		name, script string
		env          []string
		want         string
		stderr       string
		status       int
	}{
		{
			name:   "two columns in the C locale",
			script: "help",
			env:    []string{"COLUMNS=20", "LC_ALL=C"},
			want:   version + "HEADER\n\n a123456>  d12345>\n bb        e\n c123456>\n",
		},
		{
			name:   "two columns in a UTF-8 locale",
			script: "help",
			env:    []string{"COLUMNS=20", "LC_ALL=C.UTF-8"},
			want:   version + "HEADER\n\n a123456>  d12345\n bb        e\n c12345>\n",
		},
		{
			name:   "a star marks a builtin that is off",
			script: "enable -n bg; help",
			env:    []string{"COLUMNS=20", "LC_ALL=C"},
			want:   version + "HEADER\n\n a123456>  d12345>\n*bb        e\n c123456>\n",
		},
		{
			name:   "the synopsis and the long text",
			script: "help alias",
			want:   "alias: a1234567890\n    Define aliases.\n    \n    More.\n\n",
		},
		{
			name:   "-d gives the first line",
			script: "help -d alias echo",
			want:   "alias - Define aliases.\necho - \n",
		},
		{
			name:   "a pattern of a glob gets a heading",
			script: "help -s 'b*' 'c*'",
			want:   "Matching keywords `b*, c*'\n\nbg: bb\ncd: c123456\n",
		},
		{
			name:   "a prefix matches when no name does",
			script: "help -s di",
			want:   "dirs: d12345\n",
		},
		{
			name:   "-m gives a manual page",
			script: "help -m bg",
			want: "NAME\n    bg - Resume jobs.\n\nSYNOPSIS\n    bb\n\nDESCRIPTION\n    Resume jobs.\n\n" +
				"SEE ALSO\n    bash(1)\n\nIMPLEMENTATION\n    " + version + "    COPYRIGHT\n    LICENSE\n\n",
		},
		{
			name:   "--help of a builtin",
			script: "cd --help",
			want:   "cd: c123456\n    Change.\n",
			status: 2,
		},
		{
			// bash does not look for a write error after help with no
			// pattern, as in redir6.sub of the tests of bash.
			name:   "no write error with no pattern",
			script: "help >&-; echo $?",
			want:   "0\n",
		},
		{
			name:   "a write error with a pattern",
			script: "help -s cd >&-; echo $?",
			want:   "1\n",
			stderr: "bash: line 1: help: write error: Bad file descriptor\n",
		},
		{
			name:   "no topic matches",
			script: "help zz",
			stderr: "bash: line 1: help: no help topics match `zz'.  Try `help help' or `man -k zz' or `info zz'.\n",
			status: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := runGNUHelp(t, tt.script, tt.env...)
			if r.stdout != tt.want || r.stderr != tt.stderr || r.status != tt.status {
				t.Errorf("got %q, %q, %d\nwant %q, %q, %d", r.stdout, r.stderr, r.status, tt.want, tt.stderr, tt.status)
			}
		})
	}
}

// TestGNUHelpOff checks that a shell without Config.BashHelp gives the
// short texts of hail, whatever the build holds.
func TestGNUHelpOff(t *testing.T) {
	saved := gnuHelp
	gnuHelp = fakeGNUHelp
	defer func() { gnuHelp = saved }()
	r := run(t, t.TempDir(), "help -s cd", "")
	if want := "cd: " + helpTopics["cd"].synopsis + "\n"; r.stdout != want {
		t.Errorf("help -s cd = %q, want %q", r.stdout, want)
	}
}
