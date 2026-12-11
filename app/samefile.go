//go:build !(tinygo && js)

package app

import (
	"io/fs"
	"os"
)

// sameFile reports whether a and b describe the same file.
func sameFile(a, b fs.FileInfo) bool {
	return os.SameFile(a, b)
}
