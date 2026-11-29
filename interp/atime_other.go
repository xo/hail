//go:build (!linux && !darwin && !freebsd && !netbsd) || wasip2

package interp

// This file stands in for atime_linux.go and atime_bsd.go on a system
// whose time of the last access hail does not read.

import (
	"io/fs"
	"time"
)

// fileAtime returns false: the time of the last access is not known here.
func fileAtime(fs.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
