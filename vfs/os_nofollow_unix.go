//go:build unix && !wasip2

package vfs

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// noFollowErr turns the error err of an open of the path p with
// O_NOFOLLOW into ELOOP when p is a symbolic link. FreeBSD and DragonFly
// BSD give EMLINK there, and NetBSD gives EFTYPE.
func noFollowErr(err error, p string) error {
	if !errors.Is(err, unix.EMLINK) && !errors.Is(err, errNoFollow) {
		return err
	}
	info, lerr := os.Lstat(p)
	if lerr != nil || info.Mode()&fs.ModeSymlink == 0 {
		return err
	}
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		pe.Err = unix.ELOOP
	}
	return err
}
