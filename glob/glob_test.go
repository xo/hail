package glob

import (
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/pattern"
	"github.com/xo/hail/vfs"
)

// root is the root of the namespaces of the tests: "/", or C:\ on Windows,
// where a path is absolute only with a volume.
var root = map[bool]string{false: "/", true: `C:\`}[runtime.GOOS == "windows"]

// newTree returns a namespace in memory that holds the files of paths. A
// path that ends with "/" is a directory.
func newTree(t *testing.T, paths ...string) vfs.Namespace {
	t.Helper()
	m := vfs.NewMem()
	for _, p := range paths {
		dir := strings.HasSuffix(p, "/")
		p = strings.TrimSuffix(p, "/")
		parts := strings.Split(p, "/")
		for i := 1; i < len(parts); i++ {
			_ = vfs.Mkdir(m, strings.Join(parts[:i], "/"), 0o755)
		}
		if dir {
			if err := vfs.Mkdir(m, p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		f, err := vfs.OpenFile(m, p, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	return m
}

// The answers below are those of bash 5.3 on the same tree, checked on
// 2026-11-28, with LC_ALL=C on 2026-11-29. bash sorts the whole paths.
func TestGlob(t *testing.T) {
	ns := newTree(t, "a/b/c/", "a/f", "a/b/g", "a-b/c", ".hid/x/y", "z", "e.txt", "a/d.txt", "a/b/c.txt")
	tests := []struct {
		pat  string
		cfg  Config
		want []string
	}{
		{"*", Config{}, []string{"a", "a-b", "e.txt", "z"}},
		{"*/*", Config{}, []string{"a-b/c", "a/b", "a/d.txt", "a/f"}},
		{"*/", Config{}, []string{"a-b/", "a/"}},
		{"a/*/", Config{}, []string{"a/b/"}},
		{".*", Config{}, []string{".hid"}},
		{".*", Config{MatchDots: true}, []string{".", "..", ".hid"}},
		{"*", Config{DotGlob: true}, []string{".hid", "a", "a-b", "e.txt", "z"}},
		{"[!a]*", Config{}, []string{"e.txt", "z"}},
		{"A*", Config{Mode: pattern.NoCase}, []string{"a", "a-b"}},
		{"q*", Config{}, nil},
		{"z/*", Config{}, nil},
		{"*/f", Config{}, []string{"a/f"}},
		{"*/nope", Config{}, nil},
		{"**/*.txt", Config{GlobStar: true}, []string{"a/b/c.txt", "a/d.txt", "e.txt"}},
		{"a/**", Config{GlobStar: true}, []string{"a/", "a/b", "a/b/c", "a/b/c.txt", "a/b/g", "a/d.txt", "a/f"}},
		{"**/*.txt", Config{}, []string{"a/d.txt"}},
		{"@(a|z)", Config{Mode: pattern.ExtGlob}, []string{"a", "z"}},
		{"!(a*)", Config{Mode: pattern.ExtGlob}, []string{"e.txt", "z"}},
		{"*", Config{Ignore: []string{"a*"}, DotGlob: true}, []string{".hid", "e.txt", "z"}},
		{"/a/*.txt", Config{}, []string{"/a/d.txt"}},
	}
	for _, tt := range tests {
		cfg := tt.cfg
		cfg.Namespace = ns
		cfg.Dir = root
		got := Expand(tt.pat, &cfg)
		if !slices.Equal(got, tt.want) {
			t.Errorf("Expand(%q) = %q, want %q", tt.pat, got, tt.want)
		}
	}
}

func TestGlobRelative(t *testing.T) {
	ns := newTree(t, "home/u/x.go", "home/u/y.go", "home/v/")
	cfg := &Config{Namespace: ns, Dir: root + `home/u`}
	if got, want := Expand("*.go", cfg), []string{"x.go", "y.go"}; !slices.Equal(got, want) {
		t.Errorf("Glob = %q, want %q", got, want)
	}
	if got, want := Expand("../*/", cfg), []string{"../u/", "../v/"}; !slices.Equal(got, want) {
		t.Errorf("Glob = %q, want %q", got, want)
	}
	if _, err := fs.Stat(fsOf(t, ns), "home/v"); err != nil {
		t.Fatal(err)
	}
}

// fsOf returns the file system of the root of ns.
func fsOf(t *testing.T, ns vfs.Namespace) fs.FS {
	t.Helper()
	fsys, _, err := ns.Resolve(root)
	if err != nil {
		t.Fatal(err)
	}
	return fsys
}
