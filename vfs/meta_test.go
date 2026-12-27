package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

// needUnix skips a test that needs a feature of Unix on the os backend.
func needUnix(t *testing.T, e env) {
	t.Helper()
	if _, ok := e.fsys.(*Mem); !ok && (runtime.GOOS == "windows" || runtime.GOOS == "js" || runtime.GOOS == "wasip1") {
		t.Skip("the os backend of this platform lacks the feature")
	}
}

// statOf returns the details of the named file, and fails the test when
// the backend does not give them.
func statOf(t *testing.T, fsys fs.FS, name string) (fs.FileInfo, *FileStat) {
	t.Helper()
	info, err := fs.Lstat(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := StatOf(info)
	if !ok {
		t.Fatalf("StatOf(%s) gives nothing", name)
	}
	return info, st
}

// meta is the table of the tests of the interfaces of meta.go, which run
// against each backend.
var meta = []struct {
	name string
	run  func(*testing.T, env)
}{
	{"chmod", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Chmod(e.fsys, e.name("f"), 0o4710|fs.ModeSetuid); err != nil {
			t.Fatal(err)
		}
		info, _ := statOf(t, e.fsys, e.name("f"))
		if info.Mode()&(modeBits) != fs.ModeSetuid|0o710 {
			t.Errorf("mode = %v, want setuid and 0710", info.Mode())
		}
		if err := Chmod(e.fsys, e.name("missing"), 0o644); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("chmod of a missing file: error = %v", err)
		}
	}},
	{"stat details", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "hello", O_CREATE)
		_, st := statOf(t, e.fsys, e.name("f"))
		if st.UID != os.Getuid() || st.GID != os.Getgid() && runtime.GOOS == "linux" {
			t.Errorf("owner = %d:%d, want %d:%d", st.UID, st.GID, os.Getuid(), os.Getgid())
		}
		if st.Nlink != 1 || st.Ino == 0 {
			t.Errorf("nlink = %d, ino = %d", st.Nlink, st.Ino)
		}
		if time.Since(st.Mtime) > time.Minute || time.Since(st.Ctime) > time.Minute {
			t.Errorf("times = %v %v", st.Mtime, st.Ctime)
		}
	}},
	{"exchange", func(t *testing.T, e env) {
		if _, ok := e.fsys.(*Mem); !ok && runtime.GOOS != "linux" {
			t.Skip("only Linux swaps two files in one step")
		}
		writeFile(t, e.fsys, e.name("a"), "a", O_CREATE)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("d", "x"), "x", O_CREATE)
		if err := Exchange(e.fsys, e.name("a"), e.name("d")); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, e.fsys, e.name("d")); got != "a" {
			t.Errorf("d holds %q, want %q", got, "a")
		}
		if got := readFile(t, e.fsys, e.name("a", "x")); got != "x" {
			t.Errorf("a/x holds %q, want %q", got, "x")
		}
		if err := Exchange(e.fsys, e.name("a"), e.name("missing")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("exchange with a missing file: error = %v", err)
		}
		if err := Exchange(e.fsys, e.name("a"), e.name("a", "x")); !errors.Is(err, syscall.EINVAL) && !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("exchange of a directory and its entry: error = %v", err)
		}
	}},
	{"chown to the same owner", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Chown(e.fsys, e.name("f"), -1, -1); err != nil {
			t.Error(err)
		}
		if err := Lchown(e.fsys, e.name("f"), os.Getuid(), -1); err != nil {
			t.Error(err)
		}
		if isRoot() {
			return
		}
		if err := Chown(e.fsys, e.name("f"), os.Getuid()+1, -1); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("chown to another user: error = %v", err)
		}
	}},
	{"chtimes", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		at := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
		mt := time.Date(2002, 3, 4, 5, 6, 7, 0, time.UTC)
		if err := Chtimes(e.fsys, e.name("f"), at, mt, true); err != nil {
			t.Fatal(err)
		}
		_, st := statOf(t, e.fsys, e.name("f"))
		if !st.Atime.Equal(at) || !st.Mtime.Equal(mt) {
			t.Errorf("times = %v %v, want %v %v", st.Atime, st.Mtime, at, mt)
		}
		if err := Chtimes(e.fsys, e.name("f"), time.Time{}, at, true); err != nil {
			t.Fatal(err)
		}
		_, st = statOf(t, e.fsys, e.name("f"))
		if !st.Atime.Equal(at) || !st.Mtime.Equal(at) {
			t.Errorf("times after a zero atime = %v %v, want %v %v", st.Atime, st.Mtime, at, at)
		}
		needSymlink(t, e)
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if err := Chtimes(e.fsys, e.name("l"), mt, mt, false); err != nil {
			t.Fatal(err)
		}
		_, st = statOf(t, e.fsys, e.name("l"))
		if !st.Mtime.Equal(mt) {
			t.Errorf("time of the link = %v, want %v", st.Mtime, mt)
		}
		_, st = statOf(t, e.fsys, e.name("f"))
		if !st.Mtime.Equal(at) {
			t.Errorf("time of the file under the link = %v, want %v", st.Mtime, at)
		}
	}},
	{"chtimes to now", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
		// recent reports whether got is a time of this test. A file system
		// can round a time down, and the clock of the kernel can be a little
		// behind.
		start := time.Now().Add(-3 * time.Second)
		recent := func(got time.Time) bool {
			return got.After(start) && got.Before(time.Now().Add(3*time.Second))
		}
		for _, tt := range []struct{ atime, mtime time.Time }{
			{Now, Now}, {Now, time.Time{}}, {time.Time{}, Now}, {Now, old}, {old, Now},
		} {
			if err := Chtimes(e.fsys, e.name("f"), old, old, true); err != nil {
				t.Fatal(err)
			}
			if err := Chtimes(e.fsys, e.name("f"), tt.atime, tt.mtime, true); err != nil {
				t.Fatal(err)
			}
			_, st := statOf(t, e.fsys, e.name("f"))
			if a, m := isNow(tt.atime), isNow(tt.mtime); recent(st.Atime) != a || recent(st.Mtime) != m ||
				!a && !st.Atime.Equal(old) || !m && !st.Mtime.Equal(old) {
				t.Errorf("times = %v %v, want now %t %t", st.Atime, st.Mtime, a, m)
			}
		}
		needSymlink(t, e)
		if err := Chtimes(e.fsys, e.name("f"), old, old, true); err != nil {
			t.Fatal(err)
		}
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if err := Chtimes(e.fsys, e.name("l"), old, old, false); err != nil {
			t.Fatal(err)
		}
		if err := Chtimes(e.fsys, e.name("l"), Now, Now, false); err != nil {
			t.Fatal(err)
		}
		if _, st := statOf(t, e.fsys, e.name("l")); !recent(st.Mtime) {
			t.Errorf("time of the link = %v, want now", st.Mtime)
		}
		if _, st := statOf(t, e.fsys, e.name("f")); !st.Mtime.Equal(old) {
			t.Errorf("time of the file under the link = %v, want %v", st.Mtime, old)
		}
	}},
	{"link", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "data", O_CREATE)
		if err := Link(e.fsys, e.name("f"), e.name("g")); err != nil {
			t.Fatal(err)
		}
		_, sf := statOf(t, e.fsys, e.name("f"))
		_, sg := statOf(t, e.fsys, e.name("g"))
		if sf.Ino != sg.Ino || sf.Dev != sg.Dev || sf.Nlink != 2 {
			t.Errorf("f %d/%d links %d, g %d/%d", sf.Dev, sf.Ino, sf.Nlink, sg.Dev, sg.Ino)
		}
		if err := Remove(e.fsys, e.name("f")); err != nil {
			t.Fatal(err)
		}
		_, sg = statOf(t, e.fsys, e.name("g"))
		if b, err := fs.ReadFile(e.fsys, e.name("g")); err != nil || string(b) != "data" || sg.Nlink != 1 {
			t.Errorf("g = %q, %v, links %d", b, err, sg.Nlink)
		}
		if err := Link(e.fsys, e.name("g"), e.name("g")); !errors.Is(err, fs.ErrExist) {
			t.Errorf("link onto itself: error = %v", err)
		}
		var le *os.LinkError
		if err := Link(e.fsys, e.name("missing"), e.name("h")); !errors.As(err, &le) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("link of a missing file: error = %v", err)
		}
	}},
	{"mknod", func(t *testing.T, e env) {
		needUnix(t, e)
		if err := Mknod(e.fsys, e.name("p"), fs.ModeNamedPipe|0o640, 0); err != nil {
			t.Fatal(err)
		}
		if err := Mknod(e.fsys, e.name("r"), 0o600, 0); err != nil {
			t.Fatal(err)
		}
		if err := Mkfifo(e.fsys, e.name("q"), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]fs.FileMode{"p": fs.ModeNamedPipe | 0o640, "r": 0o600, "q": fs.ModeNamedPipe | 0o600} {
			info, _ := statOf(t, e.fsys, e.name(name))
			if info.Mode() != want {
				t.Errorf("mode of %s = %v, want %v", name, info.Mode(), want)
			}
		}
		if isRoot() {
			return
		}
		if err := Mknod(e.fsys, e.name("c"), fs.ModeDevice|fs.ModeCharDevice|0o600, 0x0103); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("mknod of a device: error = %v, want one for permission", err)
		}
	}},
	{"truncate", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "hello", O_CREATE)
		if err := Truncate(e.fsys, e.name("f"), 2); err != nil {
			t.Fatal(err)
		}
		if b, _ := fs.ReadFile(e.fsys, e.name("f")); string(b) != "he" {
			t.Errorf("after a cut: %q", b)
		}
		if err := Truncate(e.fsys, e.name("f"), 4); err != nil {
			t.Fatal(err)
		}
		if b, _ := fs.ReadFile(e.fsys, e.name("f")); string(b) != "he\x00\x00" {
			t.Errorf("after a growth: %q", b)
		}
		f, err := OpenFile(e.fsys, e.name("f"), O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		tr, ok := f.(interface {
			Truncate(int64) error
			Sync() error
		})
		if !ok {
			t.Fatalf("%T has no Truncate and Sync", f)
		}
		if err := tr.Truncate(1); err != nil {
			t.Error(err)
		}
		if err := tr.Sync(); err != nil {
			t.Error(err)
		}
		if b, _ := fs.ReadFile(e.fsys, e.name("f")); string(b) != "h" {
			t.Errorf("after a cut through the file: %q", b)
		}
		if err := Sync(e.fsys); err != nil {
			t.Error(err)
		}
	}},
	{"statfs", func(t *testing.T, e env) {
		st, err := StatFilesystem(e.fsys, e.name())
		if errors.Is(err, errors.ErrUnsupported) {
			t.Skip(err)
		}
		if err != nil {
			t.Fatal(err)
		}
		if st.Bsize <= 0 || st.Blocks == 0 || st.Bfree > st.Blocks {
			t.Errorf("statfs = %+v", st)
		}
	}},
	{"open flags", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if _, err := OpenFile(e.fsys, e.name("f"), O_RDONLY|O_DIRECTORY, 0); !errors.Is(err, syscall.ENOTDIR) {
			t.Errorf("O_DIRECTORY on a file: error = %v", err)
		}
		if f, err := OpenFile(e.fsys, e.name(), O_RDONLY|O_DIRECTORY, 0); err != nil {
			t.Errorf("O_DIRECTORY on a directory: %v", err)
		} else {
			f.Close()
		}
		needSymlink(t, e)
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenFile(e.fsys, e.name("l"), O_RDONLY|O_NOFOLLOW, 0); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("O_NOFOLLOW on a link: error = %v", err)
		}
	}},
	{"links with a dot", func(t *testing.T, e env) {
		needSymlink(t, e)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("d", "f"), "x", O_CREATE)
		for name, target := range map[string]string{"dot": ".", "inside": "./d/.", "up": "d/./../d"} {
			if err := Symlink(e.fsys, target, e.name(name)); err != nil {
				t.Fatal(err)
			}
			p := e.name(name, "f")
			if target == "." {
				p = e.name(name, "d", "f")
			}
			if b, err := fs.ReadFile(e.fsys, p); err != nil || string(b) != "x" {
				t.Errorf("a file through a link to %q: %q, %v", target, b, err)
			}
		}
	}},
	{"open directory", func(t *testing.T, e env) {
		needUnix(t, e)
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("d", "g"), "y", O_CREATE)
		top, err := OpenDir(e.fsys, e.name())
		if err != nil {
			t.Fatal(err)
		}
		defer top.Close()
		entries, err := top.ReadDir()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range entries {
			names = append(names, d.Name())
		}
		if slices.Sort(names); !slices.Equal(names, []string{"d", "f"}) {
			t.Errorf("entries = %q", names)
		}
		if info, err := top.Lstat("f"); err != nil || info.Size() != 1 {
			t.Errorf("lstat f: %v, %v", info, err)
		}
		if _, err := top.OpenDir("f"); !errors.Is(err, syscall.ENOTDIR) {
			t.Errorf("opendir of a file: error = %v", err)
		}
		if _, err := top.Lstat("a/b"); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("lstat of a name with a slash: error = %v", err)
		}
		d, err := top.OpenDir("d")
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Chmod("g", 0o600); err != nil {
			t.Error(err)
		}
		if err := d.Lchown("g", -1, -1); err != nil {
			t.Error(err)
		}
		if err := top.Remove("d", true); !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, syscall.EEXIST) {
			t.Errorf("remove of a full directory: error = %v", err)
		}
		writeFile(t, e.fsys, e.name("d", "h"), "z", O_CREATE)
		if err := d.Rename("g", "h"); err != nil {
			t.Error(err)
		}
		if info, err := d.Lstat("h"); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("lstat after the rename: %v, %v", info, err)
		}
		if err := d.Rename("g", "i"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("rename of a missing file: error = %v", err)
		}
		if err := d.Rename("h", "../g"); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("rename out of the directory: error = %v", err)
		}
		if err := d.Rename("h", "g"); err != nil {
			t.Error(err)
		}
		if err := d.Remove("g", false); err != nil {
			t.Error(err)
		}
		d.Close()
		if err := top.Remove("d", true); err != nil {
			t.Error(err)
		}
		if err := top.Remove("f", false); err != nil {
			t.Error(err)
		}
		if entries, _ := top.ReadDir(); len(entries) != 0 {
			t.Errorf("entries after the removes = %v", entries)
		}
		needSymlink(t, e)
		if err := Symlink(e.fsys, ".", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if _, err := top.OpenDir("l"); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("opendir of a link: error = %v", err)
		}
		if _, err := OpenDir(e.fsys, e.name("l")); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("opendir of a link by name: error = %v", err)
		}
		if err := top.Chmod("l", 0o700); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("chmod of a link: error = %v", err)
		}
	}},
	{"permissions", func(t *testing.T, e env) {
		needUnix(t, e)
		if isRoot() {
			t.Skip("the user 0 passes every check")
		}
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Chmod(e.fsys, e.name("f"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenFile(e.fsys, e.name("f"), O_RDONLY, 0); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("read of a file of mode 0: error = %v", err)
		}
		if err := Mkdir(e.fsys, e.name("d"), 0o555); err != nil {
			t.Fatal(err)
		}
		if err := Mkdir(e.fsys, e.name("d", "e"), 0o755); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("mkdir in a directory of mode 0555: error = %v", err)
		}
		if err := Chmod(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
	}},
}

