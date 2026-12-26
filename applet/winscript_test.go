package applet

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestWinScript checks the program that runs a script on Windows. The rules
// are the same on every system, so the test runs on each.
func TestWinScript(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	form := func(name string) string {
		p := filepath.Join(dir, name)
		if runtime.GOOS == "windows" {
			p = vfs.HostMSYS().Shell(p)
		}
		return p
	}
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	write("tool"+exe, "MZ")
	write("a.bat", "echo\r\n")
	write("prog", "MZ\x00")
	write("sh1", "#!/bin/sh\necho\n")
	write("sh2", "#! /usr/bin/bash -e\r\necho\r\n")
	write("env1", "#!/usr/bin/env tool\n")
	write("env2", "#!/usr/bin/env -S tool -x y\n")
	write("env3", "#!/usr/bin/env\n")
	write("other", "#!/opt/none/tool -v\n")
	write("lost", "#!/usr/bin/perl\n")
	write("text", "echo hi\n")
	write("empty", "")
	native := func(name string) string { return vfs.HostMSYS().Native(form(name)) }
	hail := form("hail" + exe)
	tests := []struct {
		name string
		self []string
		prog string
		args []string
		err  error
	}{
		{"a.bat", nil, form("a.bat"), []string{"x", "1"}, nil},
		{"prog", nil, form("prog"), []string{"x", "1"}, nil},
		{"sh1", []string{hail, "--applet=git"}, hail, []string{"sh", native("sh1"), "1"}, nil},
		{"sh2", []string{hail, "--applet=git"}, hail, []string{"bash", "-e", native("sh2"), "1"}, nil},
		{"sh1", nil, "", nil, fs.ErrNotExist},
		{"text", []string{hail, "--applet=git"}, hail, []string{"sh", native("text"), "1"}, nil},
		{"empty", []string{hail, "--applet=git"}, hail, []string{"sh", native("empty"), "1"}, nil},
		{"env1", nil, form("tool" + exe), []string{"tool", native("env1"), "1"}, nil},
		{"env2", nil, form("tool" + exe), []string{"tool", "-x", "y", native("env2"), "1"}, nil},
		{"env3", nil, "", nil, fs.ErrNotExist},
		{"other", nil, form("tool" + exe), []string{"tool", "-v", native("other"), "1"}, nil},
		{"lost", []string{hail, "--applet=git"}, "", nil, fs.ErrNotExist},
		{"gone", nil, "", nil, fs.ErrNotExist},
	}
	for _, tt := range tests {
		inv := &Invocation{FS: vfs.OS(), Dir: form(""), Env: Environ{"PATH=" + form("")}, Self: tt.self}
		prog, args, err := inv.winScript(form(tt.name), []string{"x", "1"})
		if tt.err != nil {
			if !errors.Is(err, tt.err) {
				t.Errorf("%s: %q %q, %v, want %v", tt.name, prog, args, err, tt.err)
			}
			continue
		}
		if err != nil || prog != tt.prog || !slices.Equal(args, tt.args) {
			t.Errorf("%s: %q %q, %v, want %q %q", tt.name, prog, args, err, tt.prog, tt.args)
		}
	}
}
