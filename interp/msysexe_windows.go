//go:build windows

package interp

// This file finds whether a program of Windows links the runtime of MSYS2
// or of Cygwin, as the runtime of MSYS2 in Git Bash finds it before it
// converts the arguments of a program (D36, msys.go). It reads the table
// of imports of the file, which needs debug/pe, and only Windows needs it.

import (
	"debug/pe"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/xo/hail/vfs"
)

// msysExe is what msysCache holds of one program.
type msysExe struct {
	size    int64
	modTime time.Time
	msys    bool
}

// msysCache holds the answer of isMSYSProgram for each path, so that a
// loop that runs a program reads its imports once.
var msysCache sync.Map

// isMSYSProgram reports whether the program at path imports msys-2.0.dll
// or cygwin1.dll. Such a program reads the paths of the shell itself, and
// gets its arguments as they are. Any other file, such as a batch file,
// gets them converted.
func (s *Shell) isMSYSProgram(path string) bool {
	key := vfs.Abs(s.dir, path)
	fsys, name, err := s.ns.Resolve(key)
	if err != nil {
		return false
	}
	info, err := fs.Stat(fsys, name)
	if err != nil || info.IsDir() {
		return false
	}
	if e, ok := msysCache.Load(key); ok {
		if e := e.(msysExe); e.size == info.Size() && e.modTime.Equal(info.ModTime()) {
			return e.msys
		}
	}
	msys := false
	if f, err := fsys.Open(name); err == nil {
		if ra, ok := f.(io.ReaderAt); ok {
			msys = importsMSYS(ra)
		}
		f.Close()
	}
	msysCache.Store(key, msysExe{size: info.Size(), modTime: info.ModTime(), msys: msys})
	return msys
}

// importsMSYS reports whether the file of PE that r reads imports the
// runtime of MSYS2 or of Cygwin.
func importsMSYS(r io.ReaderAt) bool {
	f, err := pe.NewFile(r)
	if err != nil {
		return false
	}
	defer f.Close()
	// ImportedLibraries of debug/pe gives no library, so the libraries
	// come from the imported symbols, as in symbol:library.
	syms, err := f.ImportedSymbols()
	if err != nil {
		return false
	}
	for _, sym := range syms {
		_, lib, _ := strings.Cut(sym, ":")
		switch strings.ToLower(lib) {
		case "msys-2.0.dll", "cygwin1.dll":
			return true
		}
	}
	return false
}