// TestMeta runs the table meta against each backend.
func TestMeta(t *testing.T) {
	for _, tt := range meta {
		t.Run(tt.name, func(t *testing.T) {
			forEach(t, tt.run)
		})
	}
}

// TestMemFifo checks that a named pipe of a Mem reads as an empty file and
// drops what it gets.
func TestMemFifo(t *testing.T) {
	m := NewMem()
	if err := m.Mkfifo("p", 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := m.OpenFile("p", O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n, err := f.Write([]byte("x")); n != 1 || err != nil {
		t.Errorf("write = %d, %v", n, err)
	}
	if b, err := io.ReadAll(f); len(b) != 0 || err != nil {
		t.Errorf("read = %q, %v", b, err)
	}
}

// TestMemSizes checks the sizes that tmpfs gives, which a Mem copies.
func TestMemSizes(t *testing.T) {
	m := NewMem()
	if err := m.Mkdir("d", 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, m, "d/a", "x", O_CREATE)
	if err := m.Mkdir("d/e", 0o755); err != nil {
		t.Fatal(err)
	}
	info, st := statOf(t, m, "d")
	if info.Size() != 80 || st.Nlink != 3 || st.Blocks != 0 {
		t.Errorf("d: size %d, links %d, blocks %d", info.Size(), st.Nlink, st.Blocks)
	}
	_, st = statOf(t, m, "d/a")
	if st.Blocks != 8 {
		t.Errorf("d/a: blocks %d, want 8", st.Blocks)
	}
}

// TestMemOrder checks that an open directory of a Mem gives its entries
// newest first, and a renamed entry as new, as tmpfs does.
func TestMemOrder(t *testing.T) {
	m := NewMem()
	for _, name := range []string{"b", "a", "c"} {
		writeFile(t, m, name, "", O_CREATE)
	}
	if err := m.Rename("a", "z"); err != nil {
		t.Fatal(err)
	}
	d, err := m.OpenDir(".")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	entries, err := d.ReadDir()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"z", "c", "b"}; !slices.Equal(names, want) {
		t.Errorf("entries = %q, want %q", names, want)
	}
}

// TestSameFile checks that SameFile finds a file under two names, on Mem and
// on the os backend, and tells two files apart.
func TestSameFile(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "data", O_CREATE)
		writeFile(t, e.fsys, e.name("g"), "data", O_CREATE)
		stat := func(name string) fs.FileInfo {
			t.Helper()
			info, err := fs.Stat(e.fsys, e.name(name))
			if err != nil {
				t.Fatal(err)
			}
			return info
		}
		f, g := stat("f"), stat("g")
		if !SameFile(f, stat("f")) {
			t.Error("f is not the same file as f")
		}
		if SameFile(f, g) {
			t.Error("f is the same file as g")
		}
		if SameFile(f, nil) || SameFile(nil, nil) {
			t.Error("nil is the same file")
		}
		if err := Link(e.fsys, e.name("f"), e.name("h")); err != nil {
			if errors.Is(err, errors.ErrUnsupported) {
				return
			}
			t.Fatal(err)
		}
		if !SameFile(f, stat("h")) {
			t.Error("f is not the same file as its link h")
		}
	})
}

