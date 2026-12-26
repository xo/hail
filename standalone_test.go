//go:build unix && !tinygo && !386 && !arm && !mips && !mipsle

package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestStandalone builds the standalone binaries of the guests and runs them
// with no hail on PATH (D95).
func TestStandalone(t *testing.T) {
	if testing.Short() {
		t.Skip("the test builds four programs")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	names := []string{"perl", "python", "python3", "tmux"}
	args := []string{"build", "-o", dir + "/"}
	for _, name := range names {
		args = append(args, "./cmd/"+name)
	}
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		t.Fatalf("go %q: %v: %s", args, err, out)
	}
	output := func(t *testing.T, name string, args ...string) (string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(dir, name), args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "LC_ALL=C.UTF-8"}
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil {
			t.Fatal(err)
		}
		return string(out), cmd.ProcessState.ExitCode()
	}
	for _, test := range []struct {
		name string
		args []string
		out  string
		code int
	}{
		{"perl", []string{"-e", "print `echo child`; exit 3"}, "child\n", 3},
		{"python", []string{"-V"}, "Python 3.14.6\n", 0},
		{"python3", []string{"-c", `import subprocess, sys; print(subprocess.check_output(["echo", "child"], text=True), end=""); sys.exit(4)`}, "child\n", 4},
		{"tmux", []string{"-V"}, "tmux next-3.9\n", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if out, code := output(t, test.name, test.args...); out != test.out || code != test.code {
				t.Errorf("%s %q = %q, %d, want %q, %d", test.name, test.args, out, code, test.out, test.code)
			}
		})
	}
	// The server of tmux is a copy of the standalone binary.
	t.Run("server of tmux", func(t *testing.T) {
		checkTmux(t, func(args ...string) run {
			t.Helper()
			return runProgram(t, filepath.Join(dir, "tmux"), dir, "", tmuxEnv(dir, "PATH=/usr/bin:/bin"), append([]string{"tmux"}, args...)...)
		})
	})
}
