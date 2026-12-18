//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package vfs

// cString returns the bytes of b before the first NUL.
func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// fsidOf returns the two words of f_fsid as Statfs.ID holds them.
func fsidOf(v [2]int32) uint64 {
	return uint64(uint32(v[0]))<<32 | uint64(uint32(v[1]))
}

// stRdonly is ST_RDONLY of Linux, the flag of Statfs.Flags for a file
// system that is read-only.
const stRdonly = 1

// mountFlags returns the flags of Statfs for a file system that is
// read-only when ro is true.
func mountFlags(ro bool) uint64 {
	if ro {
		return stRdonly
	}
	return 0
}
