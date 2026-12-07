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
	// NoLinks follows no symbolic link, as realpath -s does. It implies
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
	if o.Logical || o.NoLinks {
		abs = lexical(abs)
	}
	dirWanted := strings.HasSuffix(p, "/")
	rest := split(abs)
	resolved := "/"
	links := 0
	for len(rest) > 0 {
		e := rest[0]
		rest = rest[1:]
		if e == ".." {
			resolved = path.Dir(resolved)
			continue
		}
		next := path.Join(resolved, e)
		last := len(rest) == 0
		var info fs.FileInfo
		var err error
		if o.NoLinks {
			info, err = inv.Stat(next)
		} else {
			info, err = inv.Lstat(next)
		}
		if err != nil {
			errno := applet.Unwrap(err)
			switch {
			case o.Missing == Any:
			case o.Missing == AllButLast && last && errno == syscall.ENOENT:
			default:
				return "", errno
			}
			resolved = next
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 && !o.NoLinks {
			if links++; links > vfs.MaxLinks {
				if o.Missing == Any {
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
// text, as realpath -L does.
func lexical(p string) string {
	return path.Clean("/" + p)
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
