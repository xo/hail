package vfs

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"
)

// TestMemAs checks that two views of one Mem share the files, and that
// each makes its files as its own user and checks the bits for that user.
func TestMemAs(t *testing.T) {
	root := NewMemAs(0, 0, nil)
	user := root.As(1000, 1000, []int{1000, 100})
	if err := root.Mkdir("etc", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := user.Mkdir("etc/x", 0o755); !errors.Is(err, syscall.EACCES) {
		t.Errorf("mkdir etc/x as the user = %v, want EACCES", err)
	}
	if err := root.Mkdir("home", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := root.Chown("home", 1000, 1000); err != nil {
		t.Fatal(err)
	}
	f, err := user.OpenFile("home/f", O_WRONLY|O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		m        *Mem
		name     string
		uid, gid int
	}{{root, "etc", 0, 0}, {root, "home/f", 1000, 1000}, {user, "home/f", 1000, 1000}} {
		info, err := fs.Stat(c.m, c.name)
		if err != nil {
			t.Fatal(err)
		}
		st, ok := StatOf(info)
		if !ok || st.UID != c.uid || st.GID != c.gid {
			t.Errorf("%s: owner %d:%d, want %d:%d", c.name, st.UID, st.GID, c.uid, c.gid)
		}
	}
	if err := user.Chown("home/f", 0, -1); !errors.Is(err, syscall.EPERM) {
		t.Errorf("chown home/f to 0 as the user = %v, want EPERM", err)
	}
}
