package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// TestDevice checks the rules for a file system whose root is a device of
// Windows. A plain file stands for the device, so that the test runs on every
// system and that a fault harms no device.
func TestDevice(t *testing.T) {
	p := filepath.Join(t.TempDir(), "device")
	if err := os.WriteFile(p, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &osFS{root: p, device: true}
	file, err := f.OpenFile(".", O_WRONLY|O_TRUNC, 0)
	if err != nil {
		t.Fatalf("opening the device with O_TRUNC: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	_, exclErr := f.OpenFile(".", O_WRONLY|O_CREATE|O_EXCL, 0o600)
	for _, tt := range []struct {
		name string
		err  error
		want syscall.Errno
	}{
		{"O_EXCL", exclErr, syscall.EEXIST},
		{"Remove", f.Remove("."), syscall.EACCES},
		{"Rename", f.Rename(".", "x"), syscall.EACCES},
		{"Chmod", f.Chmod(".", 0o644), syscall.EPERM},
		{"Truncate", f.Truncate(".", 0), syscall.EINVAL},
	} {
		if !errors.Is(tt.err, tt.want) {
			t.Errorf("%s: the error is %v, want %v", tt.name, tt.err, tt.want)
		}
	}
	if data, err := os.ReadFile(p); err != nil || string(data) != "abc" {
		t.Errorf("the device holds %q, %v, want %q", data, err, "abc")
	}
}

// TestNullDevice opens /dev/null through the namespace of the system. On
// Windows it is the device NUL.
func TestNullDevice(t *testing.T) {
	if runtime.GOOS == "js" || runtime.GOOS == "wasip1" {
		t.Skip("the host gives the devices")
	}
	fsys, name, err := OS().Resolve("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	for _, stat := range []func(fs.FS, string) (fs.FileInfo, error){fs.Stat, fs.Lstat} {
		if fi, err := stat(fsys, name); err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
			t.Errorf("the information of /dev/null is %v, %v, want a device", fi, err)
		}
	}
	file, err := OpenFile(fsys, name, O_WRONLY|O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("x")); err != nil {
		t.Error(err)
	}
	if err := file.Close(); err != nil {
		t.Error(err)
	}
	if data, err := fs.ReadFile(fsys, name); err != nil || len(data) != 0 {
		t.Errorf("/dev/null holds %q, %v, want nothing", data, err)
	}
}
