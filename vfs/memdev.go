package vfs

import (
	"crypto/rand"
	"io/fs"
)

// The minor numbers of the memory devices of Linux, whose major number is
// memMajor. A [Mem] gives a character device of one of these numbers what
// the device gives on Linux, so that a host page can make /dev/zero and its
// kin with Mknod (W139). Any other device reads as an empty file, as
// /dev/null does, and drops each write.
const (
	memMajor   = 1
	memZero    = 5
	memFull    = 7
	memRandom  = 8
	memURandom = 9
)

// memDevMinor returns the minor number of the node n when it is a
// character device whose major number is memMajor, or -1.
func memDevMinor(n *memNode) int {
	if n.mode&fs.ModeCharDevice == 0 {
		return -1
	}
	major := (n.rdev>>8)&0xfff | (n.rdev>>32)&^0xfff
	if major != memMajor {
		return -1
	}
	return int(n.rdev&0xff | (n.rdev>>12)&^0xff)
}

// readDevice fills p as a read of the node n gives it, when n is a device
// that has contents, and reports whether it did. /dev/zero and /dev/full
// give zero bytes, and /dev/random and /dev/urandom give random bytes. A
// read of such a device never ends.
func readDevice(n *memNode, p []byte) bool {
	switch memDevMinor(n) {
	case memZero, memFull:
		clear(p)
	case memRandom, memURandom:
		_, _ = rand.Read(p)
	default:
		return false
	}
	return true
}

// fullDevice reports whether the node n is /dev/full, which refuses each
// write with ENOSPC.
func fullDevice(n *memNode) bool {
	return memDevMinor(n) == memFull
}
