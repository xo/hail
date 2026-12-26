package interp

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/zcase"
	"github.com/xo/hail/regex"
)

// TestZ runs each case of the builtin z, and compares the answer with the
// answer of z.sh under bash in testdata/z/golden.yaml (D51).
func TestZ(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "wasip2" {
		// z.sh leaves a data file alone when test -O fails, and hail
		// knows no owner of a file there.
		t.Skip("hail knows the owner of a file only on Unix")
	}
	cases, err := zcase.ReadCases(filepath.Join("..", "testdata", "z", "cases.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	answers, err := zcase.ReadAnswers(filepath.Join("..", "testdata", "z", "golden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]zcase.Answer, len(answers))
	for _, a := range answers {
		want[a.Name] = a
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			w, ok := want[c.Name]
			if !ok {
				t.Fatalf("golden.yaml has no answer. Record the answers with internal/cmd/golden --z")
			}
			got := runZCase(t, c)
			if got.Stdout != w.Stdout {
				t.Errorf("stdout:\n%s\nwant:\n%s", got.Stdout, w.Stdout)
			}
			if got.Stderr != w.Stderr {
				t.Errorf("stderr:\n%s\nwant:\n%s", got.Stderr, w.Stderr)
			}
			if got.Status != w.Status {
				t.Errorf("status %d, want %d", got.Status, w.Status)
			}
			if !slices.Equal(got.Data, w.Data) {
				t.Errorf("data file:\n%s\nwant:\n%s", strings.Join(got.Data, "\n"), strings.Join(w.Data, "\n"))
			}
		})
	}
	if len(answers) != len(cases) {
		t.Errorf("golden.yaml holds %d answers for %d cases. Record the answers with internal/cmd/golden --z", len(answers), len(cases))
	}
}

// TestZRecord checks the record of the working directory before each
// prompt, which the hook of z.sh makes in PROMPT_COMMAND in bash.
func TestZRecord(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "wasip2" {
		t.Skip("hail knows the owner of a file only on Unix")
	}
	tests := []struct {
		name   string
		script string
		// prompts holds the commands to run, each before a prompt.
		prompts []string
		want    string
	}{
		{
			name:    "each prompt adds the working directory",
			prompts: []string{"cd a", "cd ../b", "cd ../a", "cd ~"},
			want:    "/w/a|2|1700000000\n/w/b|1|1700000000\n",
		},
		{
			name:    "the physical directory",
			prompts: []string{"cd l"},
			want:    "/w/a|1|1700000000\n",
		},
		{
			name:    "the logical directory with _Z_NO_RESOLVE_SYMLINKS",
			prompts: []string{"_Z_NO_RESOLVE_SYMLINKS=1; cd l"},
			want:    "/w/l|1|1700000000\n",
		},
		{
			name:    "no record with _Z_NO_PROMPT_COMMAND",
			prompts: []string{"_Z_NO_PROMPT_COMMAND=1; cd a"},
			want:    "",
		},
		{
			name:    "no record after enable -n z",
			prompts: []string{"enable -n z; cd a"},
			want:    "",
		},
		{
			name:    "no message and the same status",
			prompts: []string{"_Z_DATA=/nonexistent/z; cd a; false"},
			want:    "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			c := zcase.Case{Dirs: []string{"a", "b"}, Links: map[string]string{"l": "/w/a"}}
			if err := c.Prepare(dir); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			sh := New(Config{
				Name:   "bash",
				Env:    zcase.Env(dir),
				Dir:    dir,
				Stdin:  strings.NewReader(""),
				Stdout: &stdout,
				Stderr: &stderr,
				Umask:  0o022,
				Path:   "/bin/hail",
				Self:   self,
			})
			defer sh.close()
			sh.fam.now = func() time.Time { return time.Unix(zcase.Now, 0) }
			sh.EnableZ()
			status := 0
			for _, p := range test.prompts {
				status = sh.RunString(p)
				if sh.BeforePrompt() {
					t.Fatal("the shell ended")
				}
			}
			if got := sh.Status(); got != status {
				t.Errorf("$? is %d after the prompt, want %d", got, status)
			}
			if stdout.Len() != 0 || stderr.Len() != 0 {
				t.Errorf("output %q, %q, want none", stdout.String(), stderr.String())
			}
			a, err := c.Result(dir, "", "", 0)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, line := range a.Data {
				got += line + "\n"
			}
			if got != test.want {
				t.Errorf("data file:\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

// runZCase runs the case c with the builtin z, in a new folder.
func runZCase(t *testing.T, c zcase.Case) zcase.Answer {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Prepare(dir); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    zcase.Env(dir),
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   self,
	})
	sh.fam.now = func() time.Time { return time.Unix(zcase.Now, 0) }
	sh.RunString(zcase.Prelude() + c.Setup + "\n")
	sh.EnableZ()
	status := sh.RunString(c.Script)
	sh.close()
	a, err := c.Result(dir, stdout.String(), stderr.String(), status)
	if err != nil {
		t.Fatal(err)
	}
	if a.Data == nil {
		// YAML gives an empty list for a missing data file.
		a.Data = []string{}
	}
	return a
}

// TestHelpZ checks that help writes the text of z in lines, as bash does for a
// loadable builtin, and that help -d writes the first line of it.
func TestHelpZ(t *testing.T) {
	var out bytes.Buffer
	sh := New(Config{Name: "bash", Env: []string{"HOME=/nonexistent", "PATH=/nonexistent"}, Dir: t.TempDir(), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out})
	defer sh.close()
	sh.EnableZ()
	sh.RunString("help -d z; help z")
	const want = "z - Change to the directory that best matches args.\n" +
		"z: z [-cehlrtx] args\n    Change to the directory that best matches args.\n    \n    z ranks the directories"
	if got := out.String(); !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "\n      -x  remove the working directory from the data file\n") {
		t.Errorf("help gives\n%s\nand must start with\n%s", got, want)
	}
}

// TestShoptHailz checks that shopt -s hailz turns on the builtin z, its
// completion and the record of the working directory, and that shopt -u
// hailz turns them off (W143).
func TestShoptHailz(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "state", "hail", "z")
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"HOME=" + dir, "PATH=/nonexistent", "XDG_STATE_HOME=" + filepath.Join(dir, "state")},
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
	})
	defer sh.close()
	script := `shopt -q hailz; echo off=$?; type -t z; echo type=$?
shopt -s hailz; shopt -q hailz; echo on=$?; type -t z; complete -p z
shopt -u hailz; shopt -q hailz; echo off=$?; type -t z; echo type=$?; complete -p z 2>/dev/null; echo complete=$?
`
	sh.RunString(script)
	want := `off=1
type=1
on=0
builtin
complete -o filenames -C 'z --complete "$COMP_LINE"' z
off=1
type=1
complete=1
`
	if got := stdout.String(); got != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", got, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr: %q", stderr.String())
	}
	if _, err := os.Stat(data); err == nil {
		t.Errorf("a shell that is not interactive wrote %s", data)
	}
	// z.sh records no directory that is $HOME.
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	sh.RunString("cd sub && shopt -s hailz\n")
	if sh.BeforePrompt() {
		t.Fatal("the shell ended")
	}
	if _, err := os.Stat(data); err != nil {
		t.Errorf("with hailz on, the prompt recorded no directory: %v", err)
	}
	sh.RunString("shopt -u hailz\n")
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	if sh.BeforePrompt() {
		t.Fatal("the shell ended")
	}
	if _, err := os.Stat(data); err == nil {
		t.Errorf("with hailz off, the prompt recorded a directory")
	}
}

