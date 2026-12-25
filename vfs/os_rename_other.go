//go:build (!unix && !windows) || wasip2

package vfs

import "os"

// rename renames the file oldp to newp.
func rename(oldp, newp string) error {
	return os.Rename(oldp, newp)
}
