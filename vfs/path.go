package vfs

import (
	"errors"
	"io/fs"
	"runtime"
	"strings"
	"syscall"
)

// MaxLinks is the number of symbolic links that one resolution follows before
// it fails with [syscall.ELOOP]. Linux uses the same limit.
const MaxLinks = 40

// ErrNotAbs is the error of a [Namespace] for a path that is not absolute.
var ErrNotAbs = errors.New("path is not absolute")

// Namespace maps the absolute paths of the operating system to file
// systems.
type Namespace interface {
	// Resolve returns the file system that holds the absolute path p, and
	// the name of p in that file system. The name is valid for
	// [ValidPath]. Resolve resolves each element ".." as [Clean] does.
	//
	// Resolve fails with an [*fs.PathError] that wraps [ErrNotAbs] for a
	// relative path, and one that wraps [fs.ErrNotExist] for the empty path.
	Resolve(p string) (fs.FS, string, error)
}

// ValidPath reports whether name is a valid name for the file systems of
// this package, as [fs.ValidPath] does, but it allows bytes that are not
// UTF-8. A file name of Unix is any bytes but NUL and "/", and bash can
// reach each one, so the file systems of hail take such names too.
func ValidPath(name string) bool {
	if name == "." {
		return true
	}
	for {
		i := strings.IndexByte(name, '/')
		elem := name
		if i >= 0 {
			elem = name[:i]
		}
		if elem == "" || elem == "." || elem == ".." {
			return false
		}
		if i < 0 {
			return true
		}
		name = name[i+1:]
	}
}

// IsAbs reports whether p is an absolute path, by the rules of the platform.
// On Windows, an absolute path is a volume and then a separator, as in
// C:\x, a UNC path, as in \\server\share\x, or a path of the shell that
// starts with "/", as in /c/x (D36). On other platforms, an absolute path
// starts with "/".
func IsAbs(p string) bool {
	return hostRules.isAbs(p)
}

// Abs returns the absolute form of the path p, for the working directory cwd.
// cwd is an absolute path.
//
// If p is absolute, Abs returns it as it is. Otherwise Abs returns cwd, a
// separator and p. Abs does not clean the result. An element ".." keeps the
// meaning that the kernel gives it, which is the parent of the directory
// after each symbolic link is followed. [Clean] gives it that meaning.
// The empty path stays empty, because the kernel does not find a file for
// it.
//
// On Windows, cwd can be a path of the shell, as in /c/x, whose volume is
// /c (D36). A path that starts with "\" and has no volume, as in \x, takes
// the volume of cwd. A path with a drive and no separator, as in C:x, is relative
// to the working directory of that drive. hail keeps one working directory,
// and not one for each drive. So if C: is the drive of cwd, C:x is relative
// to cwd, and otherwise C:x becomes C:\x.
func Abs(cwd, p string) string {
	return hostRules.abs(cwd, p)
}

