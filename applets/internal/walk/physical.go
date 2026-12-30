package walk

import (
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// OpenPhysical opens the directory p, and follows no symbolic link in p. It
// goes through the directories one at a time, each opened from the one
// before it. It keeps open only those that a later ".." goes back to.
func OpenPhysical(inv *applet.Invocation, p string) (vfs.Dir, error) {
	base := "."
	if strings.HasPrefix(p, "/") {
		base = "/"
	}
	d, err := openBase(inv, base)
	if err != nil {
		return nil, err
	}
	// open holds the directories from the base down to the current one.
	open := []vfs.Dir{d}
	defer func() {
		for _, d := range open {
			d.Close()
		}
	}()
	elems := strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
	last := -1
	for i, e := range elems {
		if e == ".." {
			last = i
		}
	}
	for i, e := range elems {
		switch {
		case e == ".":
			continue
		case e != "..":
			sub, err := open[len(open)-1].OpenDir(e)
			if err != nil {
				return nil, err
			}
			if i > last {
				for _, d := range open {
					d.Close()
				}
				open = open[:0]
			}
			open = append(open, sub)
			continue
		case len(open) > 1:
			open[len(open)-1].Close()
			open = open[:len(open)-1]
			continue
		case base == "/":
			continue
		case base == ".":
			base = ".."
		default:
			base += "/.."
		}
		up, err := openBase(inv, base)
		if err != nil {
			return nil, err
		}
		open[0].Close()
		open[0] = up
	}
	d = open[len(open)-1]
	open = open[:len(open)-1]
	return d, nil
}

// openBase opens the directory p, which is the root, the working directory,
// or one above it. The path of the working directory can hold links.
func openBase(inv *applet.Invocation, p string) (vfs.Dir, error) {
	var fsys fs.FS
	fsys, name, err := Target(inv, p)
	if err != nil {
		return nil, err
	}
	return vfs.OpenDir(fsys, name)
}
