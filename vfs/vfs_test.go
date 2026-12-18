package vfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// env is a backend set up for one test. It holds an empty directory.
type env struct {
	ns   Namespace
	fsys fs.FS
	// base is the name of the empty directory in fsys.
	base string
	// dir is the absolute path of the empty directory in the operating
	// system.
	dir string
}

// name returns the name in e.fsys of the elements elems under the empty
// directory.
func (e env) name(elems ...string) string {
	return path.Join(append([]string{e.base}, elems...)...)
}

// path returns the absolute path of the elements elems under the empty
// directory. It does not clean the path.
func (e env) path(elems ...string) string {
	return e.dir + hostRules.sep() + strings.Join(elems, hostRules.sep())
}

// backends are the backends that the shared tests run against.
//
// The os backend works in a temporary directory, through the namespace of the
// whole system. So a link with an absolute text means the same to the kernel
// and to Clean. The memory backend works in the directory /t.
var backends = []struct {
	name  string
	setup func(*testing.T) env
}{
	{"os", setupOS},
	{"mem", setupMem},
}

// setupOS returns the os backend, with an empty temporary directory.
func setupOS(t *testing.T) env {
	t.Helper()
	// The temporary directory can itself be under a link, as /tmp is on
	// macOS. Clean gives the physical names, so the test starts from the
	// physical path.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fsys, base, err := OS().Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	return env{ns: OS(), fsys: fsys, base: base, dir: dir}
}

// setupMem returns the memory backend, with the empty directory /t.
func setupMem(t *testing.T) env {
	t.Helper()
	m := NewMem()
	if err := Mkdir(m, "t", 0o755); err != nil {
		t.Fatal(err)
	}
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return env{ns: m, fsys: m, base: "t", dir: root + "t"}
}

// forEach runs f against each backend.
func forEach(t *testing.T, f func(*testing.T, env)) {
	t.Helper()
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			f(t, b.setup(t))
		})
	}
}

// needSymlink skips the test when the backend cannot create a link, as on
// Windows without the right to do so.
func needSymlink(t *testing.T, e env) {
	t.Helper()
	probe := e.name("probe-link")
	if err := Symlink(e.fsys, "x", probe); err != nil {
		t.Skipf("symbolic links: %v", err)
	}
	if err := Remove(e.fsys, probe); err != nil {
		t.Fatal(err)
	}
}

