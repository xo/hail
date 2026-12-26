//go:build darwin || freebsd

package server

import "golang.org/x/sys/unix"

func socketGroup(fd int) int {
	c, err := unix.GetsockoptXucred(fd, 0, unix.LOCAL_PEERCRED) // 0 is SOL_LOCAL
	if err != nil || c.Ngroups == 0 {
		return -1
	}
	return int(c.Groups[0])
}
