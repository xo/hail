//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestBashPath finds $BASH from the name that hail runs under, as bash
// does, and takes the path of the binary when the name leads elsewhere.
func TestBashPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "hail")
	other := filepath.Join(dir, "other")
	for _, name := range []string{exe, other} {
		if err := os.WriteFile(name, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(bin, "bash")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(bin, "sh")); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, path, want string }{
		{filepath.Join(bin, "bash"), "", filepath.Join(bin, "bash")},
		{"-" + filepath.Join(bin, "bash"), "", filepath.Join(bin, "bash")},
		{"./bin/bash", "", dir + "/bin/bash"},
		{"bin/../bin/bash", "", dir + "/bin/../bin/bash"},
		{"../" + filepath.Base(dir) + "/bin/bash", "", dir + "/../" + filepath.Base(dir) + "/bin/bash"},
		{"bash", "/nonexistent:" + bin, filepath.Join(bin, "bash")},
		{"-bash", bin, filepath.Join(bin, "bash")},
		{"bash", "/nonexistent", exe},
		{"sh", bin, exe},
		{filepath.Join(bin, "sh"), "", exe},
		{"hail", "", exe},
	} {
		if got := bashPath(vfs.OS(), tt.name, dir, tt.path, exe); got != tt.want {
			t.Errorf("bashPath(%q, PATH=%q) = %q, want %q", tt.name, tt.path, got, tt.want)
		}
	}
}