// writeFile creates or truncates the named file and writes data to it.
func writeFile(t *testing.T, fsys fs.FS, name, data string, flag int) {
	t.Helper()
	f, err := OpenFile(fsys, name, O_WRONLY|flag, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// readFile returns the contents of the named file.
func readFile(t *testing.T, fsys fs.FS, name string) string {
	t.Helper()
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// isRoot reports whether the test runs as the superuser, who passes most
// checks of permission.
func isRoot() bool {
	return runtime.GOOS != "windows" && os.Getuid() == 0
}

// behavior is the table of tests that runs against each backend.
var behavior = []struct {
	name string
	run  func(*testing.T, env)
}{
	{"create", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "hello", O_CREATE|O_TRUNC)
		if got := readFile(t, e.fsys, e.name("f")); got != "hello" {
			t.Errorf("contents = %q, want %q", got, "hello")
		}
		info, err := fs.Stat(e.fsys, e.name("f"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != 5 || !info.Mode().IsRegular() || info.Name() != "f" {
			t.Errorf("stat = %s %v %d, want f, a regular file, 5", info.Name(), info.Mode(), info.Size())
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v, want 0600", info.Mode().Perm())
		}
	}},
	{"create without O_CREATE", func(t *testing.T, e env) {
		_, err := OpenFile(e.fsys, e.name("f"), O_WRONLY, 0o600)
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("error = %v, want one for a missing file", err)
		}
		var pe *fs.PathError
		if !errors.As(err, &pe) || pe.Path != e.name("f") {
			t.Errorf("error = %#v, want an *fs.PathError for %s", err, e.name("f"))
		}
	}},
	{"truncate", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "hello world", O_CREATE)
		writeFile(t, e.fsys, e.name("f"), "hi", O_TRUNC)
		if got := readFile(t, e.fsys, e.name("f")); got != "hi" {
			t.Errorf("contents = %q, want %q", got, "hi")
		}
	}},
	{"write without truncate", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "hello world", O_CREATE)
		writeFile(t, e.fsys, e.name("f"), "HE", 0)
		if got := readFile(t, e.fsys, e.name("f")); got != "HEllo world" {
			t.Errorf("contents = %q, want %q", got, "HEllo world")
		}
	}},
	{"append", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "one\n", O_CREATE|O_APPEND)
		writeFile(t, e.fsys, e.name("f"), "two\n", O_CREATE|O_APPEND)
		if got := readFile(t, e.fsys, e.name("f")); got != "one\ntwo\n" {
			t.Errorf("contents = %q, want %q", got, "one\ntwo\n")
		}
	}},
	{"exclusive create", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE|O_EXCL)
		_, err := OpenFile(e.fsys, e.name("f"), O_WRONLY|O_CREATE|O_EXCL, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			t.Errorf("error = %v, want one for a file that exists", err)
		}
	}},
	{"read only", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		f, err := OpenFile(e.fsys, e.name("f"), O_RDONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Write([]byte("y")); err == nil {
			t.Error("write to a file open to read: no error")
		}
	}},
	{"write only", func(t *testing.T, e env) {
		f, err := OpenFile(e.fsys, e.name("f"), O_WRONLY|O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.Read(make([]byte, 1)); err == nil || err == io.EOF {
			t.Errorf("read from a file open to write: error = %v", err)
		}
	}},
	{"seek and read at", func(t *testing.T, e env) {
		f, err := OpenFile(e.fsys, e.name("f"), O_RDWR|O_CREATE, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := io.WriteString(f, "0123456789"); err != nil {
			t.Fatal(err)
		}
		s, ok := f.(io.Seeker)
		if !ok {
			t.Fatal("the file is not an io.Seeker")
		}
		if off, err := s.Seek(-4, io.SeekEnd); err != nil || off != 6 {
			t.Fatalf("seek = %d, %v, want 6", off, err)
		}
		b := make([]byte, 2)
		if _, err := io.ReadFull(f, b); err != nil || string(b) != "67" {
			t.Errorf("read = %q, %v, want %q", b, err, "67")
		}
		r, ok := f.(io.ReaderAt)
		if !ok {
			t.Fatal("the file is not an io.ReaderAt")
		}
		if n, err := r.ReadAt(b, 1); n != 2 || string(b) != "12" {
			t.Errorf("read at = %q, %v, want %q", b[:n], err, "12")
		}
		if n, err := r.ReadAt(b, 9); n != 1 || err != io.EOF {
			t.Errorf("read at the end = %d, %v, want 1, EOF", n, err)
		}
	}},
	{"mkdir", func(t *testing.T, e env) {
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		info, err := fs.Stat(e.fsys, e.name("d"))
		if err != nil || !info.IsDir() {
			t.Fatalf("stat = %v, %v, want a directory", info, err)
		}
		if err := Mkdir(e.fsys, e.name("d"), 0o755); !errors.Is(err, fs.ErrExist) {
			t.Errorf("mkdir again: error = %v, want one for a file that exists", err)
		}
		if err := Mkdir(e.fsys, e.name("no", "d"), 0o755); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("mkdir with no parent: error = %v, want one for a missing file", err)
		}
		if _, err := OpenFile(e.fsys, e.name("d"), O_WRONLY, 0); err == nil {
			t.Error("open a directory to write: no error")
		}
	}},
	{"remove", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Remove(e.fsys, e.name("f")); err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Stat(e.fsys, e.name("f")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat after remove: error = %v", err)
		}
		if err := Remove(e.fsys, e.name("f")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("remove again: error = %v, want one for a missing file", err)
		}
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("d", "f"), "x", O_CREATE)
		if err := Remove(e.fsys, e.name("d")); err == nil {
			t.Error("remove a directory that is not empty: no error")
		}
		if err := Remove(e.fsys, e.name("d", "f")); err != nil {
			t.Fatal(err)
		}
		if err := Remove(e.fsys, e.name("d")); err != nil {
			t.Errorf("remove an empty directory: %v", err)
		}
	}},
	{"rename", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("a"), "A", O_CREATE)
		writeFile(t, e.fsys, e.name("b"), "B", O_CREATE)
		if err := Rename(e.fsys, e.name("a"), e.name("c")); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, e.fsys, e.name("c")); got != "A" {
			t.Errorf("contents = %q, want %q", got, "A")
		}
		if err := Rename(e.fsys, e.name("c"), e.name("b")); err != nil {
			t.Fatalf("rename over a file: %v", err)
		}
		if got := readFile(t, e.fsys, e.name("b")); got != "A" {
			t.Errorf("contents = %q, want %q", got, "A")
		}
		if _, err := fs.Stat(e.fsys, e.name("c")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of the old name: error = %v", err)
		}
		err := Rename(e.fsys, e.name("c"), e.name("d"))
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("rename a missing file: error = %v", err)
		}
		if le, ok := errors.AsType[*os.LinkError](err); !ok || le.Old != e.name("c") || le.New != e.name("d") {
			t.Errorf("error = %#v, want an *os.LinkError with the names of the file system", err)
		}
	}},
	{"symlink and readlink", func(t *testing.T, e env) {
		needSymlink(t, e)
		writeFile(t, e.fsys, e.name("f"), "hello", O_CREATE)
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if target, err := fs.ReadLink(e.fsys, e.name("l")); err != nil || target != "f" {
			t.Errorf("readlink = %q, %v, want %q", target, err, "f")
		}
		if _, err := fs.ReadLink(e.fsys, e.name("f")); err == nil {
			t.Error("readlink of a regular file: no error")
		}
		linfo, err := fs.Lstat(e.fsys, e.name("l"))
		if err != nil || linfo.Mode()&fs.ModeSymlink == 0 {
			t.Errorf("lstat = %v, %v, want a symbolic link", linfo, err)
		}
		info, err := fs.Stat(e.fsys, e.name("l"))
		if err != nil || !info.Mode().IsRegular() || info.Size() != 5 || info.Name() != "l" {
			t.Errorf("stat = %v, %v, want a regular file of 5 bytes named l", info, err)
		}
		if got := readFile(t, e.fsys, e.name("l")); got != "hello" {
			t.Errorf("contents through the link = %q", got)
		}
		if err := Symlink(e.fsys, "g", e.name("l")); !errors.Is(err, fs.ErrExist) {
			t.Errorf("symlink over a file: error = %v", err)
		}
		// A write through a link that names no file creates the file.
		if err := Symlink(e.fsys, "g", e.name("dangling")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("dangling"), "G", O_CREATE)
		if got := readFile(t, e.fsys, e.name("g")); got != "G" {
			t.Errorf("contents of the target = %q, want %q", got, "G")
		}
		// Remove removes the link and not the file.
		if err := Remove(e.fsys, e.name("l")); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, e.fsys, e.name("f")); got != "hello" {
			t.Errorf("contents after the link is removed = %q", got)
		}
	}},
	{"readdir order", func(t *testing.T, e env) {
		for _, n := range []string{"c", "a", "b"} {
			writeFile(t, e.fsys, e.name(n), n, O_CREATE)
		}
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		entries, err := fs.ReadDir(e.fsys, e.base)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range entries {
			names = append(names, d.Name())
		}
		if want := []string{"a", "b", "c", "d"}; !slices.Equal(names, want) {
			t.Errorf("names = %q, want %q", names, want)
		}
		if !entries[3].IsDir() || entries[0].IsDir() {
			t.Error("entries have the wrong types")
		}
		if _, err := fs.ReadDir(e.fsys, e.name("a")); err == nil {
			t.Error("readdir of a regular file: no error")
		}
	}},
	{"access", func(t *testing.T, e env) {
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Access(e.fsys, e.name("f"), 0); err != nil {
			t.Errorf("access exists: %v", err)
		}
		if err := Access(e.fsys, e.name("f"), AccessRead|AccessWrite); err != nil {
			t.Errorf("access read, write: %v", err)
		}
		if err := Access(e.fsys, e.name("f"), AccessExec); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("access exec of a file of mode 0600: error = %v", err)
		}
		if err := Access(e.fsys, e.name("missing"), 0); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("access of a missing file: error = %v", err)
		}
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := Access(e.fsys, e.name("d"), AccessExec|AccessRead); err != nil {
			t.Errorf("access exec of a directory: %v", err)
		}
		if runtime.GOOS == "windows" || isRoot() {
			return
		}
		writeFile(t, e.fsys, e.name("w"), "x", O_CREATE)
		g, err := OpenFile(e.fsys, e.name("wo"), O_WRONLY|O_CREATE, 0o200)
		if err != nil {
			t.Fatal(err)
		}
		g.Close()
		if err := Access(e.fsys, e.name("wo"), AccessRead); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("access read of a file of mode 0200: error = %v", err)
		}
	}},
	{"invalid name", func(t *testing.T, e env) {
		for _, name := range []string{"/x", "a/../b", "a//b", ""} {
			if _, err := OpenFile(e.fsys, name, O_RDONLY, 0); !errors.Is(err, fs.ErrInvalid) {
				t.Errorf("open %q: error = %v, want one for an invalid name", name, err)
			}
		}
	}},
	{"a hard link to a symbolic link", func(t *testing.T, e env) {
		needSymlink(t, e)
		if runtime.GOOS == "windows" {
			t.Skip("Windows makes no hard link to a symbolic link")
		}
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if err := Symlink(e.fsys, "nowhere", e.name("dl")); err != nil {
			t.Fatal(err)
		}
		// link(2) of macOS and the BSD systems follows the link, and
		// linkat(2) without flags does not.
		for _, name := range []string{"l", "dl"} {
			if err := Link(e.fsys, e.name(name), e.name(name+"h")); err != nil {
				t.Fatalf("link %s: %v", name, err)
			}
			info, err := fs.Lstat(e.fsys, e.name(name+"h"))
			if err != nil || info.Mode()&fs.ModeSymlink == 0 {
				t.Errorf("lstat of the hard link to %s = %v, %v, want a symbolic link", name, info, err)
			}
		}
	}},
	{"open a symbolic link without following it", func(t *testing.T, e env) {
		needSymlink(t, e)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Symlink(e.fsys, "f", e.name("l")); err != nil {
			t.Fatal(err)
		}
		if err := Symlink(e.fsys, "d", e.name("ld")); err != nil {
			t.Fatal(err)
		}
		// FreeBSD gives EMLINK here, and NetBSD gives EFTYPE.
		if _, err := OpenFile(e.fsys, e.name("l"), O_RDONLY|O_NOFOLLOW, 0); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("open of a link with O_NOFOLLOW: error = %v, want ELOOP", err)
		}
		d, err := OpenDir(e.fsys, e.name("ld"))
		switch {
		case err == nil:
			d.Close()
			t.Error("opendir of a link to a directory: no error, want ELOOP")
		case !errors.Is(err, syscall.ELOOP) && !errors.Is(err, errors.ErrUnsupported):
			t.Errorf("opendir of a link to a directory: error = %v, want ELOOP", err)
		}
	}},
}

