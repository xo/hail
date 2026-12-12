package app

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/xo/hail/env"
	"github.com/xo/hail/vfs"
)

// TestCreateConfigDir checks that hail makes its configuration directory
// and the parents above it, with a config.yaml whose keys are commented
// out, and that it leaves a directory that exists as it is (W143).
func TestCreateConfigDir(t *testing.T) {
	ns := vfs.OS()
	dir := filepath.Join(t.TempDir(), "config", "hail")
	file := filepath.Join(dir, env.FileName)
	if err := createConfigDir(ns, dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, env.DefaultConfig()) {
		t.Errorf("%s holds:\n%s\nwant the default", file, data)
	}
	if runtime.GOOS != "windows" {
		for _, f := range []struct {
			path string
			mode os.FileMode
		}{
			{dir, os.ModeDir | 0o700},
			{file, 0o600},
		} {
			info, err := os.Stat(f.path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode() != f.mode {
				t.Errorf("%s has the mode %v, want %v", f.path, info.Mode(), f.mode)
			}
		}
	}
	// A directory that exists stays as it is, without the file that the
	// user deleted, and with the files that the user wrote.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "functions.sh")
	if err := os.WriteFile(other, []byte("f() { :; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := createConfigDir(ns, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Errorf("hail wrote %s again, in a directory that exists", file)
	}
	if _, err := os.Stat(other); err != nil {
		t.Error(err)
	}
}

// TestCreateConfigDirError checks that hail reports a directory that it
// cannot make, and writes no file.
func TestCreateConfigDirError(t *testing.T) {
	base := t.TempDir()
	block := filepath.Join(base, "file")
	if err := os.WriteFile(block, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := createConfigDir(vfs.OS(), filepath.Join(block, "hail")); err == nil {
		t.Error("createConfigDir under a file gave no error")
	}
}
