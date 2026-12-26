//go:build !wasip2

package applet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"

	"golang.org/x/sys/unix"
)

// This file holds the part NetConfig of Linux. It speaks rtnetlink through
// a socket of the family AF_NETLINK, with golang.org/x/sys/unix. The
// layouts of the messages come from the headers of the kernel, which are
// under the Linux-syscall-note.

// The attributes that golang.org/x/sys/unix does not name.
const (
	iflaNetNSImmutable = 67
	ifaProto           = 11
)

// systemNetConfig is the part NetConfig of the system.
type systemNetConfig struct{}

// Dump asks the kernel for the objects of the kind kind.
func (systemNetConfig) Dump(kind NetKind, family int) (*NetObjects, error) {
	s, err := openNetlink()
	if err != nil {
		return nil, err
	}
	defer s.close()
	var typ uint16
	var body []byte
	switch kind {
	case NetLinks:
		typ, body = unix.RTM_GETLINK, make([]byte, unix.SizeofIfInfomsg)
	case NetAddrs:
		typ, body = unix.RTM_GETADDR, make([]byte, unix.SizeofIfAddrmsg)
	case NetRoutes:
		typ, body = unix.RTM_GETROUTE, make([]byte, unix.SizeofRtMsg)
	case NetNeighbors:
		typ, body = unix.RTM_GETNEIGH, make([]byte, unix.SizeofNdMsg)
	case NetRules:
		typ, body = unix.RTM_GETRULE, make([]byte, unix.SizeofRtMsg)
	default:
		return nil, fmt.Errorf("netlink: kind %d: %w", kind, unsupported)
	}
	body[0] = byte(family)
	msgs, err := s.request(typ, unix.NLM_F_DUMP, body)
	if err != nil {
		return nil, err
	}
	objs := new(NetObjects)
	for _, m := range msgs {
		switch kind {
		case NetLinks:
			if l, ok := parseLink(m); ok {
				objs.Links = append(objs.Links, l)
			}
		case NetAddrs:
			if a, ok := parseAddr(m); ok {
				objs.Addrs = append(objs.Addrs, a)
			}
		case NetRoutes:
			if r, ok := parseRoute(m); ok {
				objs.Routes = append(objs.Routes, r)
			}
		case NetNeighbors:
			if n, ok := parseNeighbor(m); ok {
				objs.Neighbors = append(objs.Neighbors, n)
			}
		case NetRules:
			if r, ok := parseRule(m); ok {
				objs.Rules = append(objs.Rules, r)
			}
		}
	}
	return objs, nil
}

// Change asks the kernel to make the change c.
func (systemNetConfig) Change(c NetChange) error {
	typ, flags, body, err := changeMessage(c)
	if err != nil {
		return err
	}
	s, err := openNetlink()
	if err != nil {
		return err
	}
	defer s.close()
	_, err = s.request(typ, flags|unix.NLM_F_ACK, body)
	return err
}

// The attributes NETNSA_* of a message RTM_NEWNSID or RTM_GETNSID, from
// the header linux/net_namespace.h of the kernel.
const (
	netnsaNSID = 1
	netnsaFD   = 3
)

// NSID asks the kernel for the identifier of the namespace of the network
// that the open file f names. A file without a descriptor names no
// namespace of the system.
func (systemNetConfig) NSID(f any) (int32, error) {
	d, ok := f.(interface{ Fd() uintptr })
	if !ok {
		return 0, fmt.Errorf("netlink: nsid: %w", unix.EBADF)
	}
	// The body is a struct rtgenmsg, padded to 4 bytes, and the
	// attribute NETNSA_FD.
	body := make([]byte, 4, 12)
	body = binary.NativeEndian.AppendUint16(body, 8)
	body = binary.NativeEndian.AppendUint16(body, netnsaFD)
	body = binary.NativeEndian.AppendUint32(body, uint32(d.Fd()))
	s, err := openNetlink()
	if err != nil {
		return 0, err
	}
	defer s.close()
	msgs, err := s.request(unix.RTM_GETNSID, 0, body)
	if err != nil {
		return 0, err
	}
	for _, m := range msgs {
		if m.typ != unix.RTM_NEWNSID || len(m.body) < 4 {
			continue
		}
		if v, ok := u32(attrs(m.body[4:])[netnsaNSID]); ok {
			return int32(v), nil
		}
	}
	return -1, nil
}