// TestBehavior runs the table behavior against each backend.
func TestBehavior(t *testing.T) {
	for _, tt := range behavior {
		t.Run(tt.name, func(t *testing.T) {
			forEach(t, tt.run)
		})
	}
}

// readOnly hides every method of a file system but Open.
type readOnly struct {
	fs.FS
}

// TestWithoutInterfaces checks the package functions on a file system that
// gives only Open.
func TestWithoutInterfaces(t *testing.T) {
	m := NewMem()
	writeFile(t, m, "f", "hello", O_CREATE)
	if err := m.Mkdir("d", 0o700); err != nil {
		t.Fatal(err)
	}
	fsys := readOnly{m}
	f, err := OpenFile(fsys, "f", O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "hello" {
		t.Errorf("read = %q, %v", b, err)
	}
	if _, err := f.Write([]byte("x")); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("write: error = %v, want one for permission", err)
	}
	if _, err := f.(io.Seeker).Seek(1, io.SeekStart); err != nil {
		t.Errorf("seek: %v", err)
	}
	f.Close()
	for name, err := range map[string]error{
		"open":    func() error { _, err := OpenFile(fsys, "f", O_WRONLY, 0); return err }(),
		"mkdir":   Mkdir(fsys, "e", 0o755),
		"remove":  Remove(fsys, "f"),
		"rename":  Rename(fsys, "f", "g"),
		"symlink": Symlink(fsys, "f", "l"),
	} {
		pe, ok := errors.AsType[*fs.PathError](err)
		if !ok || !errors.Is(err, errors.ErrUnsupported) || pe.Op != name {
			t.Errorf("%s: error = %v, want an *fs.PathError that wraps errors.ErrUnsupported", name, err)
		}
	}
	if err := Access(fsys, "f", AccessRead|AccessWrite); err != nil {
		t.Errorf("access f: %v", err)
	}
	if err := Access(fsys, "f", AccessExec); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("access exec f: error = %v", err)
	}
	if err := Access(fsys, "d", AccessExec); err != nil {
		t.Errorf("access exec d: %v", err)
	}
}

