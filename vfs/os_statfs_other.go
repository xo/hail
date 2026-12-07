//go:build !linux || wasip2

package vfs

// This file holds Statfs of the os backend on platforms other than Linux.
// It is part of the os backend. See os.go.

// Statfs fails with an error that wraps [errors.ErrUnsupported]. The calls
// of the BSD systems, macOS and Windows give other fields, and no applet
// needs them yet.
func (f *osFS) Statfs(name string) (Statfs, error) {
	if _, err := f.path("statfs", name); err != nil {
		return Statfs{}, err
	}
	return Statfs{}, unsupported("statfs", name)
}