// netlinkSocket is a socket of netlink.
type netlinkSocket struct {
	fd  int
	seq uint32
}

// openNetlink opens a socket of rtnetlink.
func openNetlink() (*netlinkSocket, error) {
	return openNetlinkProtocol(unix.NETLINK_ROUTE)
}

// openNetlinkProtocol opens a socket of netlink for the protocol proto.
func openNetlinkProtocol(proto int) (*netlinkSocket, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, proto)
	if err != nil {
		return nil, fmt.Errorf("netlink: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("netlink: %w", err)
	}
	return &netlinkSocket{fd: fd}, nil
}

func (s *netlinkSocket) close() {
	unix.Close(s.fd)
}

// netlinkMessage is a message of netlink without its header.
type netlinkMessage struct {
	typ  uint16
	body []byte
}

// request sends a message of the type typ with the flags flags and the
// body body, and returns the answers until the end of a dump or the
// acknowledgment. An answer of the kernel with an error gives that error.
func (s *netlinkSocket) request(typ uint16, flags uint16, body []byte) ([]netlinkMessage, error) {
	s.seq++
	msg := make([]byte, unix.NLMSG_HDRLEN, unix.NLMSG_HDRLEN+len(body))
	msg = append(msg, body...)
	binary.NativeEndian.PutUint32(msg[0:], uint32(len(msg)))
	binary.NativeEndian.PutUint16(msg[4:], typ)
	binary.NativeEndian.PutUint16(msg[6:], unix.NLM_F_REQUEST|flags)
	binary.NativeEndian.PutUint32(msg[8:], s.seq)
	if err := unix.Sendto(s.fd, msg, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return nil, fmt.Errorf("netlink: %w", err)
	}
	var out []netlinkMessage
	buf := make([]byte, 1<<16)
	for {
		n, from, err := unix.Recvfrom(s.fd, buf, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("netlink: %w", err)
		}
		if !fromKernel(from) {
			continue
		}
		b := buf[:n]
		for len(b) >= unix.NLMSG_HDRLEN {
			l := int(binary.NativeEndian.Uint32(b[0:]))
			if l < unix.NLMSG_HDRLEN || l > len(b) {
				return nil, fmt.Errorf("netlink: %w", unix.EBADMSG)
			}
			mtype := binary.NativeEndian.Uint16(b[4:])
			mflags := binary.NativeEndian.Uint16(b[6:])
			seq := binary.NativeEndian.Uint32(b[8:])
			mbody := b[unix.NLMSG_HDRLEN:l]
			b = b[min(align4(l), len(b)):]
			if seq != s.seq {
				continue
			}
			switch mtype {
			case unix.NLMSG_DONE:
				return out, nil
			case unix.NLMSG_ERROR:
				if len(mbody) < 4 {
					return nil, fmt.Errorf("netlink: %w", unix.EBADMSG)
				}
				if e := int32(binary.NativeEndian.Uint32(mbody)); e != 0 {
					return nil, unix.Errno(-e)
				}
				return out, nil
			}
			out = append(out, netlinkMessage{typ: mtype, body: append([]byte(nil), mbody...)})
			// sock_diag gives the associations of SCTP without the flag
			// NLM_F_MULTI in the middle of a dump, which ends with
			// NLMSG_DONE only.
			if mflags&unix.NLM_F_MULTI == 0 && flags&unix.NLM_F_ACK == 0 && flags&unix.NLM_F_DUMP != unix.NLM_F_DUMP {
				return out, nil
			}
		}
	}
}

// fromKernel reports whether the kernel sent the message whose sender is
// from. Another process can send one to the socket too, and its port is not
// 0.
func fromKernel(from unix.Sockaddr) bool {
	sa, ok := from.(*unix.SockaddrNetlink)
	return ok && sa.Pid == 0
}

