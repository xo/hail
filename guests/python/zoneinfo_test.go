//go:build !tinygo && !js && !wasip1

package python

import (
	"io/fs"
	"os"
	"slices"
	"testing"

	pyfs "github.com/goccy/go-python/fs"
)

// TestZones reads the folder of zones as the interpreter does.
func TestZones(t *testing.T) {
	names := zoneList()
	if !slices.IsSorted(names) || len(names) < 400 {
		t.Fatalf("zones.txt has %d names, sorted: %t", len(names), slices.IsSorted(names))
	}
	lib := pyfs.NewMemFS()
	z, err := newZones(lib)
	if err != nil {
		t.Fatal(err)
	}
	stat := func(name string) (fs.FileMode, bool) {
		t.Helper()
		if err := z.prepare(name, false); err != nil {
			t.Fatal(err)
		}
		fi, err := lib.Stat(name)
		if err != nil {
			return 0, false
		}
		return fi.Mode().Type(), true
	}
	for _, tt := range []struct {
		name string
		mode fs.FileMode
		ok   bool
	}{
		{zoneDir, fs.ModeDir, true},
		{zoneDir + "/America", fs.ModeDir, true},
		{zoneDir + "/America/Argentina/Ushuaia", 0, true},
		{zoneDir + "/UTC", 0, true},
		{zoneDir + "/America/Nope", 0, false},
		{zoneDir + "/Amer", 0, false},
		{zoneDir + "x/UTC", 0, false},
		{"UTC", 0, false},
	} {
		if mode, ok := stat(tt.name); mode != tt.mode || ok != tt.ok {
			t.Errorf("%s: got %v, %t, want %v, %t", tt.name, mode, ok, tt.mode, tt.ok)
		}
	}
	if len(z.made) != 2 {
		t.Errorf("made %d zones, want only the 2 that were asked for", len(z.made))
	}
	if err := z.prepare(zoneDir, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		f, err := lib.OpenFile(zoneDir+"/"+name, os.O_RDONLY, 0)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		magic := make([]byte, 4)
		if _, err := f.Read(magic); err != nil || string(magic) != "TZif" {
			t.Errorf("%s starts with %q, %v", name, magic, err)
		}
		_ = f.Close()
	}
}
