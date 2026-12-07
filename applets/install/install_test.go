package install

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of install and compares the answers with GNU
// install.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Install)
}

// fakeUsers is a database of users for the tests, with root as the user
// of the process.
type fakeUsers struct{}

// IDs returns the IDs of root.
func (fakeUsers) IDs() (applet.IDs, error) {
	return applet.IDs{}, nil
}

// LookupUser finds the user bob, 1001.
func (fakeUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	if byID && uid == 1001 || !byID && name == "bob" {
		return applet.User{Name: "bob", UID: 1001, GID: 1001}, nil
	}
	return applet.User{}, fmt.Errorf("user %q: %w", name, applet.ErrNotFound)
}

// LookupGroup finds the group staff, 50.
func (fakeUsers) LookupGroup(name string, gid int, byID bool) (applet.Group, error) {
	if byID && gid == 50 || !byID && name == "staff" {
		return applet.Group{Name: "staff", GID: 50}, nil
	}
	return applet.Group{}, fmt.Errorf("group %q: %w", name, applet.ErrNotFound)
}

// runAsRoot runs install as root on mem, in /w.
func runAsRoot(t *testing.T, mem *vfs.Mem, args ...string) (string, int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"install"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ(nil),
		Umask:  0o022,
		Host:   applet.Host{Users: fakeUsers{}},
		Applet: "install",
	}
	res := Install.Run(context.Background(), inv)
	return stderr.String(), res.Status
}

// TestOwner checks -o, -g, -p and -C as root. Owners differ from host to
// host, so the golden cases do not hold them.
func TestOwner(t *testing.T) {
	mem := vfs.NewMemAs(0, 0, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "a", Data: "a"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2000, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := mem.Chtimes("w/a", old, old, true); err != nil {
		t.Fatal(err)
	}
	owner := func(name string) (int, int, time.Time) {
		t.Helper()
		info, err := fs.Lstat(mem, name)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := vfs.StatOf(info)
		return st.UID, st.GID, info.ModTime()
	}
	if stderr, status := runAsRoot(t, mem, "-p", "-o", "bob", "-g", "staff", "a", "b"); stderr != "" || status != 0 {
		t.Fatalf("got %q, %d", stderr, status)
	}
	if uid, gid, mtime := owner("w/b"); uid != 1001 || gid != 50 || !mtime.Equal(old) {
		t.Errorf("b: %d:%d, %v", uid, gid, mtime)
	}
	if stderr, status := runAsRoot(t, mem, "-d", "-o", "1001", "d"); stderr != "" || status != 0 {
		t.Fatalf("-d: got %q, %d", stderr, status)
	}
	if uid, gid, _ := owner("w/d"); uid != 1001 || gid != 0 {
		t.Errorf("d: %d:%d", uid, gid)
	}
	// -C copies again when the owner differs from the user of the process.
	before, _ := fs.Lstat(mem, "w/b")
	if _, status := runAsRoot(t, mem, "-C", "a", "b"); status != 0 {
		t.Fatalf("-C: status %d", status)
	}
	after, _ := fs.Lstat(mem, "w/b")
	if uid, _, _ := owner("w/b"); uid != 0 || same(before, after) {
		t.Errorf("-C kept b of bob")
	}
	// It leaves a target that matches.
	before = after
	if _, status := runAsRoot(t, mem, "-C", "a", "b"); status != 0 {
		t.Fatalf("-C: status %d", status)
	}
	if after, _ := fs.Lstat(mem, "w/b"); !same(before, after) {
		t.Errorf("-C copied a target that matches")
	}
}
