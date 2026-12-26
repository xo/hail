package applet

import (
	"net/netip"
)

// GroupMember is a multicast group that a link of the system listens to.
type GroupMember struct {
	// Link is the name of the link.
	Link string
	// Group is the address of the group.
	Group netip.Addr
}

// MulticastLister is a part SocketTable that lists the multicast groups of
// the links. Linux gives them in /proc/net/igmp and /proc/net/igmp6, with the
// counts of their users, so its part does not have it. The system part of
// NetBSD and OpenBSD does not have it either, because the Go library gives no
// groups there.
type MulticastLister interface {
	ListMulticast() ([]GroupMember, error)
}
