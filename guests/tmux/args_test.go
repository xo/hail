//go:build !tinygo && !js && !wasip1

package tmux

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/xo/hail/applet"
)

// usageText is the usage of C tmux.
const usageText = "usage: tmux [-2CDhlNuVv] [-c shell-command] [-f file] [-L socket-name]\n" +
	"            [-S socket-path] [-T features] [command [flags]]\n"

// TestInvocation runs command lines that need no server. The guest takes the
// arguments, the environment, the directory and the streams from the
// invocation, which are not those of the test. The texts are those of C tmux.
func TestInvocation(t *testing.T) {
	dir := t.TempDir()
	// A path is absolute in another way on each system.
	missing := filepath.Join(dir, "missing", "socket")
	for _, test := range []struct {
		name        string
		args, env   []string
		out, errOut string
		status      int
	}{
		{name: "version", args: []string{"-V"}, out: "tmux next-3.9\n"},
		{name: "usage", args: []string{"-h"}, out: usageText},
		{name: "unknown flag", args: []string{"-Z"}, errOut: "tmux: unknown option -- Z\n" + usageText, status: 1},
		{name: "long flag", args: []string{"--name"}, errOut: "tmux: unknown option -- -\n" + usageText, status: 1},
		{name: "no value", args: []string{"-L"}, errOut: "tmux: option requires an argument -- L\n" + usageText, status: 1},
		{name: "command with -c", args: []string{"-c", "true", "ls"}, errOut: usageText, status: 1},
		{
			name: "socket of the environment", args: []string{"ls"}, env: []string{"TMUX=" + missing + ",1,0"},
			errOut: "error connecting to " + missing + " (No such file or directory)\n", status: 1,
		},
		{
			name: "relative folder", args: []string{"ls"}, env: []string{"TMUX_TMPDIR=relative"},
			errOut: "socket directory relative is not an absolute path\n", status: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && test.name == "socket of the environment" {
				t.Skip("Windows has other texts")
			}
			var files [3]*os.File
			for i, name := range []string{"in", "out", "err"} {
				f, err := os.Create(filepath.Join(t.TempDir(), name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				files[i] = f
			}
			inv := applet.Process(Tmux)
			inv.Args = append([]string{"tmux"}, test.args...)
			inv.Env = append(applet.Environ{"HOME=" + dir}, test.env...)
			inv.Dir = dir
			inv.Stdin, inv.Stdout, inv.Stderr = files[0], files[1], files[2]
			res := run(context.Background(), inv)
			for i, want := range []string{"", test.out, test.errOut} {
				got, err := os.ReadFile(files[i].Name())
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != want {
					t.Errorf("descriptor %d holds %q, want %q", i, got, want)
				}
			}
			if res.Status != test.status {
				t.Errorf("status %d, want %d", res.Status, test.status)
			}
		})
	}
}
