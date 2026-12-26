package applets

import (
	"bytes"
	"context"
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/csplit"
	"github.com/xo/hail/applets/diff"
	"github.com/xo/hail/applets/expr"
	"github.com/xo/hail/applets/find"
	"github.com/xo/hail/applets/grep"
	"github.com/xo/hail/applets/nl"
	"github.com/xo/hail/applets/ptx"
	"github.com/xo/hail/applets/sed"
	"github.com/xo/hail/applets/tac"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// TestRegexLimit checks what each applet does with a search that takes too
// many steps: it writes an error and ends with the status of a failure. It
// never takes the text for one without a match (D120).
func TestRegexLimit(t *testing.T) {
	const (
		bre   = `^\(.*\)\(.*\)\2\1$`
		ere   = `^(.*)(.*)\2\1$`
		msg   = "the regular expression takes too many steps"
		lines = "abba\n"
	)
	old := regex.SetDefaultLimit(1000)
	defer regex.SetDefaultLimit(old)
	slow := strings.Repeat("a", 100) + "b"
	text := lines + slow + "\nabba\n"
	for _, tt := range []struct {
		cmd    *applet.Command
		args   []string
		stdout string
		stderr string
		status int
	}{
		// The output before the line stays, and nothing after it comes.
		{grep.Grep, []string{bre, "f"}, lines, "grep: f: " + msg + "\n", 2},
		{grep.Grep, []string{"-E", ere, "f", "g"}, "f:" + lines, "grep: f: " + msg + "\n", 2},
		{grep.Grep, []string{"-v", bre, "f"}, "", "grep: f: " + msg + "\n", 2},
		{grep.Grep, []string{"-s", bre, "f"}, lines, "grep: f: " + msg + "\n", 2},
		{grep.Grep, []string{"-q", bre, "f"}, "", "", 0},
		{grep.Grep, []string{"-qv", bre, "f"}, "", "grep: f: " + msg + "\n", 2},
		{grep.Grep, []string{"-c", bre, "f"}, "", "grep: f: " + msg + "\n", 2},
		{grep.Grep, []string{"-L", bre, "h"}, "", "grep: h: " + msg + "\n", 2},
		// The limit does not concern an expression without a back reference.
		{grep.Grep, []string{"-cE", "^(.*)(.*)$", "f"}, "3\n", "", 0},
		{sed.Sed, []string{"-n", "/" + bre + "/p", "f"}, lines, "sed: " + msg + "\n", 4},
		{sed.Sed, []string{"/" + bre + "/!d", "f"}, lines, "sed: " + msg + "\n", 4},
		{sed.Sed, []string{"-E", "s/" + ere + "/x/", "f"}, "x\n", "sed: " + msg + "\n", 4},
		{sed.Sed, []string{"-i", "s/" + bre + "/x/", "f"}, "", "sed: " + msg + "\n", 4},
		{expr.Expr, []string{slow, ":", bre}, "", "expr: " + msg + "\n", 2},
		{csplit.Csplit, []string{"h", "/" + bre + "/"}, "0\n", "csplit: '/" + strings.ReplaceAll(bre, `\`, `\\`) + "/': " + msg + "\n", 1},
		{nl.Nl, []string{"-bp" + bre, "f"}, "     1\tabba\n", "nl: f: " + msg + "\n", 1},
		{tac.Tac, []string{"-r", "-s", bre, "f"}, "\n", "tac: f: " + msg + "\n", 1},
		{ptx.Ptx, []string{"-W", bre, "h"}, "", "ptx: " + msg + "\n", 1},
		{ptx.Ptx, []string{"-S", bre, "h"}, "", "ptx: " + msg + "\n", 1},
		{diff.Diff, []string{"-I", bre, "h", "g"}, "", "diff: " + msg + "\n", 2},
		{diff.Diff, []string{"-U0", "-F", bre, "i", "j"}, "", "diff: " + msg + "\n", 2},
		// No action runs on a file that the expression did not decide.
		{find.Find, []string{"d", "!", "-regex", `^\(.*\)\(.*\)\2\1\(q\)$`, "-print"}, "d\n",
			"find: 'd/" + slow + "q': " + msg + "\n", 1},
		{find.Find, []string{"d", "-regex", `^\(.*\)\(.*\)\2\1\(q\)$`, "-o", "-delete"}, "",
			"find: 'd/" + slow + "q': " + msg + "\nfind: cannot delete 'd': Directory not empty\n", 1},
	} {
		t.Run(tt.cmd.Name+" "+strings.Join(tt.args, " "), func(t *testing.T) {
			mem := vfs.NewMem()
			for name, data := range map[string]string{
				"f": text, "g": lines, "h": slow + "\n",
				"i": slow + "\nx\n", "j": slow + "\ny\n", "d/" + slow + "q": "",
			} {
				write(t, mem, name, data)
			}
			var stdout, stderr bytes.Buffer
			res := tt.cmd.Run(context.Background(), &applet.Invocation{
				Args: append([]string{tt.cmd.Name}, tt.args...), Stdin: strings.NewReader(""),
				Stdout: &stdout, Stderr: &stderr, FS: mem, Dir: "/",
				Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Applet: tt.cmd.Name,
			})
			out := stdout.String()
			if tt.cmd == diff.Diff && tt.args[0] == "-U0" {
				// The header holds the time of the files.
				out = ""
			}
			if out != tt.stdout || stderr.String() != tt.stderr || res.Status != tt.status {
				t.Errorf("stdout %q, stderr %q, status %d, want %q, %q, %d", out, stderr.String(), res.Status, tt.stdout, tt.stderr, tt.status)
			}
			if data, err := fs.ReadFile(mem, "f"); err != nil || string(data) != text {
				t.Errorf("the file f holds %q, %v", data, err)
			}
			if _, err := fs.Stat(mem, "d/"+slow+"q"); err != nil {
				t.Error(err)
			}
		})
	}
}

// write writes a file, and makes its folder.
func write(t *testing.T, fsys *vfs.Mem, name, data string) {
	t.Helper()
	if dir := path.Dir(name); dir != "." {
		if err := fsys.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f, err := vfs.OpenFile(fsys, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
