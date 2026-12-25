//go:build !js && !wasip1

package app

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestLinks makes and removes the links of the applets in memory.
func TestLinks(t *testing.T) {
	for _, hard := range []bool{false, true} {
		mem := vfs.NewMem()
		for _, dir := range []string{"opt", "bin"} {
			if err := mem.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		write := func(name, data string) {
			f, err := mem.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE, 0o755)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write([]byte(data)); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
		var errs strings.Builder
		// The option gives an absolute path, which has a drive on Windows.
		dir := "/bin"
		if runtime.GOOS == "windows" {
			dir = `C:\bin`
		}
		l := &linker{ns: mem, target: "/opt/hail", dir: dir, hard: hard, errs: &errs}
		// file is the name in mem of the link of an applet.
		file := func(name string) string {
			return "bin/" + filepath.Base(l.path(name))
		}
		write("opt/hail", "hail")
		write(file("cp"), "GNU")

		names := []string{"[", "cat", "cp"}
		// The second run finds its own links.
		for range 2 {
			errs.Reset()
			if err := installLinks(l, names); !errors.Is(err, errLinks) {
				t.Fatalf("hard %t: installLinks = %v, want errLinks for cp", hard, err)
			}
			if want := "hail: " + l.path("cp") + ": another file has this name\n"; errs.String() != want {
				t.Errorf("hard %t: the message is %q, want %q", hard, errs.String(), want)
			}
		}
		for name, want := range map[string]string{"[": "hail", "cat": "hail", "cp": "GNU"} {
			if buf, err := fs.ReadFile(mem, file(name)); err != nil || string(buf) != want {
				t.Errorf("hard %t: %s holds %q, %v, want %q", hard, name, buf, err, want)
			}
		}
		if target, err := fs.ReadLink(mem, file("cat")); !hard && (err != nil || target != "/opt/hail") {
			t.Errorf("cat is a link to %q, %v", target, err)
		}

		if err := removeLinks(l, append(names, "ls")); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]bool{"[": false, "cat": false, "cp": true} {
			if _, err := fs.Lstat(mem, file(name)); (err == nil) != want {
				t.Errorf("hard %t: after removeLinks, %s: %v", hard, name, err)
			}
		}
		if _, err := fs.Stat(mem, "opt/hail"); err != nil {
			t.Errorf("hard %t: hail is gone: %v", hard, err)
		}
	}
}