// Clean returns the name in fsys of the path made of the elements elems,
// which start at the root of fsys. The result is valid for [ValidPath].
//
// Clean drops each empty element and each element ".". It appends each other
// element as it is, with no system call. An element ".." removes the last
// element so far, but first Clean makes the elements so far physical. It
// walks them from the root with [fs.Lstat]. For each symbolic link, it reads
// the link with [fs.ReadLink] and puts the text of the link in its place. If
// the text is absolute, the walk starts again at the root of fsys. If the
// text is relative, it is relative to the parent of the link. ".." at the
// root stays at the root.
//
// A name of [io/fs] cannot hold "..", so the shell cannot leave ".." for the
// file system to resolve. The kernel resolves ".." after it follows each
// symbolic link, and bash sees files as the kernel does. Clean gives the same
// result. The logical paths of cd -L are a matter for the interpreter, not
// for this package.
//
// A path with no ".." costs no system call. If fsys is not an
// [fs.ReadLinkFS], Clean removes the last element for ".." with no system
// call. Clean follows at most [MaxLinks] links, and then fails with an error
// that wraps [syscall.ELOOP]. If an element before ".." is not a directory,
// Clean fails with an error that wraps [syscall.ENOTDIR].
//
// On Windows, the text of a link that names a volume is taken as rooted in
// fsys. Clean cannot follow a link to another volume.
func Clean(fsys fs.FS, elems []string) (string, error) {
	rl, _ := fsys.(fs.ReadLinkFS)
	out := make([]string, 0, len(elems))
	known, links := 0, 0
	for _, e := range elems {
		switch e {
		case "", ".":
			continue
		case "..":
		default:
			out = append(out, e)
			continue
		}
		if rl != nil && known < len(out) {
			var err error
			if out, err = physical(rl, out, known, &links); err != nil {
				return "", err
			}
		}
		if len(out) > 0 {
			out = out[:len(out)-1]
		}
		known = len(out)
	}
	if len(out) == 0 {
		return ".", nil
	}
	return strings.Join(out, "/"), nil
}

// physical returns the physical form of the elements out. The first known
// elements are physical already. links counts the links that the resolution
// follows.
func physical(rl fs.ReadLinkFS, out []string, known int, links *int) ([]string, error) {
	cur := make([]string, known, len(out))
	copy(cur, out[:known])
	queue := append([]string(nil), out[known:]...)
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		switch e {
		case "", ".":
			continue
		case "..":
			if len(cur) > 0 {
				cur = cur[:len(cur)-1]
			}
			continue
		}
		name := e
		if len(cur) > 0 {
			name = strings.Join(cur, "/") + "/" + e
		}
		info, err := rl.Lstat(name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.IsDir() {
				return nil, &fs.PathError{Op: "resolve", Path: name, Err: syscall.ENOTDIR}
			}
			cur = append(cur, e)
			continue
		}
		if *links++; *links > MaxLinks {
			return nil, &fs.PathError{Op: "resolve", Path: name, Err: syscall.ELOOP}
		}
		target, err := rl.ReadLink(name)
		if err != nil {
			return nil, err
		}
		rooted, telems := hostRules.splitTarget(target)
		if rooted {
			cur = cur[:0]
		}
		queue = append(telems, queue...)
	}
	return cur, nil
}

// pathRules are the rules for the paths of one platform. The functions of
// this package use hostRules. The tests also use the rules of Windows on
// other platforms.
type pathRules struct {
	// windows is true for the rules of Windows: volumes, and "\" as a
	// separator beside "/".
	windows bool
}

// hostRules are the rules of the platform that hail runs on.
var hostRules = pathRules{windows: runtime.GOOS == "windows"}

// isSep reports whether c is a separator.
func (r pathRules) isSep(c byte) bool {
	return c == '/' || r.windows && c == '\\'
}

