package ip

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strconv"
)

// This file writes the attributes of the tunnels for ip -d: gre, gretap,
// erspan, ip6gre, ip6gretap, ip6erspan, ipip, sit and ip6tnl. The numbers
// of the attributes come from the header linux/if_tunnel.h of the kernel.
// The layout of the text and of the JSON follows ip of iproute2 7.3.0, as
// it writes links that the tests made in a namespace of their own.

// The attributes IFLA_GRE_* of gre, gretap, erspan and their IPv6 kinds.
const (
	iflaGRELink        = 1
	iflaGREIFlags      = 2
	iflaGREOFlags      = 3
	iflaGREIKey        = 4
	iflaGREOKey        = 5
	iflaGRELocal       = 6
	iflaGRERemote      = 7
	iflaGRETTL         = 8
	iflaGRETOS         = 9
	iflaGREPMTUDisc    = 10
	iflaGREEncapLimit  = 11
	iflaGREFlowInfo    = 12
	iflaGREFlags       = 13
	iflaGREMetadata    = 18
	iflaGREIgnoreDF    = 19
	iflaGREFwmark      = 20
	iflaGREERSPANIndex = 21
	iflaGREERSPANVer   = 22
	iflaGREERSPANDir   = 23
	iflaGREERSPANHwid  = 24
)

// The flags of the header of GRE in IFLA_GRE_IFLAGS and IFLA_GRE_OFLAGS,
// which are in the order of the network.
const (
	greCsum = 0x8000
	greKey  = 0x2000
	greSeq  = 0x1000
)

// The attributes IFLA_IPTUN_* of ipip, sit and ip6tnl.
const (
	iflaIPTunLink           = 1
	iflaIPTunLocal          = 2
	iflaIPTunRemote         = 3
	iflaIPTunTTL            = 4
	iflaIPTunTOS            = 5
	iflaIPTunEncapLimit     = 6
	iflaIPTunFlowInfo       = 7
	iflaIPTunFlags          = 8
	iflaIPTunProto          = 9
	iflaIPTunPMTUDisc       = 10
	iflaIPTun6RDPrefix      = 11
	iflaIPTun6RDRelayPrefix = 12
	iflaIPTun6RDPrefixLen   = 13
	iflaIPTun6RDRelayLen    = 14
	iflaIPTunMetadata       = 19
	iflaIPTunFwmark         = 20
)

// The flags IP6_TNL_F_* of a tunnel over IPv6.
const (
	ip6IgnEncapLimit  = 0x01
	ip6OrigTClass     = 0x02
	ip6OrigFlowLabel  = 0x04
	ip6RcvDSCPCopy    = 0x10
	ip6OrigFwmark     = 0x20
	ip6AllowLocalRmt  = 0x40
	sitISATAP         = 0x01
	ip6FlowLabelMask  = 0x000fffff
	ip6TClassMask     = 0x0ff00000
	ip6TClassShift    = 20
	tunnelTOSInherits = 1
)

// tunAddr returns the address of a tunnel in v, or "any" for none.
func tunAddr(v []byte) string {
	a, ok := netip.AddrFromSlice(v)
	if !ok || a.IsUnspecified() {
		return "any"
	}
	return a.String()
}

// nlBE16 and nlBE32 return a number in the order of the network.
func nlBE16(v []byte) (uint16, bool) {
	if len(v) < 2 {
		return 0, false
	}
	return binary.BigEndian.Uint16(v), true
}

func nlBE32(v []byte) (uint32, bool) {
	if len(v) < 4 {
		return 0, false
	}
	return binary.BigEndian.Uint32(v), true
}

// hexStr returns v as 0x and its hex digits.
func hexStr(v uint64) string {
	return "0x" + strconv.FormatUint(v, 16)
}

