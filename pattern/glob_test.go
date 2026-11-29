package pattern

import (
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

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
		cfg  GlobConfig
		want []string
	}{
		{"*", GlobConfig{}, []string{"a", "a-b", "e.txt", "z"}},
		{"*/*", GlobConfig{}, []string{"a-b/c", "a/b", "a/d.txt", "a/f"}},
		{"*/", GlobConfig{}, []string{"a-b/", "a/"}},
		{"a/*/", GlobConfig{}, []string{"a/b/"}},
		{".*", GlobConfig{}, []string{".hid"}},
		{".*", GlobConfig{MatchDots: true}, []string{".", "..", ".hid"}},
		{"*", GlobConfig{DotGlob: true}, []string{".hid", "a", "a-b", "e.txt", "z"}},
		{"[!a]*", GlobConfig{}, []string{"e.txt", "z"}},
		{"A*", GlobConfig{Mode: NoCase}, []string{"a", "a-b"}},
		{"q*", GlobConfig{}, nil},
		{"z/*", GlobConfig{}, nil},
		{"*/f", GlobConfig{}, []string{"a/f"}},
		{"*/nope", GlobConfig{}, nil},
		{"**/*.txt", GlobConfig{GlobStar: true}, []string{"a/b/c.txt", "a/d.txt", "e.txt"}},
		{"a/**", GlobConfig{GlobStar: true}, []string{"a/", "a/b", "a/b/c", "a/b/c.txt", "a/b/g", "a/d.txt", "a/f"}},
		{"**/*.txt", GlobConfig{}, []string{"a/d.txt"}},
		{"@(a|z)", GlobConfig{Mode: ExtGlob}, []string{"a", "z"}},
		{"!(a*)", GlobConfig{Mode: ExtGlob}, []string{"e.txt", "z"}},
		{"*", GlobConfig{Ignore: []string{"a*"}, DotGlob: true}, []string{".hid", "e.txt", "z"}},
		{"/a/*.txt", GlobConfig{}, []string{"/a/d.txt"}},
	}
	for _, tt := range tests {
		cfg := tt.cfg
		cfg.Namespace = ns
		cfg.Dir = root
		got := Glob(tt.pat, &cfg)
		if !slices.Equal(got, tt.want) {
			t.Errorf("Glob(%q) = %q, want %q", tt.pat, got, tt.want)
		}
	}
}

func TestGlobRelative(t *testing.T) {
	ns := newTree(t, "home/u/x.go", "home/u/y.go", "home/v/")
	cfg := &GlobConfig{Namespace: ns, Dir: root + `home/u`}
	if got, want := Glob("*.go", cfg), []string{"x.go", "y.go"}; !slices.Equal(got, want) {
		t.Errorf("Glob = %q, want %q", got, want)
	}
	if got, want := Glob("../*/", cfg), []string{"../u/", "../v/"}; !slices.Equal(got, want) {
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
