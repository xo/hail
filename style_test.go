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

// TestListStyles checks that --list-styles lists the bundled styles, one
// name a line, with onedark among them.
func TestListStyles(t *testing.T) {
	stdout, stderr, st := runHail(t, 10*time.Second, "--list-styles")
	names := strings.Fields(stdout)
	if st.Code != 0 || stderr != "" || !slices.Contains(names, "onedark") || !slices.Contains(names, "dracula") || !slices.IsSorted(names) {
		t.Errorf("--list-styles: status %v, stderr %q, stdout %q", st, stderr, stdout)
	}
}

// TestPreviewStyle checks that --preview-style shows a bundled style and a
// style file, with no colors when standard output is not a terminal, and
// that a name that no style has is an error.
func TestPreviewStyle(t *testing.T) {
	stdout, stderr, st := runHail(t, 10*time.Second, "--preview-style", "onedark")
	if st.Code != 0 || stderr != "" || !strings.HasPrefix(stdout, "onedark: github.com/joshdick/onedark.vim ") || !strings.Contains(stdout, "greet() {") || strings.Contains(stdout, "\x1b") {
		t.Errorf("--preview-style onedark: status %v, stderr %q, stdout %q", st, stderr, stdout)
	}
	file := filepath.Join(t.TempDir(), "mine.json")
	if err := os.WriteFile(file, []byte(`{"name": "mine", "source": "made by hand", "default": "#d0d0d0", "captures": {}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, st = runHail(t, 10*time.Second, "--preview-style", file)
	if st.Code != 0 || stderr != "" || !strings.HasPrefix(stdout, "mine: made by hand\n") {
		t.Errorf("--preview-style %s: status %v, stderr %q, stdout %q", file, st, stderr, stdout)
	}
	stdout, stderr, st = runHail(t, 10*time.Second, "--preview-style", "nope")
	if want := `hail: --preview-style: "nope": no style has this name (hail --list-styles lists them)` + "\n"; st.Code != 1 || stderr != want || stdout != "" {
		t.Errorf("--preview-style nope: status %v, stderr %q, want %q, stdout %q", st, stderr, want, stdout)
	}
}

// TestStyleOptionsUnderBash checks that hail under the name bash refuses
// the options of the styles, as bash refuses an option that it does not
// have (D19).
func TestStyleOptionsUnderBash(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	for _, opt := range []string{"--list-styles", "--preview-style"} {
		_, stderr, st := runProgram(t, 10*time.Second, self, append(os.Environ(), asHail+"=1"), "bash", opt)
		if want := "bash: " + opt + ": invalid option\n"; st.Code != 2 || !strings.HasPrefix(stderr, want) {
			t.Errorf("bash %s: status %v, stderr %q, want it to start with %q", opt, st, stderr, want)
		}
	}
	stdout, _, _ := runProgram(t, 10*time.Second, self, append(os.Environ(), asHail+"=1"), "bash", "--help")
	if strings.Contains(stdout, "--list-styles") {
		t.Errorf("bash --help names --list-styles: %q", stdout)
	}
	stdout, _, _ = runHail(t, 10*time.Second, "--help")
	if !strings.Contains(stdout, "--list-styles") || !strings.Contains(stdout, "--preview-style") {
		t.Errorf("hail --help does not name the options of the styles: %q", stdout)
	}
}