// sep returns the separator that the rules add between two elements.
func (r pathRules) sep() string {
	if r.windows {
		return `\`
	}
	return "/"
}

// volumeLen returns the length of the volume at the start of p. It is 0 when
// p has no volume, and always on platforms other than Windows.
func (r pathRules) volumeLen(p string) int {
	if !r.windows {
		return 0
	}
	// A drive, as in C:. Like path/filepath, volumeLen takes any byte as the
	// letter of the drive.
	if len(p) >= 2 && p[1] == ':' {
		return 2
	}
	if len(p) < 2 || !r.isSep(p[0]) {
		return 0
	}
	// A device path, as in \\.\C:, \\?\C: or \??\C:, has a volume up to the
	// next separator. \\?\UNC\server\share has the volume
	// \\?\UNC\server\share.
	device := len(p) >= 3 && (r.isSep(p[1]) && (p[2] == '.' || p[2] == '?') || p[1] == '?' && p[2] == '?')
	if device && (len(p) == 3 || r.isSep(p[3])) {
		switch {
		case len(p) == 3:
			return 3
		case len(p) >= 7 && strings.EqualFold(p[4:7], "UNC") && (len(p) == 7 || r.isSep(p[7])):
			return r.uncLen(p, 8)
		}
		return r.elemEnd(p, 4)
	}
	if !r.isSep(p[1]) {
		return 0
	}
	return r.uncLen(p, 2)
}

// uncLen returns the end of the server and the share that start at index
// start of p.
func (r pathRules) uncLen(p string, start int) int {
	end := r.elemEnd(p, start)
	return r.elemEnd(p, end+1)
}

// elemEnd returns the index of the first separator in p at or after start,
// or len(p).
func (r pathRules) elemEnd(p string, start int) int {
	for i := start; i < len(p); i++ {
		if r.isSep(p[i]) {
			return i
		}
	}
	return len(p)
}

// isAbs reports whether p is absolute under r.
func (r pathRules) isAbs(p string) bool {
	if !r.windows {
		return strings.HasPrefix(p, "/")
	}
	n := r.volumeLen(p)
	switch {
	case n == 0:
		// A path of the shell, as in /c/x or /tmp, is absolute (D36).
		return p != "" && p[0] == '/'
	case n > 2:
		// A UNC path or a device path.
		return true
	}
	return len(p) > n && r.isSep(p[n])
}

// abs returns the absolute form of p for the working directory cwd under r.
// See [Abs].
func (r pathRules) abs(cwd, p string) string {
	switch {
	case p == "" || r.isAbs(p):
		return p
	case !r.windows:
		return r.join(cwd, p)
	}
	n := r.volumeLen(p)
	cwdVol := cwd[:r.volumeLen(cwd)]
	drive := ShellDrive(cwd)
	if cwdVol == "" && drive != 0 {
		// The working directory is a path of the shell, as in /c/x, whose
		// volume is /c (D36).
		cwdVol = cwd[:2]
	}
	switch {
	case n == 0 && r.isSep(p[0]) && cwdVol == "":
		// A working directory under "/" has no drive. \x reads as /x.
		return "/" + p[1:]
	case n == 0 && r.isSep(p[0]):
		return cwdVol + p
	case n == 0:
		return r.join(cwd, p)
	case strings.EqualFold(p[:n], cwdVol) || n == 2 && drive != 0 && lower(p[0]) == drive:
		return r.join(cwd, p[n:])
	}
	return p[:n] + r.sep() + p[n:]
}

// join returns dir, a separator and p, with no second separator when dir
// ends with one.
func (r pathRules) join(dir, p string) string {
	switch {
	case p == "":
		return dir
	case dir == "" || r.isSep(dir[len(dir)-1]):
		return dir + p
	case dir[0] == '/':
		// A path of the shell takes "/", on Windows too (D36).
		return dir + "/" + p
	}
	return dir + r.sep() + p
}

// split returns the elements of s, with no empty element.
func (r pathRules) split(s string) []string {
	return strings.FieldsFunc(s, func(c rune) bool {
		return c < 0x80 && r.isSep(byte(c))
	})
}

// splitAbs returns the volume of the absolute path p and its elements.
func (r pathRules) splitAbs(p string) (string, []string, error) {
	switch {
	case p == "":
		return "", nil, &fs.PathError{Op: "resolve", Path: p, Err: fs.ErrNotExist}
	case !r.isAbs(p):
		return "", nil, &fs.PathError{Op: "resolve", Path: p, Err: ErrNotAbs}
	}
	n := r.volumeLen(p)
	return p[:n], r.split(p[n:]), nil
}

// splitTarget returns the elements of the text of a symbolic link, and
// whether the text is rooted. On Windows, a text with a volume is rooted, and
// the volume is dropped.
func (r pathRules) splitTarget(t string) (bool, []string) {
	n := r.volumeLen(t)
	rooted := n > 0 || t != "" && r.isSep(t[0])
	return rooted, r.split(t[n:])
}