// pick returns yes when b is true, and no when not.
func pick(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// tunDev writes the link that a tunnel sends through: dev and its name.
func (c *cmd) tunDev(o *out, v []byte) {
	if n, ok := nlU32(v); ok && n != 0 {
		o.str("link", "dev %s ", c.linkName(int(n)))
	}
}

// tunTTL writes the time to live of a tunnel. A tunnel of IPv6 names it
// hoplimit in the text.
func tunTTL(o *out, name string, v []byte) {
	t, ok := nlU8(v)
	if !ok {
		return
	}
	s := strconv.Itoa(int(t))
	if t == 0 {
		s = "inherit"
	}
	o.either("ttl", uint64(t), name+" "+s+" ")
}

// tunTOS writes the type of service of a tunnel, when it has one. The value
// 1 inherits it from the inner packet.
func tunTOS(o *out, v []byte) {
	t, ok := nlU8(v)
	if !ok || t == 0 {
		return
	}
	s := hexStr(uint64(t))
	if t == tunnelTOSInherits {
		o.either("tos", s, "tos inherit ")
		return
	}
	o.either("tos", s, "tos "+s+" ")
}

// tunFwmark writes the mark of the packets of a tunnel, when it has one.
func tunFwmark(o *out, v []byte) {
	if m, ok := nlU32(v); ok && m != 0 {
		o.str("fwmark", "fwmark %s ", hexStr(uint64(m)))
	}
}

// printGRE writes the attributes of gre, gretap and erspan, and of their
// kinds over IPv6 when v6 is true.
func (c *cmd) printGRE(o *out, a map[uint16][]byte, v6 bool) {
	if _, ok := a[iflaGREMetadata]; ok {
		o.flag("external", "external ")
	}
	o.str("remote", "remote %s ", tunAddr(a[iflaGRERemote]))
	o.str("local", "local %s ", tunAddr(a[iflaGRELocal]))
	c.tunDev(o, a[iflaGRELink])
	flags, _ := nlU32(a[iflaGREFlags])
	if v6 {
		tunTTL(o, "hoplimit", a[iflaGRETTL])
		c.printIP6Flags(o, flags, a[iflaGREEncapLimit], a[iflaGREFlowInfo])
	} else {
		tunTTL(o, "ttl", a[iflaGRETTL])
		tunTOS(o, a[iflaGRETOS])
		if p, ok := nlU8(a[iflaGREPMTUDisc]); ok {
			o.either("pmtudisc", p != 0, pick(p != 0, "", "nopmtudisc "))
		}
		if d, ok := nlU8(a[iflaGREIgnoreDF]); ok && d != 0 {
			o.flag("ignore_df", "ignore-df ")
		}
	}
	iflags, _ := nlBE16(a[iflaGREIFlags])
	oflags, _ := nlBE16(a[iflaGREOFlags])
	if iflags&greKey != 0 {
		o.str("ikey", "ikey %s ", tunAddr4(a[iflaGREIKey]))
	}
	if oflags&greKey != 0 {
		o.str("okey", "okey %s ", tunAddr4(a[iflaGREOKey]))
	}
	for _, f := range []struct {
		flags uint16
		bit   uint16
		name  string
	}{{iflags, greSeq, "iseq"}, {oflags, greSeq, "oseq"}, {iflags, greCsum, "icsum"}, {oflags, greCsum, "ocsum"}} {
		if f.flags&f.bit != 0 {
			o.flag(f.name, f.name+" ")
		}
	}
	if v6 && flags&ip6OrigFwmark != 0 {
		o.flag("ip6_tnl_f_use_orig_fwmark", "fwmark inherit ")
	} else {
		tunFwmark(o, a[iflaGREFwmark])
	}
	if v, ok := nlU32(a[iflaGREERSPANIndex]); ok {
		o.uint("erspan_index", "erspan_index %d ", uint64(v))
	}
	if v, ok := nlU8(a[iflaGREERSPANVer]); ok {
		o.uint("erspan_ver", "erspan_ver %d ", uint64(v))
	}
	if v, ok := nlU8(a[iflaGREERSPANDir]); ok {
		s := "ingress"
		if v != 0 {
			s = "egress"
		}
		o.str("erspan_dir", "erspan_dir %s ", s)
	}
	if v, ok := nlU16(a[iflaGREERSPANHwid]); ok {
		o.str("erspan_hwid", "erspan_hwid %s ", hexStr(uint64(v)))
	}
}

// tunAddr4 returns the four bytes of v as an address of IPv4, as ip writes
// the key of a GRE tunnel.
func tunAddr4(v []byte) string {
	if len(v) < 4 {
		return "0.0.0.0"
	}
	return netip.AddrFrom4([4]byte(v[:4])).String()
}

// printIP6Flags writes the limit of encapsulation, the traffic class, the
// flow label, and the flags of a tunnel over IPv6, which come after its
// hop limit. It does not write the flag that inherits the mark.
func (c *cmd) printIP6Flags(o *out, flags uint32, limit, flowinfo []byte) {
	if flags&ip6IgnEncapLimit != 0 {
		o.flag("ip6_tnl_f_ign_encap_limit", "encaplimit none ")
	} else if v, ok := nlU8(limit); ok {
		o.uint("encap_limit", "encaplimit %d ", uint64(v))
	}
	info, _ := nlBE32(flowinfo)
	if flags&ip6OrigTClass != 0 {
		o.flag("ip6_tnl_f_use_orig_tclass", "tclass inherit ")
	} else {
		o.str("tclass", "tclass %s ", fmt.Sprintf("0x%02x", (info&ip6TClassMask)>>ip6TClassShift))
	}
	if flags&ip6OrigFlowLabel != 0 {
		o.flag("ip6_tnl_f_use_orig_flowlabel", "flowlabel inherit ")
	} else {
		o.str("flowlabel", "flowlabel %s ", fmt.Sprintf("0x%05x", info&ip6FlowLabelMask))
	}
	if flags&ip6RcvDSCPCopy != 0 {
		o.flag("ip6_tnl_f_rcv_dscp_copy", "dscp inherit ")
	}
	if flags&ip6AllowLocalRmt != 0 {
		o.flag("ip6_tnl_f_allow_local_remote", "allow-localremote ")
	}
}

// printIPTun writes the attributes of ipip and sit.
func (c *cmd) printIPTun(o *out, a map[uint16][]byte, sit bool) {
	if _, ok := a[iflaIPTunMetadata]; ok {
		o.flag("external", "external ")
	}
	if p, ok := nlU8(a[iflaIPTunProto]); ok {
		s := "unknown"
		switch p {
		case 0:
			s = "any"
		case 4:
			s = "ipip"
		case 41:
			s = "ip6ip"
		case 137:
			s = "mplsip"
		}
		o.str("proto", "%s ", s)
	}
	o.str("remote", "remote %s ", tunAddr(a[iflaIPTunRemote]))
	o.str("local", "local %s ", tunAddr(a[iflaIPTunLocal]))
	c.tunDev(o, a[iflaIPTunLink])
	tunTTL(o, "ttl", a[iflaIPTunTTL])
	tunTOS(o, a[iflaIPTunTOS])
	if p, ok := nlU8(a[iflaIPTunPMTUDisc]); ok {
		o.either("pmtudisc", p != 0, pick(p != 0, "pmtudisc ", "nopmtudisc "))
	}
	if sit {
		if f, ok := nlU16(a[iflaIPTunFlags]); ok && f&sitISATAP != 0 {
			o.flag("isatap", "isatap ")
		}
		if n, ok := nlU16(a[iflaIPTun6RDPrefixLen]); ok && n != 0 {
			p := tunAddr(a[iflaIPTun6RDPrefix])
			if p == "any" {
				p = "::"
			}
			o.either("prefix", p, "")
			o.uint("prefixlen", "", uint64(n))
			o.textf("6rd-prefix %s/%d ", p, n)
			if r, ok := nlU16(a[iflaIPTun6RDRelayLen]); ok && r != 0 {
				q := tunAddr4(a[iflaIPTun6RDRelayPrefix])
				o.either("relay_prefix", q, "")
				o.uint("relay_prefixlen", "", uint64(r))
				o.textf("6rd-relay_prefix %s/%d ", q, r)
			}
		}
	}
	tunFwmark(o, a[iflaIPTunFwmark])
}

// printIP6Tnl writes the attributes of ip6tnl.
func (c *cmd) printIP6Tnl(o *out, a map[uint16][]byte) {
	if _, ok := a[iflaIPTunMetadata]; ok {
		o.flag("external", "external ")
	}
	if p, ok := nlU8(a[iflaIPTunProto]); ok {
		s := "unknown"
		switch p {
		case 0:
			s = "any"
		case 4:
			s = "ipip6"
		case 41:
			s = "ip6ip6"
		}
		o.str("proto", "%s ", s)
	}
	o.str("remote", "remote %s ", tunAddr(a[iflaIPTunRemote]))
	o.str("local", "local %s ", tunAddr(a[iflaIPTunLocal]))
	c.tunDev(o, a[iflaIPTunLink])
	tunTTL(o, "hoplimit", a[iflaIPTunTTL])
	flags, _ := nlU32(a[iflaIPTunFlags])
	c.printIP6Flags(o, flags, a[iflaIPTunEncapLimit], a[iflaIPTunFlowInfo])
	if flags&ip6OrigFwmark != 0 {
		o.flag("ip6_tnl_f_use_orig_fwmark", "fwmark inherit ")
	} else {
		tunFwmark(o, a[iflaIPTunFwmark])
	}
}
