//go:build !(tinygo && js)

package app

import (
	"io/fs"

	"github.com/xo/hail/vfs"
)

// sameFile reports whether a and b describe the same file.
func sameFile(a, b fs.FileInfo) bool {
	return vfs.SameFile(a, b)
}
