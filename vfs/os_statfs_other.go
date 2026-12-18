//go:build (!linux && !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !windows) || wasip2

package vfs

// This file holds Statfs of the os backend on platforms other than Linux,
// macOS, the BSD systems and Windows. It is part of the os backend. See
// os.go.

// Statfs fails with an error that wraps [errors.ErrUnsupported].
func (f *osFS) Statfs(name string) (Statfs, error) {
	if _, err := f.path("statfs", name); err != nil {
		return Statfs{}, err
	}
	return Statfs{}, unsupported("statfs", name)
}