// TestMemErrors checks the error numbers of the memory backend.
func TestMemErrors(t *testing.T) {
	m := NewMem()
	writeFile(t, m, "f", "x", O_CREATE)
	for _, d := range []string{"d", "e", "e/x"} {
		if err := m.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		err  error
		want error
	}{
		{"open f/x", func() error { _, err := m.Open("f/x"); return err }(), syscall.ENOTDIR},
		{"open d to write", func() error { _, err := m.OpenFile("d", O_RDWR, 0); return err }(), syscall.EISDIR},
		{"read d", func() error { _, err := m.ReadFile("d"); return err }(), syscall.EISDIR},
		{"remove e", m.Remove("e"), syscall.ENOTEMPTY},
		{"remove .", m.Remove("."), fs.ErrInvalid},
		{"rename f to d", m.Rename("f", "d"), syscall.EISDIR},
		{"rename d to f", m.Rename("d", "f"), syscall.ENOTDIR},
		{"rename d to e", m.Rename("d", "e"), syscall.ENOTEMPTY},
		{"rename e into itself", m.Rename("e", "e/x/y"), fs.ErrInvalid},
		{"rename d to e/x", m.Rename("d", "e/x"), nil},
	}
	for _, tt := range tests {
		if !errors.Is(tt.err, tt.want) {
			t.Errorf("%s: error = %v, want %v", tt.name, tt.err, tt.want)
		}
	}
	f, err := m.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("second close: error = %v", err)
	}
}

