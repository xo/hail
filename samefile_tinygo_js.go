//go:build tinygo && js

package main

import "io/fs"

// sameFile reports false. TinyGo has no os.SameFile for the browser, so a
// browser build takes the directory that the system gives, and not $PWD.
func sameFile(fs.FileInfo, fs.FileInfo) bool {
	return false
}
