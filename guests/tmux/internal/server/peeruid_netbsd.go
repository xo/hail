package server

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// localPeerID is LOCAL_PEEREID of sys/un.h. Its level is 0.
const localPeerID = 3

// socketPeer returns the user and the group at the other end of a socket, or -1
// when the system does not say.
//
// The system writes a struct unpcbid, which is a pid, a uid and a gid of 4
// bytes each. The package unix has no function for it. This one gives room for
// 20 bytes of any option.
func socketPeer(fd int) (uid, gid int) {
	m, err := unix.GetsockoptIPv6Mreq(fd, 0, localPeerID)
	if err != nil {
		return -1, -1
	}
	b := m.Multiaddr[:]
	if binary.NativeEndian.Uint32(b) == 0 {
		return -1, -1 // nothing is there, and user 0 would be root
	}
	return int(binary.NativeEndian.Uint32(b[4:])), int(binary.NativeEndian.Uint32(b[8:]))
}
