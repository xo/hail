//go:build (!linux && !openbsd && !darwin && !freebsd && !netbsd && !dragonfly) || wasip2

package vfs

import "io/fs"

// This file is the place of sysStat on platforms whose os package gives no
// *syscall.Stat_t, such as Windows. It is part of the os backend. See
// os.go.

// sysStat returns false: the backend does not give the details.
func sysStat(fs.FileInfo) (*FileStat, bool) {
	return nil, false
}
