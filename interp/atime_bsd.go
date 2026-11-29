//go:build darwin || freebsd || netbsd

package interp

// This file reads the time of the last access to a file on macOS and the
// BSDs whose information names it Atimespec, for test -N.

import (
	"io/fs"
	"syscall"
	"time"
)

// fileAtime returns the time of the last access to the file of info.
func fileAtime(info fs.FileInfo) (time.Time, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(int64(st.Atimespec.Sec), int64(st.Atimespec.Nsec)), true
}
