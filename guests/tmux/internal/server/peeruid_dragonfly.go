package server

import (
	"encoding/binary"

	"golang.org/x/sys/unix"
)

// socketPeer returns the user and the group of a peer, or -1 for each. The
// system gives a struct xucred, of which IPv6Mreq holds the start: a version,
// the user, the number of groups, and the first group.
func socketPeer(fd int) (uid, gid int) {
	const solLocal, localPeerCred = 0, 1 // sys/un.h
	m, err := unix.GetsockoptIPv6Mreq(fd, solLocal, localPeerCred)
	if err != nil {
		return -1, -1
	}
	b := m.Multiaddr[:]
	if binary.NativeEndian.Uint16(b[8:]) == 0 {
		return -1, -1 // each user has a group. User 0 would be root
	}
	return int(binary.NativeEndian.Uint32(b[4:])), int(binary.NativeEndian.Uint32(b[12:]))
}
