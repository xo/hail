//go:build !unix || wasip2

package vfs

import "io/fs"

// This file holds Mkfifo of the os backend on platforms other than Unix,
// which have no named pipe in the file system. It is part of the os backend.
// See os.go.

// Mkfifo fails with an error that wraps [errors.ErrUnsupported].
func (f *osFS) Mkfifo(name string, _ fs.FileMode) error {
	if _, err := f.path("mkfifo", name); err != nil {
		return err
	}
	return unsupported("mkfifo", name)
}
