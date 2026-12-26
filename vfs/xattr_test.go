package vfs

import (
	"bytes"
	"errors"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// needXattrs returns the extended attributes of the backend e. It skips the
// test where the backend, or the file system of the temporary folder, has
// none. A backend of Linux, macOS, FreeBSD or NetBSD must give them.
func needXattrs(t *testing.T, e env) Xattrs {
	t.Helper()
	x, ok := XattrsOf(e.fsys)
	if !ok {
		switch runtime.GOOS {
		case "linux", "darwin", "freebsd", "netbsd":
			t.Error("the backend has no extended attributes")
		}
		t.Skip("this system has no extended attributes for hail")
	}
	writeFile(t, e.fsys, e.name("probe"), "", O_CREATE)
	if err := x.Setxattr(e.name("probe"), "user.probe", []byte("1"), true); errors.Is(err, syscall.ENOTSUP) {
		t.Skip("the file system of the temporary folder has no extended attributes")
	}
	return x
}

// userOf returns the names of the namespace user in names, sorted. macOS can
// add names of its own.
func userOf(names []string) []string {
	names = slices.DeleteFunc(names, func(n string) bool { return !strings.HasPrefix(n, "user.") })
	slices.Sort(names)
	return names
}

func TestXattrs(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		x := needXattrs(t, e)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("d", "f"), "x", O_CREATE)
		dir, err := OpenDir(e.fsys, e.name("d"))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		in, ok := XattrsOf(dir)
		if !ok {
			t.Fatal("an open directory has no extended attributes")
		}
		long := bytes.Repeat([]byte("0123456789abcdef"), 128)
		for _, test := range []struct {
			name string
			x    Xattrs
			file string
		}{
			{"file", x, e.name("d", "f")},
			{"directory", x, e.name("d")},
			{"entry", in, "f"},
			{"open directory", in, "."},
		} {
			t.Run(test.name, func(t *testing.T) {
				if names, err := test.x.Listxattr(test.file, true); err != nil || len(userOf(names)) != 0 {
					t.Fatalf("list of a new file = %q, %v", names, err)
				}
				values := map[string][]byte{"user.a": []byte("a\x00b"), "user.empty": nil, "user.long": long}
				for n, v := range values {
					if err := test.x.Setxattr(test.file, n, v, true); err != nil {
						t.Fatalf("set %s: %v", n, err)
					}
				}
				names, err := test.x.Listxattr(test.file, false)
				if want := []string{"user.a", "user.empty", "user.long"}; err != nil || !slices.Equal(userOf(names), want) {
					t.Errorf("list = %q, %v, want %q", names, err, want)
				}
				for n, want := range values {
					if got, err := test.x.Getxattr(test.file, n, false); err != nil || !bytes.Equal(got, want) {
						t.Errorf("get %s = %q, %v, want %q", n, got, err, want)
					}
					if err := test.x.Removexattr(test.file, n, true); err != nil {
						t.Errorf("remove %s: %v", n, err)
					}
				}
				if _, err := test.x.Getxattr(test.file, "user.a", true); !errors.Is(err, ErrNoXattr) {
					t.Errorf("get of no attribute: error = %v", err)
				}
				if err := test.x.Removexattr(test.file, "user.a", true); !errors.Is(err, ErrNoXattr) {
					t.Errorf("remove of no attribute: error = %v", err)
				}
			})
		}
		for _, test := range []struct {
			x    Xattrs
			file string
		}{{x, e.name("missing")}, {in, "missing"}} {
			_, err := test.x.Listxattr(test.file, true)
			var pe *fs.PathError
			if !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &pe) || pe.Path != test.file {
				t.Errorf("list of a missing file: error = %v", err)
			}
		}
		if _, err := in.Listxattr("../d", true); err == nil {
			t.Error("a name with a slash is no entry, and had no error")
		}
		if runtime.GOOS != "darwin" {
			if err := x.Setxattr(e.name("d", "f"), "nons", nil, true); !errors.Is(err, syscall.ENOTSUP) {
				t.Errorf("set without a namespace: error = %v", err)
			}
		}
	})
}

