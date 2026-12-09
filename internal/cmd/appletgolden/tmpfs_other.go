//go:build !linux

package main

// needTmpfs returns nil. The goldens are recorded on Linux, and only Linux
// has the check of the file system.
func needTmpfs() error {
	return nil
}
