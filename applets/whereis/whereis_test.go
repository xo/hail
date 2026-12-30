package whereis

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of whereis and compares the answers with whereis
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Whereis)
}

// TestDirs finds files in the folders of each system, of PATH and of MANPATH.
func TestDirs(t *testing.T) {
	tests := []struct {
		goos  string
		files []string
		want  string
	}{
		{"linux", []string{"bin/foo", "usr/share/man/man1/foo.1.gz", "usr/share/man/de/foo.1", "usr/src/linux/foo.c"},
			"foo: /bin/foo /p/foo /mp/man3/foo.3 /usr/share/man/de/foo.1 /usr/share/man/man1/foo.1.gz /usr/src/linux/foo.c\n"},
		{"darwin", []string{"opt/homebrew/bin/foo", "opt/homebrew/share/man/man1/foo.1"},
			"foo: /opt/homebrew/bin/foo /p/foo /mp/man3/foo.3 /opt/homebrew/share/man/man1/foo.1\n"},
		{"netbsd", []string{"usr/pkg/bin/foo", "usr/pkg/man/man1/foo.1", "usr/src/bin/foo/foo.c"},
			"foo: /usr/pkg/bin/foo /p/foo /mp/man3/foo.3 /usr/pkg/man/man1/foo.1 /usr/src/bin/foo\n"},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			seen := make(map[string]bool)
			var files []applettest.File
			for _, p := range append(tt.files, "p/foo", "mp/man3/foo.3") {
				elems := strings.Split(p, "/")
				for i := 1; i < len(elems); i++ {
					if d := strings.Join(elems[:i], "/"); !seen[d] {
						seen[d] = true
						files = append(files, applettest.File{Path: d, Dir: true})
					}
				}
				files = append(files, applettest.File{Path: p, Data: "x"})
			}
			mem := vfs.NewMem()
			if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			s := &searcher{ctx: context.Background(), out: bufio.NewWriter(&out), goos: tt.goos, want: everything, inv: &applet.Invocation{
				Args: []string{"whereis"}, FS: mem, Dir: "/", Env: applet.Environ([]string{"PATH=/p:/nx", "MANPATH=/mp"}),
			}}
			s.run([]string{"foo"})
			_ = s.out.Flush()
			if got := out.String(); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestExtensions finds a program of Windows, whose name has an extension of
// PATHEXT and any case.
func TestExtensions(t *testing.T) {
	s := &searcher{exts: vfs.PathExts(".EXE;.CMD")}
	for file, want := range map[string]bool{"Foo.exe": true, "foo.CMD": true, "FOO": true, "foo.txt": false, "foo.exe.bak": false} {
		if got := s.fits(binaries, "foo", file); got != want {
			t.Errorf("%s: got %v, want %v", file, got, want)
		}
	}
}

// TestSystem finds a program in the folders of the host, and one in a new
// folder of PATH.
func TestSystem(t *testing.T) {
	dir := t.TempDir()
	name := "hail-whereis-test"
	file := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		file += ".exe"
	}
	if err := os.WriteFile(file, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	find := func(args ...string) string {
		var out, msg bytes.Buffer
		res := Whereis.Run(context.Background(), &applet.Invocation{
			Args: append([]string{"whereis"}, args...), Applet: "whereis", FS: vfs.OS(), Dir: "/",
			Env: applet.Environ([]string{"PATH=" + dir}), Stdout: &out, Stderr: &msg, Host: applet.SystemHost(),
		})
		if res.Status != 0 || msg.Len() > 0 {
			t.Errorf("status %d and %q", res.Status, msg.String())
		}
		return out.String()
	}
	if got := find("-b", name); !strings.HasPrefix(got, name+": ") || !strings.HasSuffix(got, filepath.Base(file)+"\n") {
		t.Errorf("got %q", got)
	}
	if _, err := os.Stat("/bin/sh"); err == nil {
		if got := find("-b", "sh"); !strings.Contains(got, "bin/sh") {
			t.Errorf("got %q", got)
		}
	}
}
