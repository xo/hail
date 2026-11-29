//go:build unix && !wasip2

package main

import (
	"os"
	"strconv"

	"github.com/xo/hail/interp"
	"golang.org/x/sys/unix"
)

// maxInherited is the highest descriptor that inheritedFiles looks for.
const maxInherited = 255

// inheritedFiles returns the descriptors above 2 that hail got from its
// parent, as bash keeps them. The parent left each one open across execve,
// so none has FD_CLOEXEC. The runtime opens its own descriptors with
// FD_CLOEXEC, so they are not taken.
//
// inheritedFiles sets FD_CLOEXEC on each descriptor that it takes. It runs
// once, at start-up, which D7 allows. After that, a child gets a descriptor
// only through the table of the shell, and so not after exec 3>&-.
func inheritedFiles() map[int]*interp.InheritedFile {
	files := make(map[int]*interp.InheritedFile)
	for fd := 3; fd <= maxInherited; fd++ {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			continue
		}
		mode, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil {
			continue
		}
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, flags|unix.FD_CLOEXEC); err != nil {
			continue
		}
		acc := mode & unix.O_ACCMODE
		files[fd] = &interp.InheritedFile{
			File:  os.NewFile(uintptr(fd), "/dev/fd/"+strconv.Itoa(fd)),
			Read:  acc == unix.O_RDONLY || acc == unix.O_RDWR,
			Write: acc == unix.O_WRONLY || acc == unix.O_RDWR,
		}
	}
	return files
}
