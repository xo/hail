// Package realpath holds the applets realpath and readlink, which follow
// realpath and readlink of GNU coreutils (D47, D51), and the function that
// makes a name canonical, which other applets share.
package realpath

import (
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Missing says which elements of a name must exist for [Canonicalize].
type Missing int

// The kinds of Missing.
const (
	// AllButLast needs each element but the last, as readlink -f and
	// realpath do.
	AllButLast Missing = iota
	// Existing needs each element, as readlink -e and realpath -e do.
	Existing
	// Any needs none, as readlink -m and realpath -m do.
	Any
)

// Options holds how [Canonicalize] reads a name.
type Options struct {
	// Missing says which elements must exist.
	Missing Missing
	// Logical resolves ".." in the text of the name, before any symbolic
	// link, as realpath -L does.
	Logical bool
	// NoLinks follows no symbolic link, as realpath -s does. It wins over
	// Logical.
	NoLinks bool
}

// Canonicalize returns the absolute name of the path p, relative to the
// working directory of inv, with no element ".", "..", or symbolic link
// and no slash at the end, as canonicalize_filename_mode of gnulib gives
// it.
func Canonicalize(inv *applet.Invocation, p string, o Options) (string, error) {
	if p == "" {
		return "", syscall.ENOENT
	}
	abs := inv.Abs(p)
	if !vfs.IsAbs(abs) {
		// The working directory is gone.
		return "", syscall.ENOENT
	}
	dirWanted := strings.HasSuffix(p, "/")
	if o.Logical || o.NoLinks {
		var err error
		if abs, err = lexical(inv, abs, dirWanted, o.Missing); err != nil || o.NoLinks {
			return abs, err
		}
	}
	rest := split(abs)
	first := len(rest)
	resolved := "/"
	links := 0
	for len(rest) > 0 {
		e := rest[0]
		rest = rest[1:]
		if e == ".." {
			if o.NoLinks && o.Missing != Any {
				if info, err := inv.Stat(resolved); err != nil {
					return "", applet.Unwrap(err)
				} else if !info.IsDir() {
					return "", syscall.ENOTDIR
				}
			}
			resolved = path.Dir(resolved)
			continue
		}
		next := path.Join(resolved, e)
		last := len(rest) == 0
		info, err := inv.Lstat(next)
		if err != nil {
			errno := applet.Unwrap(err)
			switch {
			case o.Missing == Any:
			case o.Missing == AllButLast && (last || o.NoLinks) && errno == syscall.ENOENT:
			default:
				return "", errno
			}
			resolved = next
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if links++; links > vfs.MaxLinks {
				// A link whose text starts with the link itself makes the
				// name longer without end.
				if o.Missing == Any && len(rest) <= first {
					resolved = next
					continue
				}
				return "", syscall.ELOOP
			}
			target, err := readLink(inv, next)
			if err != nil {
				return "", applet.Unwrap(err)
			}
			if strings.HasPrefix(target, "/") {
				resolved = "/"
			}
			rest = append(split(target), rest...)
			continue
		}
		if !info.IsDir() && (!last || dirWanted) && o.Missing != Any {
			return "", syscall.ENOTDIR
		}
		resolved = next
	}
	return resolved, nil
}

// readLink returns the text of the symbolic link at the absolute path p.
func readLink(inv *applet.Invocation, p string) (string, error) {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return "", err
	}
	return fs.ReadLink(fsys, name)
}

// split returns the elements of the path p, without empty ones and ".".
func split(p string) []string {
	var elems []string
	for _, e := range strings.Split(p, "/") {
		if e != "" && e != "." {
			elems = append(elems, e)
		}
	}
	return elems
}

// lexical returns the absolute path p with "." and ".." resolved in its
// text, as realpath -L and -s do. An element before "." or ".." must be a
// directory, and so must the last one when dirWanted is true. The other
// elements that are missing count only when missing needs the last one.
func lexical(inv *applet.Invocation, p string, dirWanted bool, missing Missing) (string, error) {
	if missing == Any {
		return path.Clean("/" + p), nil
	}
	resolved := "/"
	elems := strings.Split(strings.Trim(p, "/"), "/")
	for i, e := range elems {
		switch e {
		case "", ".":
			continue
		case "..":
			resolved = path.Dir(resolved)
			continue
		}
		resolved = path.Join(resolved, e)
		last := i == len(elems)-1
		dots := !last && (elems[i+1] == "." || elems[i+1] == "..")
		if !last && !dots {
			continue
		}
		info, err := inv.Stat(resolved)
		switch errno := applet.Unwrap(err); {
		case err != nil && last && missing == AllButLast && errno == syscall.ENOENT:
		case err != nil:
			return "", errno
		case (dots || dirWanted) && !info.IsDir():
			return "", syscall.ENOTDIR
		}
	}
	return resolved, nil
}

// Relative returns the absolute path p relative to the absolute directory
// dir, with ".." for each element of dir that p does not share.
func Relative(p, dir string) string {
	pe, de := split(p), split(dir)
	i := 0
	for i < len(pe) && i < len(de) && pe[i] == de[i] {
		i++
	}
	var parts []string
	for range de[i:] {
		parts = append(parts, "..")
	}
	parts = append(parts, pe[i:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, "/")
}

// Under reports whether the absolute path p is dir or is inside dir.
func Under(p, dir string) bool {
	return dir == "/" || p == dir || strings.HasPrefix(p, dir+"/")
}
