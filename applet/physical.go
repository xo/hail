package applet

import (
	"errors"
	"io/fs"
	"path"
	"runtime"
	"strings"
	"syscall"

	"github.com/xo/hail/vfs"
)

// PhysicalPath returns the path p, made absolute with the working
// directory, with every symbolic link followed and no element "." or "..",
// as realpath(3) gives it. Each element but the last must exist, and the
// last too when mustExist is true. On Windows, the result is a path of the
// shell, such as /c/x for C:\x.
func (inv *Invocation) PhysicalPath(p string, mustExist bool) (string, error) {
	abs := inv.Abs(p)
	if !vfs.IsAbs(abs) {
		// The working directory is gone.
		return "", &fs.PathError{Op: "stat", Path: p, Err: syscall.ENOENT}
	}
	elems := strings.Split(shellPath(abs), "/")
	var out []string
	links := 0
	for len(elems) > 0 {
		e := elems[0]
		elems = elems[1:]
		switch e {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		cur := "/" + strings.Join(append(out, e), "/")
		fi, err := inv.Lstat(cur)
		if err != nil {
			if !mustExist && len(elems) == 0 && isNotExist(err) {
				out = append(out, e)
				continue
			}
			return "", &fs.PathError{Op: "stat", Path: p, Err: unwrapPath(err)}
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			if !fi.IsDir() && hasMore(elems) {
				return "", &fs.PathError{Op: "stat", Path: p, Err: syscall.ENOTDIR}
			}
			out = append(out, e)
			continue
		}
		if links++; links > vfs.MaxLinks {
			return "", &fs.PathError{Op: "stat", Path: p, Err: syscall.ELOOP}
		}
		fsys, name, err := inv.Resolve(cur)
		if err != nil {
			return "", err
		}
		target, err := fs.ReadLink(fsys, name)
		if err != nil {
			return "", &fs.PathError{Op: "readlink", Path: p, Err: unwrapPath(err)}
		}
		if target = shellPath(target); path.IsAbs(target) {
			out = nil
		}
		elems = append(strings.Split(target, "/"), elems...)
	}
	return "/" + strings.Join(out, "/"), nil
}

// hasMore reports whether the elements elems name more than "" and ".".
func hasMore(elems []string) bool {
	for _, e := range elems {
		if e != "" && e != "." {
			return true
		}
	}
	return false
}

// isNotExist reports whether err says that a file does not exist.
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

// IsRoot reports whether the path p names the root directory "/", as
// --preserve-root of GNU decides it: by the name that p resolves to, or by
// the file that it names, which p does not follow when it is a link. On
// Windows "/" is a folder of a drive, which the second test finds.
func (inv *Invocation) IsRoot(p string) bool {
	if _, name, err := inv.Resolve(p); err == nil && name == "." {
		return true
	}
	fi, err := inv.Lstat(p)
	if err != nil {
		return false
	}
	root, err := inv.Stat("/")
	return err == nil && vfs.SameFile(fi, root)
}

// shellPath returns p as a path of the shell on Windows, and p itself on every
// other system, where a name can hold a backslash or a colon.
func shellPath(p string) string {
	if runtime.GOOS == "windows" {
		return vfs.HostMSYS().Shell(p)
	}
	return p
}
