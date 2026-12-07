//go:build !unix || wasip2

package vfs

// The flags of OpenFile that the os package does not name. The system has
// no flag for them, so they take bits that no flag of the os package uses,
// and the os backend checks them itself.
const (
	// O_NOFOLLOW fails the open with ELOOP when the last element of the
	// name is a symbolic link.
	O_NOFOLLOW = 1 << 28
	// O_DIRECTORY fails the open with ENOTDIR when the file is not a
	// directory.
	O_DIRECTORY = 1 << 29
	// O_NONBLOCK opens a named pipe without a wait for its other end. The
	// os backend drops it on these platforms.
	O_NONBLOCK = 1 << 27
)

// nativeFlags are the flags of this file that the system takes as they
// are: none.
const nativeFlags = 0

// droppedFlags are the flags of this file that the os backend drops.
const droppedFlags = O_NONBLOCK
