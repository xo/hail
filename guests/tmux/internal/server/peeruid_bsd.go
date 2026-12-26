//go:build darwin || freebsd

package server

import "golang.org/x/sys/unix"

func socketUser(fd int) int {
	c, err := unix.GetsockoptXucred(fd, 0, unix.LOCAL_PEERCRED) // 0 is SOL_LOCAL
	if err != nil {
		return -1
	}
	return int(c.Uid)
}
