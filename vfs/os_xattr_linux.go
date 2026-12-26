//go:build linux && !wasip2

package vfs

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// errNoXattr is the error of the kernel for an attribute that is not there.
const errNoXattr = unix.ENODATA

// openLink is 0, because the calls of extended attributes refuse a
// descriptor of O_PATH, the only one that Linux gives for a link.
const openLink = 0

// fdDir is the folder of the descriptors of the process.
const fdDir = "/proc/self/fd"

// withXattrFile calls do on the entry name of d. It names the entry through
// the descriptor of d in /proc, so that the kernel starts at the open
// directory and needs no right to read the entry. Linux 6.13 has calls that
// take a directory, but an older kernel does not. Without /proc, as after a
// chroot, it opens the entry.
func (d *osDir) withXattrFile(name string, follow bool, do func(xattrFile) error) error {
	p := fdDir + "/" + strconv.Itoa(d.fd)
	var self, dir unix.Stat_t
	if unix.Stat(p, &dir) != nil || unix.Fstat(d.fd, &self) != nil || self.Dev != dir.Dev || self.Ino != dir.Ino {
		return d.openXattrFile(name, follow, do)
	}
	return do(xattrFile{path: p + "/" + name, fd: -1, follow: follow})
}
