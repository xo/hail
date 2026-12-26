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
		"UTC":                 "UTC0",
		"Asia/Jakarta":        "WIB-7",
		"Asia/Kolkata":        "IST-5:30",
		"America/St_Johns":    "NST3:30NDT2:30,M3.2.0/2,M11.1.0/2",
		"America/New_York":    "EST5EDT4,M3.2.0/2,M11.1.0/2",
		"Europe/Berlin":       "CET-1CEST-2,M3.5.0/2,M10.5.0/3",
		"Australia/Sydney":    "AEST-10AEDT-11,M10.1.0/2,M4.1.0/3",
		"America/Sao_Paulo":   "<-03>3",
		"America/Nuuk":        "<-02>2<-01>1,M3.5.0/-1,M10.5.0/0",
		"Asia/Jerusalem":      "IST-2IDT-3,M3.4.4/26,M10.5.0/2",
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

// TestZoneFile reads the files of a few zones back, and compares them with the
// zones at the changes of the clock and between them.
func TestZoneFile(t *testing.T) {
	for _, name := range []string{
		"UTC", "Asia/Tokyo", "America/New_York", "America/Havana", "Europe/Dublin", "Africa/Casablanca",
		"Australia/Lord_Howe", "Pacific/Apia", "America/Sao_Paulo", "Asia/Gaza", "America/Nuuk", "Asia/Jerusalem",
	} {
		want, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := time.LoadLocationFromTZData(name, ZoneFile(want))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		at := time.Date(1850, time.January, 1, 0, 0, 0, 0, time.UTC)
		for n := 0; at.Year() < 2150 && n < 10_000; n++ {
			for _, at := range []time.Time{at.Add(-time.Second), at} {
				g, w := at.In(got), at.In(want)
				if g.Format("2006-01-02 15:04:05 MST -07:00:00") != w.Format("2006-01-02 15:04:05 MST -07:00:00") || g.IsDST() != w.IsDST() {
					t.Fatalf("%s: got %v, want %v", name, g, w)
				}
			}
			_, end := at.In(want).ZoneBounds()
			if end.IsZero() || end.Sub(at) > 100*24*time.Hour {
				end = at.Add(100 * 24 * time.Hour)
			}
			at = end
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
