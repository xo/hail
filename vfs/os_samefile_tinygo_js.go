//go:build tinygo && js

package vfs

import "io/fs"

// osSameFile reports false. The os package of TinyGo for the browser has no
// SameFile, and the files of the browser are in memory, where [SameFile]
// compares the inodes.
func osSameFile(fs.FileInfo, fs.FileInfo) bool {
	return false
}