// attrs splits b into attributes of netlink, by type. A later attribute of
// a type replaces an earlier one.
func attrs(b []byte) map[uint16][]byte {
	m := make(map[uint16][]byte)
	for len(b) >= 4 {
		l := int(binary.NativeEndian.Uint16(b[0:]))
		t := binary.NativeEndian.Uint16(b[2:]) & 0x3fff
		if l < 4 || l > len(b) {
			break
		}
		m[t] = b[4:l]
		b = b[min(align4(l), len(b)):]
	}
	return m
}

// attrList splits b into attributes of netlink, in order, for the
// attributes that can repeat.
func attrList(b []byte) (types []uint16, values [][]byte) {
	for len(b) >= 4 {
		l := int(binary.NativeEndian.Uint16(b[0:]))
		t := binary.NativeEndian.Uint16(b[2:]) & 0x3fff
		if l < 4 || l > len(b) {
			break
		}
		types = append(types, t)
		values = append(values, b[4:l])
		b = b[min(align4(l), len(b)):]
	}
	return types, values
}

// u32 returns the number in the attribute v, and whether it has one.
func u32(v []byte) (uint32, bool) {
	if len(v) < 4 {
		return 0, false
	}
	return binary.NativeEndian.Uint32(v), true
}

// cstr returns the string in the attribute v, without its NUL.
func cstr(v []byte) string {
	for i, c := range v {
		if c == 0 {
			return string(v[:i])
		}
	}
	return string(v)
}

// ipAddr returns the address in the attribute v.
func ipAddr(v []byte) netip.Addr {
	a, _ := netip.AddrFromSlice(v)
	return a
}

