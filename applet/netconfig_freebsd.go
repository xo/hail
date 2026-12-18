package applet

import (
	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// ifListType is the table of the links.
const ifListType = route.RIBTypeInterface

// routeFlags returns the flags RTF_* of FreeBSD that the conversion needs.
func routeFlags() rtFlags {
	return rtFlags{local: unix.RTF_LOCAL, broadcast: unix.RTF_BROADCAST, multicast: unix.RTF_MULTICAST}
}

// freebsdIfMsghdr is struct if_msghdr of FreeBSD 11 and later.
// golang.org/x/sys/unix holds the layout of FreeBSD 10, whose struct
// if_data has fields of the size of a long.
type freebsdIfMsghdr struct {
	Msglen  uint16
	Version uint8
	Type    uint8
	Addrs   int32
	Flags   int32
	Index   uint16
	Spare   uint16
	Data    freebsdIfData
}

// freebsdIfData is struct if_data of FreeBSD 11 and later.
type freebsdIfData struct {
	Type, Physical, Addrlen, Hdrlen, LinkState, Vhid uint8
	Datalen                                          uint16
	Mtu, Metric                                      uint32
	Baudrate, Ipackets, Ierrors, Opackets, Oerrors   uint64
	Collisions, Ibytes, Obytes, Imcasts, Omcasts     uint64
	Iqdrops, Oqdrops, Noproto, Hwassist, Epoch       uint64
	Lastchange                                       [2]uint64
}

// interfaceInfo reads the message RTM_IFINFO of a link.
func interfaceInfo(b []byte) (rtLink, bool) {
	var h freebsdIfMsghdr
	if len(b) < 4 || b[3] != unix.RTM_IFINFO || !decode(b, &h) {
		return rtLink{}, false
	}
	d := &h.Data
	return rtLink{
		flags: uint32(h.Flags),
		typ:   d.Type,
		mtu:   d.Mtu,
		state: bsdLinkState(int(d.LinkState)),
		stats: LinkStats{
			RxPackets:  d.Ipackets,
			TxPackets:  d.Opackets,
			RxBytes:    d.Ibytes,
			TxBytes:    d.Obytes,
			RxErrors:   d.Ierrors,
			TxErrors:   d.Oerrors,
			RxDropped:  d.Iqdrops,
			TxDropped:  d.Oqdrops,
			Multicast:  d.Imcasts,
			Collisions: d.Collisions,
		},
	}, true
}

// readMedia does nothing, because the message of a link holds the state
// of its carrier.
func readMedia(*rtLink) {}
