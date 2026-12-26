//go:build !wasip2

package server

import "golang.org/x/sys/unix"

func socketGroup(fd int) int {
	c, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return -1
	}
	return int(c.Gid)
}
