//go:build !(darwin || dragonfly || freebsd || netbsd || openbsd)

package vfs

import (
	"errors"
	"io/fs"
)

// LinkModes is true on a system where a symbolic link has a mode of its own.
const LinkModes = false

// ChmodLink fails, because this system keeps no mode for a symbolic link.
func ChmodLink(_ Dir, name string, _ fs.FileMode) error {
	return &fs.PathError{Op: "chmod", Path: name, Err: errors.ErrUnsupported}
}
