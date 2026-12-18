//go:build (!unix && !windows) || wasip2

package vfs

// This file holds OpenDir of the os backend on platforms other than Unix
// and Windows. It is part of the os backend. See os.go.

// OpenDir fails with an error that wraps [errors.ErrUnsupported]. An applet
// that changes a tree never falls back to operations on paths (D56).
func (f *osFS) OpenDir(name string) (Dir, error) {
	if _, err := f.path("opendir", name); err != nil {
		return nil, err
	}
	return nil, unsupported("opendir", name)
}
