//go:build linux && !wasip2

package vfs

import (
	"errors"
	"testing"
)

// TestXattrsWithoutProc checks the way that a directory takes to its entries
// when /proc is not there. macOS and the BSD systems always take it.
func TestXattrsWithoutProc(t *testing.T) {
	e := setupOS(t)
	x := needXattrs(t, e)
	writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
	if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
		t.Fatal(err)
	}
	if err := x.Setxattr(e.name("f"), "user.a", []byte("1"), true); err != nil {
		t.Fatal(err)
	}
	dir, err := OpenDir(e.fsys, e.name())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	get := func(name string, follow bool) (value []byte, err error) {
		err = dir.(*osDir).openXattrFile(name, follow, func(f xattrFile) (err error) {
			value, err = getXattr(f, "user.a")
			return err
		})
		return value, err
	}
	for _, test := range []struct {
		name   string
		follow bool
	}{{"f", false}, {"f", true}, {"l", true}} {
		if v, err := get(test.name, test.follow); err != nil || string(v) != "1" {
			t.Errorf("get of %s, follow %v = %q, %v", test.name, test.follow, v, err)
		}
	}
	if _, err := get("l", false); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("get of the link itself: error = %v", err)
	}
}
