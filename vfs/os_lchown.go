//go:build !(tinygo && js)

package vfs

import "os"

// Lchown sets the owner and the group of the named file, and does not
// follow a symbolic link in the last element.
func (f *osFS) Lchown(name string, uid, gid int) error {
	p, err := f.path("lchown", name)
	if err != nil {
		return err
	}
	return fixErr(os.Lchown(p, uid, gid), name)
}
