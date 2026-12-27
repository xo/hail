package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// put writes the files of a test, and returns their folder.
func put(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCollect(t *testing.T) {
	root := put(t, map[string]string{
		"LICENSE": "a", "a/LICENSE.tmux": "b", "a/b/COPYING": "c", "a/b/licenses/x.txt": "d",
		"a/b/license.go": "package b", "a/c/NOTICE": "not linked", "a/b/README.md": "no license",
	})
	files, err := collect([]folder{{module: "example.com/m", root: root, dir: filepath.Join(root, "a", "b")}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.name)
	}
	want := []string{"example.com/m/a/b/COPYING", "example.com/m/a/b/licenses/x.txt", "example.com/m/a/LICENSE.tmux", "example.com/m/LICENSE"}
	if !slices.Equal(got, want) {
		t.Errorf("collect = %q, want %q", got, want)
	}
	root = put(t, map[string]string{"x.go": "package x"})
	if _, err := collect([]folder{{module: "example.com/x", root: root, dir: root}}); !errors.Is(err, errNoLicense) {
		t.Errorf("collect without a license = %v, want %v", err, errNoLicense)
	}
}

func TestWrite(t *testing.T) {
	dir := put(t, map[string]string{"own": "MIT of hail\n", "a": "text one\r\n", "b": "text one\n", "c": "text two", "same": "MIT of hail", "empty": "\n"})
	at := func(name string) file { return file{name: "m/" + name, path: filepath.Join(dir, name)} }
	var b strings.Builder
	if err := write(&b, at("own").path, []file{at("a"), at("b"), at("c"), at("same"), at("a")}); err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("=", 78)
	want := "MIT of hail\n\n" + line + "\n\nhail holds code of other projects. Their licenses and notices follow.\n\n" +
		line + "\n\nm/a\nm/b\n\ntext one\n\n" + line + "\n\nm/c\n\ntext two\n"
	if b.String() != want {
		t.Errorf("write wrote\n%s\nwant\n%s", b.String(), want)
	}
	if err := write(&b, at("own").path, []file{at("empty")}); !errors.Is(err, errNoLicense) {
		t.Errorf("write of an empty file = %v, want %v", err, errNoLicense)
	}
}

// TestHail runs the tool on hail itself, for one system. Each module that hail
// links must have a license.
func TestHail(t *testing.T) {
	t.Chdir(filepath.Join("..", "..", ".."))
	folders, err := listFolders(t.Context(), []string{"linux/amd64"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := collect(folders)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := write(&b, "LICENSE", files); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"github.com/xo/hail/applets/awk/internal/goawk/LICENSE.txt",
		"github.com/xo/magic/compress/rar/LICENSE",
		"LICENSE.tmux",
		"github.com/xo/hail/guests/tmux/manual/LICENSE",
	} {
		if !strings.Contains(b.String(), name+"\n") {
			t.Errorf("the licenses do not hold %s", name)
		}
	}
}