// parseLink reads a message RTM_NEWLINK.
func parseLink(m netlinkMessage) (Link, bool) {
	if m.typ != unix.RTM_NEWLINK || len(m.body) < unix.SizeofIfInfomsg {
		return Link{}, false
	}
	b := m.body
	l := Link{
		Type:  binary.NativeEndian.Uint16(b[2:]),
		Index: int(int32(binary.NativeEndian.Uint32(b[4:]))),
		Flags: binary.NativeEndian.Uint32(b[8:]),
	}
	a := attrs(b[unix.SizeofIfInfomsg:])
	l.Name = cstr(a[unix.IFLA_IFNAME])
	l.MTU, _ = u32(a[unix.IFLA_MTU])
	l.Qdisc = cstr(a[unix.IFLA_QDISC])
	if v := a[unix.IFLA_OPERSTATE]; len(v) > 0 {
		l.OperState = v[0]
	}
	if v := a[unix.IFLA_LINKMODE]; len(v) > 0 {
		l.LinkMode = v[0]
	}
	l.Group, l.HasGroup = u32(a[unix.IFLA_GROUP])
	l.TxQLen, l.HasTxQLen = u32(a[unix.IFLA_TXQLEN])
	l.Addr = a[unix.IFLA_ADDRESS]
	l.Broadcast = a[unix.IFLA_BROADCAST]
	l.PermAddr = a[unix.IFLA_PERM_ADDRESS]
	if v, ok := u32(a[unix.IFLA_MASTER]); ok {
		l.Master = int(v)
	}
	if v, ok := u32(a[unix.IFLA_LINK]); ok {
		l.Parent, l.HasParent = int(v), true
	}
	if v, ok := u32(a[unix.IFLA_LINK_NETNSID]); ok {
		l.NetNSID, l.HasNetNSID = int32(v), true
	}
	if v, ok := a[unix.IFLA_PROP_LIST]; ok {
		types, values := attrList(v)
		for i, t := range types {
			if t == unix.IFLA_ALT_IFNAME {
				l.AltNames = append(l.AltNames, cstr(values[i]))
			}
		}
	}
	if v, ok := a[unix.IFLA_LINKINFO]; ok {
		info := attrs(v)
		l.Kind = cstr(info[unix.IFLA_INFO_KIND])
		l.InfoData = info[unix.IFLA_INFO_DATA]
		l.SlaveKind = cstr(info[unix.IFLA_INFO_SLAVE_KIND])
		l.SlaveData = info[unix.IFLA_INFO_SLAVE_DATA]
	}
	if v := a[unix.IFLA_STATS64]; len(v) >= 24*8 {
		var c [24]uint64
		for i := range c {
			c[i] = binary.NativeEndian.Uint64(v[i*8:])
		}
		l.Stats = &LinkStats{
			RxPackets: c[0], TxPackets: c[1], RxBytes: c[2], TxBytes: c[3],
			RxErrors: c[4], TxErrors: c[5], RxDropped: c[6], TxDropped: c[7],
			Multicast: c[8], Collisions: c[9],
			RxLengthErrors: c[10], RxOverErrors: c[11], RxCRCErrors: c[12],
			RxFrameErrors: c[13], RxFIFOErrors: c[14], RxMissedErrors: c[15],
			TxAbortedErrors: c[16], TxCarrierErrors: c[17], TxFIFOErrors: c[18],
			TxHeartbeatErrors: c[19], TxWindowErrors: c[20],
			RxCompressed: c[21], TxCompressed: c[22], RxNoHandler: c[23],
		}
	}
	if v, ok := u32(a[unix.IFLA_CARRIER_CHANGES]); ok && l.Stats != nil {
		l.Stats.CarrierChanges, l.Stats.HasCarrierChanges = uint64(v), true
	}
	d := &l.Details
	d.Promiscuity, _ = u32(a[unix.IFLA_PROMISCUITY])
	d.Allmulti, _ = u32(a[unix.IFLA_ALLMULTI])
	d.MinMTU, _ = u32(a[unix.IFLA_MIN_MTU])
	d.MaxMTU, _ = u32(a[unix.IFLA_MAX_MTU])
	d.NumTxQueues, _ = u32(a[unix.IFLA_NUM_TX_QUEUES])
	d.NumRxQueues, _ = u32(a[unix.IFLA_NUM_RX_QUEUES])
	d.GSOMaxSize, _ = u32(a[unix.IFLA_GSO_MAX_SIZE])
	d.GSOMaxSegs, _ = u32(a[unix.IFLA_GSO_MAX_SEGS])
	d.TSOMaxSize, _ = u32(a[unix.IFLA_TSO_MAX_SIZE])
	d.TSOMaxSegs, _ = u32(a[unix.IFLA_TSO_MAX_SEGS])
	d.GROMaxSize, _ = u32(a[unix.IFLA_GRO_MAX_SIZE])
	d.GSOIPv4MaxSize, _ = u32(a[unix.IFLA_GSO_IPV4_MAX_SIZE])
	d.GROIPv4MaxSize, _ = u32(a[unix.IFLA_GRO_IPV4_MAX_SIZE])
	if v := a[iflaNetNSImmutable]; len(v) > 0 {
		d.NetNSImmutable = v[0] != 0
	}
	if v, ok := a[unix.IFLA_AF_SPEC]; ok {
		if v6, ok := attrs(v)[unix.AF_INET6]; ok {
			if g := attrs(v6)[unix.IFLA_INET6_ADDR_GEN_MODE]; len(g) > 0 {
				d.AddrGenMode, d.HasGenMode = g[0], true
			}
		}
	}
	d.ParentBus = cstr(a[unix.IFLA_PARENT_DEV_BUS_NAME])
	d.ParentDev = cstr(a[unix.IFLA_PARENT_DEV_NAME])
	l.HasDetails = true
	return l, true
}

// parseAddr reads a message RTM_NEWADDR.
func parseAddr(m netlinkMessage) (Addr, bool) {
	if m.typ != unix.RTM_NEWADDR || len(m.body) < unix.SizeofIfAddrmsg {
		return Addr{}, false
	}
	b := m.body
	ad := Addr{
		Family: int(b[0]),
		Prefix: int(b[1]),
		Flags:  uint32(b[2]),
		Scope:  b[3],
		Index:  int(binary.NativeEndian.Uint32(b[4:])),
	}
	a := attrs(b[unix.SizeofIfAddrmsg:])
	local, address := ipAddr(a[unix.IFA_LOCAL]), ipAddr(a[unix.IFA_ADDRESS])
	switch {
	case !local.IsValid():
		ad.Local = address
	case address.IsValid() && address != local:
		ad.Local, ad.Peer = local, address
	default:
		ad.Local = local
	}
	ad.Broadcast = ipAddr(a[unix.IFA_BROADCAST])
	ad.Anycast = ipAddr(a[unix.IFA_ANYCAST])
	ad.Label = cstr(a[unix.IFA_LABEL])
	if v, ok := u32(a[unix.IFA_FLAGS]); ok {
		ad.Flags = v
	}
	if v := a[unix.IFA_CACHEINFO]; len(v) >= 8 {
		ad.Preferred = binary.NativeEndian.Uint32(v[0:])
		ad.Valid = binary.NativeEndian.Uint32(v[4:])
	}
	ad.Metric, ad.HasMetric = u32(a[unix.IFA_RT_PRIORITY])
	if v := a[ifaProto]; len(v) > 0 {
		ad.Proto, ad.HasProto = v[0], true
	}
	return ad, true
}

