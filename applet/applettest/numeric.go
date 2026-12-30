package applettest

import (
	"io/fs"
	"path"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// commaLocale is a locale with the decimal sign "," and with "." between the
// thousands. commaFiles holds its files LC_NUMERIC: the one that localedef of
// glibc 2.44 writes, from a source of this project, and the one of macOS and
// BSD.
const commaLocale = "de_DE.UTF-8"

var commaFiles = [...]struct{ name, data string }{
	{"usr/lib/locale/" + commaLocale + "/LC_NUMERIC", "\x14\x11\x03 \x06\x00\x00\x00" +
		" \x00\x00\x00\"\x00\x00\x00$\x00\x00\x00(\x00\x00\x00,\x00\x00\x000\x00\x00\x00" +
		",\x00.\x00\x03\x03\x00\x00,\x00\x00\x00.\x00\x00\x00UTF-8\x00"},
	{"usr/share/locale/" + commaLocale + "/LC_NUMERIC", ",\n.\n3\n"},
}

// CommaLocale adds a locale with a comma as the decimal sign to the system fsys
// (D132). [NumericEnv] then gives the variables that choose it. It skips the
// test on a system whose C library has no such locale.
func CommaLocale(t testing.TB, fsys fs.FS) {
	t.Helper()
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd", "netbsd", "windows":
	default:
		t.Skipf("%s writes a point in every locale", runtime.GOOS)
	}
	for _, file := range commaFiles {
		dir := ""
		for _, part := range strings.Split(path.Dir(file.name), "/") {
			dir = path.Join(dir, part)
			if _, err := fs.Stat(fsys, dir); err == nil {
				continue
			}
			if err := vfs.Mkdir(fsys, dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		f, err := vfs.OpenFile(fsys, file.name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(file.data)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// NumericEnv returns the variables that choose the locale of [CommaLocale] for
// the numbers, or none when ns does not have it. They come after LC_ALL=C in
// the environment of a test.
func NumericEnv(ns vfs.Namespace) applet.Environ {
	fsys, name, err := ns.Resolve("/" + commaFiles[0].name)
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(fsys, name); err != nil {
		return nil
	}
	return applet.Environ{"LC_ALL=", "LC_NUMERIC=" + commaLocale}
}
