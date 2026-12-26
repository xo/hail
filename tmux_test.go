//go:build (!no_applets || applet_tmux) && !no_applet_tmux && unix && !tinygo

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestTmux runs tmux as a guest in each way in which hail starts one. The
// shell of each command ends before the next one, and the server goes on.
func TestTmux(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "tmux")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	shell := []string{"hail", "-c", `tmux "$@"`, "hail"}
	for _, test := range []struct {
		name string
		// program is the file that runs, with argv before the arguments.
		program string
		argv    []string
		path    string
	}{
		{"applet of the shell", self, shell, "/nonexistent"},
		{"link on PATH", self, shell, dir},
		{"link", link, []string{"tmux"}, "/nonexistent"},
		{"option", self, []string{"hail", "--applet=tmux"}, "/nonexistent"},
	} {
		if runtime.GOOS == "openbsd" {
			// The system does not tell a program its path. Go takes it from
			// the first argument, and PATH does not hold these names.
			test.argv = append([]string{test.program}, test.argv[1:]...)
		}
		t.Run(test.name, func(t *testing.T) {
			env := tmuxEnv(dir, asHail+"=1", "PATH="+test.path)
			checkTmux(t, func(args ...string) run {
				t.Helper()
				return runProgram(t, test.program, dir, "", env, append(test.argv[:len(test.argv):len(test.argv)], args...)...)
			})
		})
	}
}
