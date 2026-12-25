//go:build !tinygo && !js && !wasip1

package host

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	_ "time/tzdata" // Windows has no zones of its own for LoadLocation

	"github.com/xo/hail/vfs"
)

// TestZone checks the text of TZ for zones with and without summer time.
func TestZone(t *testing.T) {
	now := time.Date(2026, time.July, 1, 12, 0, 0, 0, time.UTC)
	for name, want := range map[string]string{
		"UTC":                 "<+00>-0",
		"Asia/Jakarta":        "<+07>-7",
		"Asia/Kolkata":        "<+0530>-5:30",
		"America/St_Johns":    "<-0330>3:30<-0230>2:30,M3.2.0/2,M11.1.0/2",
		"America/New_York":    "<-05>5<-04>4,M3.2.0/2,M11.1.0/2",
		"Europe/Berlin":       "<+01>-1<+02>-2,M3.5.0/2,M10.5.0/3",
		"Australia/Sydney":    "<+10>-10<+11>-11,M10.1.0/2,M4.1.0/3",
		"Australia/Lord_Howe": "<+1030>-10:30<+11>-11,M10.1.0/2,M4.1.0/2",
	} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := Zone(now, loc); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

// TestDrivePath checks the paths of Windows that follow the directory of an
// interpreter.
func TestDrivePath(t *testing.T) {
	for name, want := range map[string]string{
		"c/dir/C:/x/y": "C:/x/y",
		`c/dir/C:\x\y`: "C:/x/y",
		"C:/x":         "C:/x",
		"c/C:/a/D:/b":  "D:/b",
		"c/dir/x":      "",
		"":             "",
		"c/dir/ab:c/x": "",
		"c/dir/1:/x":   "",
	} {
		if got := drivePath(name); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
}

// TestFS checks each operation of FS on the files of the system, with the
// names that the runtimes give.
func TestFS(t *testing.T) {
	dir := t.TempDir()
	// The name of dir in the form of the shell, with no leading slash.
	root := strings.TrimPrefix(vfs.HostMSYS().Shell(dir), "/")
	f := FS{NS: vfs.OS()}
	defer f.Close()
	if err := f.Mkdir(root+"/d", 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := f.OpenFile(root+"/d/a", os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, "text"); err != nil {
		t.Error(err)
	}
	if err := file.Close(); err != nil {
		t.Error(err)
	}
	// The file is where the system has it.
	if b, err := os.ReadFile(filepath.Join(dir, "d", "a")); err != nil || string(b) != "text" {
		t.Errorf("got %q, %v", b, err)
	}
	when := time.Date(2020, time.May, 6, 7, 8, 9, 0, time.UTC)
	if err := f.Chtimes(root+"/d/a", when, when); err != nil {
		t.Error(err)
	}
	if fi, err := f.Stat(root + "/d/a"); err != nil || !fi.ModTime().Equal(when) || fi.Size() != 4 {
		t.Errorf("stat: %v, %v", fi, err)
	}
	if err := f.Chmod(root+"/d/a", 0o600); err != nil {
		t.Error(err)
	}
	if err := f.Link(root+"/d/a", root+"/d/b"); err != nil {
		t.Error(err)
	}
	if err := f.Rename(root+"/d/b", root+"/d/c"); err != nil {
		t.Error(err)
	}
	if err := f.Unlink(root + "/d"); !errors.Is(err, syscall.EISDIR) {
		t.Errorf("unlink of a directory: %v", err)
	}
	if err := f.Rmdir(root + "/d/c"); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("rmdir of a file: %v", err)
	}
	if _, err := f.OpenFile(root+"/d/none", os.O_RDONLY, 0); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("open of no file: %v", err)
	}
	for _, name := range []string{"/d/a", "/d/c"} {
		if err := f.Unlink(root + name); err != nil {
			t.Error(err)
		}
	}
	if err := f.Rmdir(root + "/d"); err != nil {
		t.Error(err)
	}
	for _, name := range []string{"", "."} {
		if fi, err := f.Stat(name); err != nil || !fi.IsDir() {
			t.Errorf("stat of the root %q: %v, %v", name, fi, err)
		}
	}
}