// parseRoute reads a message RTM_NEWROUTE.
func parseRoute(m netlinkMessage) (Route, bool) {
	if m.typ != unix.RTM_NEWROUTE || len(m.body) < unix.SizeofRtMsg {
		return Route{}, false
	}
	b := m.body
	r := Route{
		Family:   int(b[0]),
		DstLen:   int(b[1]),
		SrcLen:   int(b[2]),
		TOS:      b[3],
		Table:    uint32(b[4]),
		Protocol: b[5],
		Scope:    b[6],
		Type:     b[7],
		Flags:    binary.NativeEndian.Uint32(b[8:]),
	}
	a := attrs(b[unix.SizeofRtMsg:])
	r.Dst = ipAddr(a[unix.RTA_DST])
	r.Src = ipAddr(a[unix.RTA_SRC])
	r.Gateway = ipAddr(a[unix.RTA_GATEWAY])
	r.PrefSrc = ipAddr(a[unix.RTA_PREFSRC])
	if v, ok := u32(a[unix.RTA_OIF]); ok {
		r.OutIndex = int(v)
	}
	if v, ok := u32(a[unix.RTA_TABLE]); ok {
		r.Table = v
	}
	r.Metric, r.HasMetric = u32(a[unix.RTA_PRIORITY])
	r.HasMetrics = true
	metrics := attrs(a[unix.RTA_METRICS])
	r.AdvMSS, _ = u32(metrics[unix.RTAX_ADVMSS])
	r.Window, _ = u32(metrics[unix.RTAX_WINDOW])
	r.RTT, _ = u32(metrics[unix.RTAX_RTT])
	if v := a[unix.RTA_PREF]; len(v) > 0 {
		r.Pref, r.HasPref = v[0], true
	}
	for v := a[unix.RTA_MULTIPATH]; len(v) >= 8; {
		// struct rtnexthop: len u16, flags u8, hops u8, ifindex i32.
		l := int(binary.NativeEndian.Uint16(v[0:]))
		if l < 8 || l > len(v) {
			break
		}
		nh := Nexthop{Flags: v[2], Weight: int(v[3]) + 1, OutIndex: int(int32(binary.NativeEndian.Uint32(v[4:])))}
		na := attrs(v[8:l])
		nh.Gateway = ipAddr(na[unix.RTA_GATEWAY])
		r.Nexthops = append(r.Nexthops, nh)
		v = v[min(align4(l), len(v)):]
	}
	return r, true
}

// parseNeighbor reads a message RTM_NEWNEIGH.
func parseNeighbor(m netlinkMessage) (Neighbor, bool) {
	if m.typ != unix.RTM_NEWNEIGH || len(m.body) < unix.SizeofNdMsg {
		return Neighbor{}, false
	}
	b := m.body
	n := Neighbor{
		Family: int(b[0]),
		Index:  int(int32(binary.NativeEndian.Uint32(b[4:]))),
		State:  binary.NativeEndian.Uint16(b[8:]),
		Flags:  b[10],
	}
	a := attrs(b[unix.SizeofNdMsg:])
	n.Dst = ipAddr(a[unix.NDA_DST])
	n.LLAddr = a[unix.NDA_LLADDR]
	if v := a[unix.NDA_CACHEINFO]; len(v) >= 16 {
		n.Confirmed = binary.NativeEndian.Uint32(v[0:])
		n.Used = binary.NativeEndian.Uint32(v[4:])
		n.Updated = binary.NativeEndian.Uint32(v[8:])
		n.RefCnt = binary.NativeEndian.Uint32(v[12:])
		n.HasCache = true
	}
	n.Probes, n.HasProbes = u32(a[unix.NDA_PROBES])
	return n, true
}

