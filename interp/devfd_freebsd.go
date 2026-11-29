package interp

import (
	"sync"

	"golang.org/x/sys/unix"
)

// devFdNamesAll reports whether /dev/fd names each descriptor of a process.
// FreeBSD gives /dev/fd/0, 1 and 2 in devfs, and names the others only when
// fdescfs is mounted on /dev/fd. Without it, bash gives a process
// substitution a named pipe, and so does hail.
var devFdNamesAll = sync.OnceValue(func() bool {
	var st unix.Statfs_t
	if unix.Statfs("/dev/fd", &st) != nil {
		return false
	}
	return unix.ByteSliceToString(st.Fstypename[:]) == "fdescfs"
})
