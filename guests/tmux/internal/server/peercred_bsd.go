//go:build openbsd || netbsd || dragonfly

package server

func socketUser(fd int) int {
	uid, _ := socketPeer(fd)
	return uid
}

func socketGroup(fd int) int {
	_, gid := socketPeer(fd)
	return gid
}
