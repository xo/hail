//go:build !(tinygo && js)

package vfs

import (
	"io/fs"
	"os"
)

// osSameFile reports whether a and b describe one file of the system, as
// os.SameFile says.
func osSameFile(a, b fs.FileInfo) bool {
	return os.SameFile(a, b)
}
