//go:build unix && !wasip2

package vfs

import "syscall"

// The flags of OpenFile that the os package does not name. Each has the
// value of the flag of the system, so that the os backend passes it on as it
// is.
const (
	// O_NOFOLLOW fails the open with ELOOP when the last element of the
	// name is a symbolic link.
	O_NOFOLLOW = syscall.O_NOFOLLOW
	// O_DIRECTORY fails the open with ENOTDIR when the file is not a
	// directory.
	O_DIRECTORY = syscall.O_DIRECTORY
	// O_NONBLOCK opens a named pipe without a wait for its other end.
	O_NONBLOCK = syscall.O_NONBLOCK
	// O_SHARE_DELETE lets a file be removed or replaced while it is open.
	// Unix always does, so the flag is empty here.
	O_SHARE_DELETE = 0
)

// nativeFlags are the flags of this file that the system takes as they
// are.
const nativeFlags = O_NOFOLLOW | O_DIRECTORY

// droppedFlags are the flags of this file that the os backend drops: none.
const droppedFlags = 0