// TestMemLinkLoop checks that Open fails on a loop of links.
func TestMemLinkLoop(t *testing.T) {
	m := NewMem()
	if err := m.Symlink("b", "a"); err != nil {
		t.Fatal(err)
	}
	if err := m.Symlink("a", "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open("a"); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("open a: error = %v, want ELOOP", err)
	}
	if _, err := m.Lstat("a"); err != nil {
		t.Errorf("lstat a: %v", err)
	}
}

// TestMemReadDirFile checks ReadDir on an open directory in parts.
func TestMemReadDirFile(t *testing.T) {
	m := NewMem()
	for _, n := range []string{"c", "a", "b"} {
		writeFile(t, m, n, n, O_CREATE)
	}
	f, err := m.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := f.(fs.ReadDirFile)
	var names []string
	for {
		entries, err := d.ReadDir(2)
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"a", "b", "c"}; !slices.Equal(names, want) {
		t.Errorf("names = %q, want %q", names, want)
	}
	if _, err := f.Read(make([]byte, 1)); !errors.Is(err, syscall.EISDIR) {
		t.Errorf("read a directory: error = %v", err)
	}
}

// TestMemConcurrent writes to one file system from many goroutines.
func TestMemConcurrent(t *testing.T) {
	m := NewMem()
	log, err := m.OpenFile("log", O_WRONLY|O_CREATE|O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a' + i))
			if err := m.Mkdir(name, 0o755); err != nil {
				t.Error(err)
			}
			for range 100 {
				if _, err := log.Write([]byte("x")); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	info, err := m.Stat("log")
	if err != nil || info.Size() != 800 {
		t.Errorf("stat = %v, %v, want 800 bytes", info, err)
	}
	entries, err := m.ReadDir(".")
	if err != nil || len(entries) != 9 {
		t.Errorf("readdir = %d entries, %v, want 9", len(entries), err)
	}
}
