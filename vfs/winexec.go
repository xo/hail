package vfs

import (
	"bytes"
	"io"
	"io/fs"
	"strings"
)

// DefaultPathExt is the value of PATHEXT that Windows 11 sets, for an
// environment without PATHEXT.
const DefaultPathExt = ".COM;.EXE;.BAT;.CMD;.VBS;.VBE;.JS;.JSE;.WSF;.WSH;.MSC"

// PathExts returns the extensions of the value v of PATHEXT, in their
// order, with a dot and in upper case. An empty v is DefaultPathExt.
func PathExts(v string) []string {
	if v == "" {
		v = DefaultPathExt
	}
	var exts []string
	for e := range strings.SplitSeq(v, ";") {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		exts = append(exts, strings.ToUpper(e))
	}
	return exts
}

// extOf returns the extension of the last element of path, with its dot,
// or "".
func extOf(path string) string {
	for i := len(path) - 1; i >= 0; i-- {
		switch path[i] {
		case '.':
			return path[i:]
		case '/', '\\':
			return ""
		}
	}
	return ""
}

// HasExt reports whether the extension of path is one of exts, in any
// case.
func HasExt(path string, exts []string) bool {
	ext := extOf(path)
	if ext == "" {
		return false
	}
	for _, e := range exts {
		if strings.EqualFold(ext, e) {
			return true
		}
	}
	return false
}

// WinExecutable reports whether a file of Windows can run, as Cygwin
// decides on a file system without permissions, which Git for Windows and
// MSYS2 use: its extension is in exts, or it starts with "#!", a script,
// or with "MZ", a program. head holds the first bytes of the file.
func WinExecutable(name string, head []byte, exts []string) bool {
	return HasExt(name, exts) || bytes.HasPrefix(head, []byte("#!")) || bytes.HasPrefix(head, []byte("MZ"))
}

// CanRunWindows reports whether the file name of fsys, which is not a
// directory, can run on Windows, as [WinExecutable] decides. Windows keeps
// no mode bits that allow a file to run, so [Access] cannot tell (W21).
func CanRunWindows(fsys fs.FS, name string, exts []string) bool {
	if HasExt(name, exts) {
		return true
	}
	return WinExecutable(name, readHead(fsys, name, 2), nil)
}

// readHead returns the first n bytes of the file name of fsys, or fewer.
func readHead(fsys fs.FS, name string, n int) []byte {
	f, err := fsys.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	m, _ := io.ReadFull(f, buf)
	return buf[:m]
}

// Shebang reads the #! line at the start of data. It returns the
// interpreter and the one argument after it, as Linux reads the line: the
// rest of the line, with the blanks at its ends removed. A CR at the end of
// the line is dropped when win is true, for Windows.
func Shebang(data []byte, win bool) (interp, arg string, ok bool) {
	if !bytes.HasPrefix(data, []byte("#!")) {
		return "", "", false
	}
	line, _, _ := bytes.Cut(data[2:], []byte("\n"))
	if win {
		line = bytes.TrimSuffix(line, []byte("\r"))
	}
	text := strings.Trim(string(line), " \t")
	if text == "" {
		return "", "", false
	}
	interp = text
	if i := strings.IndexAny(text, " \t"); i >= 0 {
		interp, arg = text[:i], strings.Trim(text[i+1:], " \t")
	}
	return interp, arg, true
}
