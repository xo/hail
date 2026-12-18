//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package vfs

import "os"

// hardLink makes newp a hard link to oldp, with os.Link. On Linux it links
// a symbolic link at oldp itself.
func hardLink(oldp, newp string) error {
	return os.Link(oldp, newp)
}