// TestShoptHailzListed checks that shopt lists hailz in a shell with
// applets and the name hail, and not in another shell, whose shopt lists
// what bash lists (D48, D76). Both take the name, and EnableZ turns it on in
// both.
func TestShoptHailzListed(t *testing.T) {
	for _, applets := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		cfg := Config{
			Name:   "bash",
			Env:    []string{"HOME=" + t.TempDir()},
			Stdout: &stdout,
			Stderr: &stderr,
		}
		if applets {
			cfg.Applets = func(string) *applet.Command { return nil }
			cfg.AsHail = true
		}
		sh := New(cfg)
		sh.EnableZ()
		sh.RunString("[[ $(shopt) == *hailz* ]] && echo 1 || echo 0; type -t z; shopt hailz\n")
		sh.close()
		want := "0\nbuiltin\nhailz               \ton\n"
		if applets {
			want = "1\nbuiltin\nhailz               \ton\n"
		}
		if got := stdout.String(); got != want {
			t.Errorf("with applets %t: %q, want %q", applets, got, want)
		}
	}
}

// TestZRegexLimit checks that z does not change the directory after a search
// that takes too many steps, and says so (D120).
func TestZRegexLimit(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "wasip2" {
		t.Skip("hail knows the owner of a file only on Unix")
	}
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".z"), []byte(dir+"/foo|1|1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name: "bash", Env: []string{"HOME=" + dir, "PATH=/nonexistent", "_Z_DATA=" + filepath.Join(dir, ".z")}, Dir: dir,
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Umask: 0o022,
	})
	defer sh.close()
	sh.RunString("shopt -s hailz; z 'f(.)\\\\1'; pwd\n")
	if got, want := stderr.String(), "awk: the regular expression takes too many steps\n"; got != want || stdout.String() != dir+"\n" {
		t.Errorf("stdout %q, stderr %q, want %q and %q", stdout.String(), got, dir+"\n", want)
	}
}
