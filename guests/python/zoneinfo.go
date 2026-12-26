//go:build !tinygo && !js && !wasip1

package python

import (
	_ "embed"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	pyfs "github.com/goccy/go-python/fs"
	"github.com/xo/hail/guests/internal/host"
)

// sysconfigData is the module that sysconfig reads the variables of the build
// from. go-python v0.4.0 does not have it, and zoneinfo then fails (W250). It
// holds the few variables that the library reads. TZPATH is the default of
// CPython. zoneDir is added when the system has none of its folders, as on
// Windows.
const sysconfigData = `import os, sys

_tzpath = ["/usr/share/zoneinfo", "/usr/lib/zoneinfo",
           "/usr/share/lib/zoneinfo", "/etc/zoneinfo"]
if not any(map(os.path.isdir, _tzpath)):
    _tzpath.append("` + stdlibDir + "/" + zoneDir + `")

build_time_vars = {
    "MULTIARCH": sys.implementation._multiarch,
    "Py_DEBUG": 0,
    "Py_GIL_DISABLED": 0,
    "TZPATH": ":".join(_tzpath),
    "exec_prefix": sys.base_exec_prefix,
    "prefix": sys.base_prefix,
}
`

// sysconfigName is the file of sysconfigData in the standard library.
const sysconfigName = "_sysconfigdata__wasi_wasm32-wasi.py"

// zoneDir is the folder of zones in the standard library.
const zoneDir = "hail-zoneinfo"

// zoneNames holds the names of the zones in the database that Go builds into
// hail, one to a line and in order. Go has no function that lists them. They are
// the names in lib/time/zoneinfo.zip of Go 1.27.
//
//go:embed zones.txt
var zoneNames string

// zoneList returns the names of zoneNames.
var zoneList = sync.OnceValue(func() []string {
	return strings.Fields(zoneNames)
})

// zones gives an interpreter the time zones that are built into hail, as a
// folder of files. A file comes into being when the interpreter asks for it.
type zones struct {
	lib *pyfs.MemFS

	mu   sync.Mutex
	made map[string]bool
}

// newZones puts sysconfigData and the empty folder of zones into the library
// lib.
func newZones(lib *pyfs.MemFS) (*zones, error) {
	if err := lib.WriteFile(sysconfigName, []byte(sysconfigData), 0o644); err != nil {
		return nil, err
	}
	if err := lib.MkdirAll(zoneDir, 0o755); err != nil {
		return nil, err
	}
	return &zones{lib: lib, made: make(map[string]bool)}, nil
}

// prepare makes the file name of the library when it is a zone. When name is a
// folder of zones, it makes the folder, and with list also each zone.
func (z *zones) prepare(name string, list bool) error {
	name = path.Clean(name)
	if name != zoneDir && !strings.HasPrefix(name, zoneDir+"/") {
		return nil
	}
	name = strings.TrimPrefix(name[len(zoneDir):], "/")
	z.mu.Lock()
	defer z.mu.Unlock()
	names := zoneList()
	i, found := slices.BinarySearch(names, name)
	switch {
	case found:
		return z.add(name)
	case name != "" && !slices.ContainsFunc(names[i:], func(n string) bool { return strings.HasPrefix(n, name+"/") }):
		return nil
	case !list:
		return z.lib.MkdirAll(path.Join(zoneDir, name), 0o755)
	}
	for _, n := range names {
		if err := z.add(n); err != nil {
			return err
		}
	}
	return nil
}

// add makes the file of the zone name. z.mu is held.
func (z *zones) add(name string) error {
	if z.made[name] {
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	p := path.Join(zoneDir, name)
	if err := z.lib.MkdirAll(path.Dir(p), 0o755); err != nil {
		return err
	}
	if err := z.lib.WriteFile(p, host.ZoneFile(loc), 0o644); err != nil {
		return err
	}
	z.made[name] = true
	return nil
}
