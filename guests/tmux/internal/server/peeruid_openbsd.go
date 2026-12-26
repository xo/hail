package server

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// socketPeer returns the user and the group at the other end of a socket, or -1
// when the system does not say.
//
// The system writes a struct sockpeercred, which is a uid, a gid and a pid of 4
// bytes each. The package unix has no function for it. This one gives room for
// 20 bytes of any option, and calls the C library, as OpenBSD asks for.
func socketPeer(fd int) (uid, gid int) {
	m, err := unix.GetsockoptIPv6Mreq(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return -1, -1
	}
	b := m.Multiaddr[:]
	if binary.NativeEndian.Uint32(b[8:]) == 0 {
		return -1, -1 // nothing is there, and user 0 would be root
	}
	return int(binary.NativeEndian.Uint32(b)), int(binary.NativeEndian.Uint32(b[4:]))
}
