//go:build unix && (!tinygo || linux)

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLogoutFile runs login shells that end in each way, and compares what
// ~/.bash_logout writes with what bash 5.3 writes. bash runs the file when
// exit or logout ends a login shell, under the names bash and sh, before
// the trap EXIT, and never in a subshell or at the end of a script.
func TestLogoutFile(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bash_logout"), []byte("echo logout $?\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The spawner of TinyGo passes each copy of a variable, so the old HOME
	// goes before the new one is added.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "HOME=") })
	env = append(env, asHail+"=1", "HOME="+home, systemProfileVar+"=/nonexistent")
	tests := []struct {
		name   string
		argv0  string
		script string
		want   string
		status int
	}{
		{"exit runs the file", "bash", "false; exit 3", "logout 1\n", 3},
		{"logout runs the file", "bash", "logout 4", "logout 0\n", 4},
		{"a login shell named -bash", "-bash", "exit", "logout 0\n", 0},
		{"the name sh", "sh", "exit 2", "logout 0\n", 2},
		{"exit in a function", "bash", "f() { exit 5; }; f", "logout 0\n", 5},
		{"the file runs before the trap EXIT", "bash", "trap 'echo trap' EXIT; exit", "logout 0\ntrap\n", 0},
		{"the end of the script runs no file", "bash", "echo end", "end\n", 0},
		{"a subshell runs no file", "bash", "(exit); echo $(exit); exit | cat; echo end", "\nend\n", 0},
		{"the name hail runs no file", "hail", "exit", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := []string{tt.argv0, "-c", tt.script}
			if tt.argv0[0] != '-' {
				args = []string{tt.argv0, "-l", "-c", tt.script}
			}
			stdout, stderr, st := runProgram(t, 30*time.Second, self, env, args...)
			if stdout != tt.want || st.Code != tt.status {
				t.Errorf("stdout, status = %q, %d, want %q, %d. stderr: %q", stdout, st.Code, tt.want, tt.status, stderr)
			}
		})
	}
}