// parseRule reads a message RTM_NEWRULE.
func parseRule(m netlinkMessage) (Rule, bool) {
	if m.typ != unix.RTM_NEWRULE || len(m.body) < unix.SizeofRtMsg {
		return Rule{}, false
	}
	b := m.body
	r := Rule{
		Family: int(b[0]),
		DstLen: int(b[1]),
		SrcLen: int(b[2]),
		TOS:    b[3],
		Table:  uint32(b[4]),
		Action: b[7],
		Flags:  binary.NativeEndian.Uint32(b[8:]),
	}
	a := attrs(b[unix.SizeofRtMsg:])
	r.Dst = ipAddr(a[unix.FRA_DST])
	r.Src = ipAddr(a[unix.FRA_SRC])
	r.Priority, _ = u32(a[unix.FRA_PRIORITY])
	if v, ok := u32(a[unix.FRA_TABLE]); ok {
		r.Table = v
	}
	r.Mark, r.HasMark = u32(a[unix.FRA_FWMARK])
	r.Mask, r.HasMask = u32(a[unix.FRA_FWMASK])
	r.IIf = cstr(a[unix.FRA_IIFNAME])
	r.OIf = cstr(a[unix.FRA_OIFNAME])
	r.Goto, _ = u32(a[unix.FRA_GOTO])
	if v := a[unix.FRA_PROTOCOL]; len(v) > 0 {
		r.Protocol, r.HasProtocol = v[0], true
	}
	if v, ok := u32(a[unix.FRA_SUPPRESS_PREFIXLEN]); ok {
		r.SuppressPrefix, r.HasSuppress = int32(v), true
	}
	return r, true
}

// attr returns the attribute of the type t with the value v.
func attr(t uint16, v []byte) []byte {
	b := make([]byte, 4, align4(4+len(v)))
	binary.NativeEndian.PutUint16(b[0:], uint16(4+len(v)))
	binary.NativeEndian.PutUint16(b[2:], t)
	b = append(b, v...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// attrU32 returns the attribute of the type t with the number v.
func attrU32(t uint16, v uint32) []byte {
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], v)
	return attr(t, b[:])
}

