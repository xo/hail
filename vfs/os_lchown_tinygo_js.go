//go:build tinygo && js

package vfs

// Lchown fails with an error that wraps [errors.ErrUnsupported]. The os
// package of TinyGo for the browser has no Lchown.
func (f *osFS) Lchown(name string, uid, gid int) error {
	if _, err := f.path("lchown", name); err != nil {
		return err
	}
	return unsupported("lchown", name)
}
