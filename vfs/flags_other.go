//go:build !unix || wasip2

package vfs

import "os"

// The flags of OpenFile that the os package does not name. The system has
// no flag for them, so they take bits that no flag of the os package uses,
// and the os backend checks them itself. TinyGo for WASI and for the
// browser takes its flags from wasi-libc, where O_WRONLY is 1<<28 and
// O_RDONLY is 1<<26, so these flags take bits 20 to 23.
const (
	// O_NOFOLLOW fails the open with ELOOP when the last element of the
	// name is a symbolic link.
	O_NOFOLLOW = 1 << 22
	// O_DIRECTORY fails the open with ENOTDIR when the file is not a
	// directory.
	O_DIRECTORY = 1 << 23
	// O_NONBLOCK opens a named pipe without a wait for its other end. The
	// os backend drops it on these platforms.
	O_NONBLOCK = 1 << 21
	// O_SHARE_DELETE lets another open of the file, or the program itself,
	// remove or replace the file while it is open, as Unix does. Only
	// Windows needs it.
	O_SHARE_DELETE = 1 << 20
)

// osFlags are the flags of the os package.
const osFlags = os.O_RDONLY | os.O_WRONLY | os.O_RDWR | os.O_APPEND |
	os.O_CREATE | os.O_EXCL | os.O_SYNC | os.O_TRUNC

// A build fails here when a flag of this file shares a bit with a flag of
// the os package, because the negative of a constant above 0 does not fit
// in a uint.
const _ = -uint((O_NOFOLLOW | O_DIRECTORY | O_NONBLOCK | O_SHARE_DELETE) & osFlags)

// nativeFlags are the flags of this file that the system takes as they
// are: none.
const nativeFlags = 0

// droppedFlags are the flags of this file that the os backend drops.
const droppedFlags = O_NONBLOCK | O_SHARE_DELETE
