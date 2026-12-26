package interp

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestUserStateDir checks the state directory of each system.
func TestUserStateDir(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	home := filepath.Join(root, "home", "u")
	for _, test := range []struct {
		goos string
		vars map[string]string
		want string
	}{
		{"linux", map[string]string{"HOME": home}, filepath.Join(home, ".local", "state")},
		{"linux", map[string]string{"HOME": home, "XDG_STATE_HOME": filepath.Join(root, "x")}, filepath.Join(root, "x")},
		{"linux", map[string]string{"HOME": home, "XDG_STATE_HOME": "x"}, filepath.Join(home, ".local", "state")},
		{"linux", nil, ""},
		{"freebsd", map[string]string{"HOME": home}, filepath.Join(home, ".local", "state")},
		{"darwin", map[string]string{"HOME": home}, filepath.Join(home, "Library", "Application Support")},
		{"windows", map[string]string{"HOME": home}, filepath.Join(home, "AppData", "Local")},
		{"windows", map[string]string{"HOME": home, "LOCALAPPDATA": filepath.Join(root, "l")}, filepath.Join(root, "l")},
	} {
		if got := userStateDir(test.goos, func(name string) string { return test.vars[name] }); got != test.want {
			t.Errorf("%s %v: %q, want %q", test.goos, test.vars, got, test.want)
		}
	}
}

// TestZStateFile checks that z makes its data file in the state directory,
// which it makes too, that it writes nothing in the home directory, and that
// it finds a directory again. It runs on every system, because hail once
// refused each data file on a system without owners.
func TestZStateFile(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "wasip2" {
		t.Skip("the test needs the directories of a real system")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	for _, d := range []string{home, filepath.Join(dir, "foo"), filepath.Join(dir, "bar")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(dir, "a", "state")
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name: "bash", Env: []string{"HOME=" + home, "PATH=/nonexistent", "XDG_STATE_HOME=" + state}, Dir: dir,
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Umask: 0o022,
	})
	defer sh.close()
	sh.EnableZ()
	for _, cmd := range []string{"cd foo", "cd ../bar", "z foo"} {
		sh.RunString(cmd)
		if sh.BeforePrompt() {
			t.Fatal("the shell ended")
		}
	}
	sh.RunString("echo ${PWD##*[/\\\\]}")
	if stdout.String() != "foo\n" || stderr.Len() != 0 {
		t.Errorf("stdout %q, stderr %q, want foo", stdout.String(), stderr.String())
	}
	data, err := os.ReadFile(filepath.Join(state, "hail", "z"))
	if err != nil || strings.Count(string(data), "\n") != 2 {
		t.Errorf("the data file holds %q, %v, want two lines", data, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(state); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the state directory: %v, %v, want the mode 0700", info, err)
		}
	}
	if list, err := os.ReadDir(home); err != nil || len(list) != 0 {
		t.Errorf("the home directory holds %v, %v, want nothing", list, err)
	}
}

// TestHistoryStateFile checks that a shell under the name hail reads and
// writes its history in the state directory and leaves ~/.bash_history alone,
// and that a shell under the name bash does the opposite (D116).
func TestHistoryStateFile(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" || runtime.GOOS == "wasip2" {
		t.Skip("the test needs the directories of a real system")
	}
	for _, asHail := range []bool{true, false} {
		home := t.TempDir()
		state := filepath.Join(home, "state")
		if err := os.WriteFile(filepath.Join(home, ".bash_history"), []byte(": old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		start := func() (*Shell, *bytes.Buffer) {
			var out bytes.Buffer
			sh := New(Config{
				Name: "sh", Env: []string{"HOME=" + home, "PATH=/nonexistent", "XDG_STATE_HOME=" + state}, Dir: home,
				Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, Umask: 0o022, AsHail: asHail,
			})
			sh.loadHistory()
			return sh, &out
		}
		sh, out := start()
		sh.RunString("history -s ': new'; history -a; history")
		sh.close()
		want, bashFile := "    1  : old\n    2  : new\n", ": old\n: new\n"
		if asHail {
			want, bashFile = "    1  : new\n", ": old\n"
		}
		if out.String() != want {
			t.Errorf("as hail %t: %q, want %q", asHail, out.String(), want)
		}
		if got := readTestFile(t, home, ".bash_history"); got != bashFile {
			t.Errorf("as hail %t: ~/.bash_history holds %q, want %q", asHail, got, bashFile)
		}
		got, wantState := readTestFile(t, state, filepath.Join("hail", "history")), "<none>"
		if asHail {
			wantState = ": new\n"
		}
		if got != wantState {
			t.Errorf("as hail %t: the file in the state directory holds %q, want %q", asHail, got, wantState)
		}
		sh, out = start()
		sh.RunString("history")
		sh.close()
		if out.String() != want {
			t.Errorf("as hail %t: the next shell has %q, want %q", asHail, out.String(), want)
		}
	}
}
