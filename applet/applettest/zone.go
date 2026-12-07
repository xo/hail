package applettest

import (
	"archive/zip"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// An applet reads its time zone through vfs, and a case runs in memory. So
// the harness puts a database of time zones at /usr/share/zoneinfo of the
// file system of a case: the one of the system that runs the test, or the
// one that comes with Go. The answers come from the database of the host
// that recorded them, so a case uses a zone whose rules have not changed,
// such as Asia/Tokyo, or a POSIX TZ string.

// zoneFS holds the database of time zones of the test, once it is found.
var zoneFS = sync.OnceValue(func() fs.FS {
	if fi, err := os.Stat(applet.ZoneDir); err == nil && fi.IsDir() {
		return os.DirFS(applet.ZoneDir)
	}
	if goroot := os.Getenv("GOROOT"); goroot != "" || runtime.Compiler == "gc" {
		if goroot == "" {
			goroot = runtime.GOROOT()
		}
		if z, err := zip.OpenReader(filepath.Join(goroot, "lib", "time", "zoneinfo.zip")); err == nil {
			return z
		}
	}
	return nil
})

// ReadZone reads the zone file at the path p from the database of time
// zones of the test. p is absolute, under applet.ZoneDir. A test that calls
// applet.LoadZone without an invocation passes it as the reader.
func ReadZone(p string) ([]byte, error) {
	zones := zoneFS()
	name, ok := zoneName(p)
	if zones == nil || !ok {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	return fs.ReadFile(zones, name)
}

// zoneName returns the name of the absolute path p in the database of time
// zones, and false when p is not under applet.ZoneDir.
func zoneName(p string) (string, bool) {
	return under(p, applet.ZoneDir)
}

// under returns the name of the absolute path p in the folder dir, and
// false when p is not under dir.
func under(p, dir string) (string, bool) {
	p = path.Clean(p)
	if p == dir {
		return ".", true
	}
	return strings.CutPrefix(p, dir+"/")
}

// System returns the namespace ns with the databases of a case: the time
// zones of the test at applet.ZoneDir, and the terminfo database of a case
// at TerminfoDir.
func System(ns vfs.Namespace) vfs.Namespace {
	return &systemNamespace{Namespace: ns, zones: zoneFS(), terminfo: terminfoFS()}
}

// systemNamespace is a namespace with the databases of a case.
type systemNamespace struct {
	vfs.Namespace
	zones    fs.FS
	terminfo fs.FS
}

// Resolve gives a database for a path under its folder, and asks the
// namespace inside for any other path.
func (s *systemNamespace) Resolve(p string) (fs.FS, string, error) {
	if strings.HasPrefix(p, "/") {
		if name, ok := zoneName(p); ok && s.zones != nil {
			return s.zones, name, nil
		}
		if name, ok := under(p, TerminfoDir); ok {
			return s.terminfo, name, nil
		}
	}
	return s.Namespace.Resolve(p)
}
