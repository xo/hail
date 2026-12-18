package applet

import (
	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// ifListType is the table of the links.
const ifListType = route.RIBTypeInterface

// routeFlags returns the flags RTF_* of OpenBSD that the conversion needs.
func routeFlags() rtFlags {
	return rtFlags{cloned: unix.RTF_CLONED, local: unix.RTF_LOCAL, broadcast: unix.RTF_BROADCAST, multicast: unix.RTF_MULTICAST}
}

// interfaceInfo reads the message RTM_IFINFO of a link.
func interfaceInfo(b []byte) (rtLink, bool) {
	var h unix.IfMsghdr
	if len(b) < 4 || b[3] != unix.RTM_IFINFO || !decode(b, &h) {
		return rtLink{}, false
	}
	d := &h.Data
	return rtLink{
		flags: uint32(h.Flags),
		typ:   d.Type,
		mtu:   uint32(d.Mtu),
		state: openbsdLinkState(int(d.Link_state)),
		stats: LinkStats{
			RxPackets:  uint64(d.Ipackets),
			TxPackets:  uint64(d.Opackets),
			RxBytes:    uint64(d.Ibytes),
			TxBytes:    uint64(d.Obytes),
			RxErrors:   uint64(d.Ierrors),
			TxErrors:   uint64(d.Oerrors),
			RxDropped:  uint64(d.Iqdrops),
			TxDropped:  uint64(d.Oqdrops),
			Multicast:  uint64(d.Imcasts),
			Collisions: uint64(d.Collisions),
		},
	}, true
}

// readMedia does nothing, because the message of a link holds the state
// of its carrier.
func readMedia(*rtLink) {}

// openbsdLinkState returns the state of the carrier for the state
// LINK_STATE_* s of OpenBSD, where the states from 4 up are up.
func openbsdLinkState(s int) rtLinkState {
	switch {
	case s == 0:
		return rtStateUnknown
	case s >= 4:
		return rtStateUp
	}
	return rtStateDown
}