// TestChtimesOtherOwner checks which times a user can set for a file of
// another user: both to now with the right to write, and nothing else. macOS
// gives EACCES for the rest, and the other systems give EPERM.
func TestChtimesOtherOwner(t *testing.T) {
	root := NewMemAs(0, 0, nil)
	for name, mode := range map[string]fs.FileMode{"open": 0o666, "closed": 0o644} {
		writeFile(t, root, name, "x", O_CREATE)
		if err := Chmod(root, name, mode); err != nil {
			t.Fatal(err)
		}
	}
	type file struct {
		fsys fs.FS
		name string
	}
	files := map[string]file{"Mem, open": {root.As(1000, 1000, nil), "open"}, "Mem, closed": {root.As(1000, 1000, nil), "closed"}}
	if runtime.GOOS != "windows" && runtime.GOOS != "js" && runtime.GOOS != "wasip1" && !isRoot() {
		fsys, name, err := OS().Resolve("/dev/null")
		if err != nil {
			t.Fatal(err)
		}
		files["the device null, open"] = file{fsys, name}
	}
	when := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for title, f := range files {
		t.Run(title, func(t *testing.T) {
			var want error
			if f.name == "closed" {
				want = syscall.EACCES
			}
			if err := Chtimes(f.fsys, f.name, Now, Now, true); !errors.Is(err, want) {
				t.Errorf("both now: error = %v, want %v", err, want)
			}
			for _, times := range [][2]time.Time{{when, when}, {Now, time.Time{}}, {time.Time{}, Now}, {Now, when}} {
				if err := Chtimes(f.fsys, f.name, times[0], times[1], true); !errors.Is(err, fs.ErrPermission) {
					t.Errorf("the times %v: error = %v, want a refusal", times, err)
				}
			}
		})
	}
}