// changeMessage returns the type, the flags and the body of the message of
// the change c.
func changeMessage(c NetChange) (typ, flags uint16, body []byte, err error) {
	switch c.Op {
	case NetSetLink:
		l := c.Link
		body = make([]byte, unix.SizeofIfInfomsg)
		binary.NativeEndian.PutUint32(body[4:], uint32(l.Index))
		if c.Set&SetUp != 0 {
			binary.NativeEndian.PutUint32(body[8:], l.Flags&unix.IFF_UP)
			binary.NativeEndian.PutUint32(body[12:], unix.IFF_UP)
		}
		if c.Set&SetMTU != 0 {
			body = append(body, attrU32(unix.IFLA_MTU, l.MTU)...)
		}
		if c.Set&SetTxQLen != 0 {
			body = append(body, attrU32(unix.IFLA_TXQLEN, l.TxQLen)...)
		}
		if c.Set&SetName != 0 {
			body = append(body, attr(unix.IFLA_IFNAME, append([]byte(l.Name), 0))...)
		}
		if c.Set&SetAddr != 0 {
			body = append(body, attr(unix.IFLA_ADDRESS, l.Addr)...)
		}
		return unix.RTM_NEWLINK, 0, body, nil
	case NetAddAddr, NetDelAddr:
		ad := c.Addr
		body = []byte{byte(ad.Family), byte(ad.Prefix), 0, ad.Scope, 0, 0, 0, 0}
		binary.NativeEndian.PutUint32(body[4:], uint32(ad.Index))
		body = append(body, attr(unix.IFA_LOCAL, ad.Local.AsSlice())...)
		peer := ad.Local
		if ad.Peer.IsValid() {
			peer = ad.Peer
		}
		body = append(body, attr(unix.IFA_ADDRESS, peer.AsSlice())...)
		if ad.Broadcast.IsValid() {
			body = append(body, attr(unix.IFA_BROADCAST, ad.Broadcast.AsSlice())...)
		}
		if ad.Label != "" {
			body = append(body, attr(unix.IFA_LABEL, append([]byte(ad.Label), 0))...)
		}
		if c.Op == NetDelAddr {
			return unix.RTM_DELADDR, 0, body, nil
		}
		return unix.RTM_NEWADDR, unix.NLM_F_CREATE | unix.NLM_F_EXCL, body, nil
	case NetAddRoute, NetDelRoute:
		r := c.Route
		table := r.Table
		if table == 0 {
			table = unix.RT_TABLE_MAIN
		}
		body = []byte{byte(r.Family), byte(r.DstLen), byte(r.SrcLen), r.TOS, byte(min(table, 255)), r.Protocol, r.Scope, r.Type, 0, 0, 0, 0}
		if r.Dst.IsValid() {
			body = append(body, attr(unix.RTA_DST, r.Dst.AsSlice())...)
		}
		if r.Gateway.IsValid() {
			body = append(body, attr(unix.RTA_GATEWAY, r.Gateway.AsSlice())...)
		}
		if r.OutIndex != 0 {
			body = append(body, attrU32(unix.RTA_OIF, uint32(r.OutIndex))...)
		}
		if r.PrefSrc.IsValid() {
			body = append(body, attr(unix.RTA_PREFSRC, r.PrefSrc.AsSlice())...)
		}
		if r.HasMetric {
			body = append(body, attrU32(unix.RTA_PRIORITY, r.Metric)...)
		}
		body = append(body, attrU32(unix.RTA_TABLE, table)...)
		if c.Op == NetDelRoute {
			return unix.RTM_DELROUTE, 0, body, nil
		}
		return unix.RTM_NEWROUTE, unix.NLM_F_CREATE | unix.NLM_F_EXCL, body, nil
	case NetAddNeighbor, NetDelNeighbor:
		n := c.Neighbor
		body = make([]byte, unix.SizeofNdMsg)
		body[0] = byte(n.Family)
		binary.NativeEndian.PutUint32(body[4:], uint32(n.Index))
		binary.NativeEndian.PutUint16(body[8:], n.State)
		body[10] = n.Flags
		body = append(body, attr(unix.NDA_DST, n.Dst.AsSlice())...)
		if len(n.LLAddr) > 0 {
			body = append(body, attr(unix.NDA_LLADDR, n.LLAddr)...)
		}
		if c.Op == NetDelNeighbor {
			return unix.RTM_DELNEIGH, 0, body, nil
		}
		return unix.RTM_NEWNEIGH, unix.NLM_F_CREATE | unix.NLM_F_EXCL, body, nil
	case NetAddRule, NetDelRule:
		r := c.Rule
		body = []byte{byte(r.Family), byte(r.DstLen), byte(r.SrcLen), r.TOS, byte(min(r.Table, 255)), 0, 0, r.Action, 0, 0, 0, 0}
		if r.Src.IsValid() && r.SrcLen > 0 {
			body = append(body, attr(unix.FRA_SRC, r.Src.AsSlice())...)
		}
		if r.Dst.IsValid() && r.DstLen > 0 {
			body = append(body, attr(unix.FRA_DST, r.Dst.AsSlice())...)
		}
		if r.Priority != 0 {
			body = append(body, attrU32(unix.FRA_PRIORITY, r.Priority)...)
		}
		if r.Table != 0 {
			body = append(body, attrU32(unix.FRA_TABLE, r.Table)...)
		}
		if r.HasMark {
			body = append(body, attrU32(unix.FRA_FWMARK, r.Mark)...)
		}
		if r.HasMask {
			body = append(body, attrU32(unix.FRA_FWMASK, r.Mask)...)
		}
		if r.IIf != "" {
			body = append(body, attr(unix.FRA_IIFNAME, append([]byte(r.IIf), 0))...)
		}
		if r.OIf != "" {
			body = append(body, attr(unix.FRA_OIFNAME, append([]byte(r.OIf), 0))...)
		}
		if c.Op == NetDelRule {
			return unix.RTM_DELRULE, 0, body, nil
		}
		return unix.RTM_NEWRULE, unix.NLM_F_CREATE | unix.NLM_F_EXCL, body, nil
	}
	return 0, 0, nil, errors.New("netlink: unknown change")
}
