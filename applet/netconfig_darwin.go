package applet

import (
	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// ifListType is the table of the links of macOS that has counters of 64
// bits.
const ifListType = route.RIBType(unix.NET_RT_IFLIST2)

// routeFlags returns the flags RTF_* of macOS that the conversion needs.
func routeFlags() rtFlags {
	return rtFlags{
		cloned:    unix.RTF_WASCLONED,
		ifScope:   unix.RTF_IFSCOPE,
		local:     unix.RTF_LOCAL,
		broadcast: unix.RTF_BROADCAST,
		multicast: unix.RTF_MULTICAST,
	}
}

// interfaceInfo reads the message RTM_IFINFO2 of a link. macOS gives no
// state of the carrier in it, and readMedia reads that.
func interfaceInfo(b []byte) (rtLink, bool) {
	var h unix.IfMsghdr2
	if len(b) < 4 || b[3] != unix.RTM_IFINFO2 || !decode(b, &h) {
		return rtLink{}, false
	}
	d := &h.Data
	return rtLink{
		flags: uint32(h.Flags),
		typ:   d.Type,
		mtu:   d.Mtu,
		stats: LinkStats{
			RxPackets:  d.Ipackets,
			TxPackets:  d.Opackets,
			RxBytes:    d.Ibytes,
			TxBytes:    d.Obytes,
			RxErrors:   d.Ierrors,
			TxErrors:   d.Oerrors,
			RxDropped:  d.Iqdrops,
			Multicast:  d.Imcasts,
			Collisions: d.Collisions,
		},
	}, true
}
