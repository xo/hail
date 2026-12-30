package vfs

import (
	"errors"
	"io"
	"io/fs"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// TestTreeDir makes and moves entries in open directories of each backend.
func TestTreeDir(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		if err := Mkdir(e.fsys, e.name("top"), 0o755); err != nil {
			t.Fatal(err)
		}
		d, err := OpenDir(e.fsys, e.name("top"))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		top, ok := TreeDirOf(d)
		if !ok {
			t.Fatal("the directory is no TreeDir")
		}
		if err := top.Mkdir("sub", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := top.Mkdir("sub", 0o755); !errors.Is(err, fs.ErrExist) {
			t.Errorf("a second Mkdir = %v", err)
		}
		s, err := top.OpenDir("sub")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		sub := s.(TreeDir)
		write := func(d TreeDir, name, text string) {
			t.Helper()
			f, err := d.OpenFile(name, O_WRONLY|O_CREATE|O_EXCL, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(f, text); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
		read := func(d TreeDir, name string) string {
			t.Helper()
			f, err := d.OpenFile(name, O_RDONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		write(top, "a", "one")
		write(sub, "b", "two")
		if _, err := top.OpenFile("a", O_WRONLY|O_CREATE|O_EXCL, 0o644); !errors.Is(err, fs.ErrExist) {
			t.Errorf("O_EXCL on a file = %v", err)
		}
		for _, bad := range []string{"", ".", "..", "sub/b", "../top"} {
			if _, err := top.OpenFile(bad, O_RDONLY, 0); !errors.Is(err, fs.ErrInvalid) {
				t.Errorf("OpenFile(%q) = %v", bad, err)
			}
			if err := top.RenameTo("a", sub, bad); !errors.Is(err, fs.ErrInvalid) {
				t.Errorf("RenameTo(%q) = %v", bad, err)
			}
			if err := top.LinkTo("a", sub, bad); !errors.Is(err, fs.ErrInvalid) {
				t.Errorf("LinkTo(%q) = %v", bad, err)
			}
			if err := top.Mkdir(bad, 0o755); !errors.Is(err, fs.ErrInvalid) {
				t.Errorf("Mkdir(%q) = %v", bad, err)
			}
		}
		if err := top.RenameTo("a", sub, "b"); err != nil {
			t.Fatal(err)
		}
		if got := read(sub, "b"); got != "one" {
			t.Errorf("after RenameTo, b holds %q", got)
		}
		if _, err := top.Lstat("a"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("after RenameTo, a gives %v", err)
		}
		if err := sub.LinkTo("b", top, "c"); err != nil {
			t.Errorf("LinkTo: %v", err)
		} else if x, err := top.Lstat("c"); err != nil {
			t.Error(err)
		} else if y, err := sub.Lstat("b"); err != nil || !SameFile(x, y) {
			t.Errorf("LinkTo made another file (%v)", err)
		}
		when := time.Unix(1e9, 0)
		if err := sub.Chtimes("b", time.Time{}, when); err != nil {
			t.Error(err)
		} else if fi, err := sub.Lstat("b"); err != nil || !fi.ModTime().Equal(when) {
			t.Errorf("the time is %v (%v)", fi.ModTime(), err)
		}
		if err := top.Symlink("sub/b", "l"); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("no symbolic links: %v", err)
			}
			t.Fatal(err)
		}
		if text, err := top.ReadLink("l"); err != nil || text != "sub/b" {
			t.Errorf("ReadLink = %q, %v", text, err)
		}
		if _, err := top.OpenFile("l", O_RDONLY, 0); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("OpenFile on a link = %v", err)
		}
		if _, err := top.OpenFile("l", O_WRONLY|O_TRUNC, 0); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("OpenFile to write on a link = %v", err)
		}
		if got := read(sub, "b"); got != "one" {
			t.Errorf("the target of the link holds %q", got)
		}
		if runtime.GOOS == "windows" {
			return
		}
		if err := top.Chtimes("l", when, when); err != nil {
			t.Error(err)
		} else if fi, err := top.Lstat("l"); err != nil || !fi.ModTime().Equal(when) {
			t.Errorf("the time of the link is %v (%v)", fi.ModTime(), err)
		}
		if err := top.Mknod("p", fs.ModeNamedPipe|0o600, 0); err != nil {
			t.Error(err)
		} else if fi, err := top.Lstat("p"); err != nil || fi.Mode() != fs.ModeNamedPipe|0o600 {
			t.Errorf("the pipe has the mode %v (%v)", fi.Mode(), err)
		}
	})
}

// TestTreeDirItself changes the open directory itself through the name ".".
func TestTreeDirItself(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		if err := Mkdir(e.fsys, e.name("own"), 0o755); err != nil {
			t.Fatal(err)
		}
		d, err := OpenDir(e.fsys, e.name("own"))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		top, ok := TreeDirOf(d)
		if !ok {
			t.Fatal("the directory is no TreeDir")
		}
		if err := top.Chmod(".", 0o700); err != nil {
			t.Errorf("Chmod: %v", err)
		}
		when := time.Unix(1_500_000_000, 0)
		if err := top.Chtimes(".", time.Time{}, when); err != nil {
			t.Errorf("Chtimes: %v", err)
		}
		fi, err := top.Lstat(".")
		if err != nil {
			t.Fatal(err)
		}
		if !fi.IsDir() || !fi.ModTime().Equal(when) || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700 {
			t.Errorf("Lstat gives %v and %v", fi.Mode(), fi.ModTime())
		}
	})
}