// TestXattrsLink checks that an operation works on a link, or on the file
// that it names, as follow says.
func TestXattrsLink(t *testing.T) {
	forEach(t, func(t *testing.T, e env) {
		x := needXattrs(t, e)
		needSymlink(t, e)
		if err := Mkdir(e.fsys, e.name("d"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.fsys, e.name("f"), "x", O_CREATE)
		if err := Symlink(e.fsys, "../f", e.name("d", "l")); err != nil {
			t.Fatal(err)
		}
		dir, err := OpenDir(e.fsys, e.name("d"))
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		in, _ := XattrsOf(dir)
		for _, test := range []struct {
			name string
			x    Xattrs
			file string
		}{{"path", x, e.name("d", "l")}, {"entry", in, "l"}} {
			attr := "user." + test.name
			if err := test.x.Setxattr(test.file, attr, []byte("1"), true); err != nil {
				t.Errorf("%s: set through the link: %v", test.name, err)
			}
			if v, err := x.Getxattr(e.name("f"), attr, true); err != nil || string(v) != "1" {
				t.Errorf("%s: the file has %q, %v", test.name, v, err)
			}
			if v, err := test.x.Getxattr(test.file, attr, true); err != nil || string(v) != "1" {
				t.Errorf("%s: through the link: %q, %v", test.name, v, err)
			}
			if v, err := test.x.Getxattr(test.file, attr, false); err == nil {
				t.Errorf("%s: the link itself has %q", test.name, v)
			}
			// Linux refuses the namespace user on a link. macOS and
			// FreeBSD can set it, on the link alone.
			if err := test.x.Setxattr(test.file, attr, []byte("2"), false); runtime.GOOS == "linux" && !errors.Is(err, syscall.EPERM) {
				t.Errorf("%s: set on the link: error = %v", test.name, err)
			}
			if v, err := x.Getxattr(e.name("f"), attr, true); err != nil || string(v) != "1" {
				t.Errorf("%s: a set on the link changed the file: %q, %v", test.name, v, err)
			}
		}
	})
}

// TestMemXattrs checks the rules of Linux in memory.
func TestMemXattrs(t *testing.T) {
	m := NewMemAs(1000, 1000, nil)
	writeFile(t, m, "f", "", O_CREATE)
	writeFile(t, m, "ro", "", O_CREATE)
	if err := Chmod(m, "ro", 0o444); err != nil {
		t.Fatal(err)
	}
	writeFile(t, m, "wo", "", O_CREATE)
	if err := Chmod(m, "wo", 0o200); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		file, attr string
		size       int
		want       error
	}{
		{"f", "user.a", 1, nil},
		{"f", "user.a", 64 << 10, nil},
		{"f", "user.a", 64<<10 + 1, syscall.E2BIG},
		{"f", "", 1, syscall.ERANGE},
		{"f", "user." + strings.Repeat("a", 250), 1, nil},
		{"f", "user." + strings.Repeat("a", 251), 1, syscall.ERANGE},
		{"f", "user.", 1, syscall.EINVAL},
		{"f", "user", 1, syscall.ENOTSUP},
		{"f", "other.a", 1, syscall.ENOTSUP},
		{"f", "trusted.a", 1, syscall.EPERM},
		{"f", "security.a", 1, syscall.EPERM},
		{"ro", "user.a", 1, syscall.EACCES},
		{"wo", "user.a", 1, nil},
	} {
		if err := m.Setxattr(test.file, test.attr, make([]byte, test.size), true); !errors.Is(err, test.want) {
			t.Errorf("set %.20q of %d bytes on %s: error = %v, want %v", test.attr, test.size, test.file, err, test.want)
		}
	}
	if _, err := m.Getxattr("wo", "user.a", true); !errors.Is(err, syscall.EACCES) {
		t.Errorf("get without the right to read: error = %v", err)
	}
	var err error
	for i := 0; i < 100 && err == nil; i++ {
		err = m.Setxattr("f", "user.x"+string(rune('a'+i)), make([]byte, 64<<10), true)
	}
	if !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("a file took too many attributes: error = %v", err)
	}
}

func TestSplitXattrs(t *testing.T) {
	for _, test := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"\x01a\x03b\ncd", []string{"a", "b\nc"}},
		{"\x01a\x00\x01b", []string{"a", "b"}},
		{"\x01a\x05bc", []string{"a"}},
		{"\xff", nil},
	} {
		if got := splitXattrs([]byte(test.in)); !slices.Equal(got, test.want) {
			t.Errorf("splitXattrs(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}
