package ip

import (
	"net/netip"
	"strconv"
)

// This file writes the attributes of vxlan and geneve for ip -d. The
// numbers of the attributes come from the header linux/if_link.h of the
// kernel. The layout follows ip of iproute2 7.3.0.

// The attributes IFLA_VXLAN_* of a vxlan.
const (
	iflaVXLANID           = 1
	iflaVXLANGroup        = 2
	iflaVXLANLink         = 3
	iflaVXLANLocal        = 4
	iflaVXLANTTL          = 5
	iflaVXLANTOS          = 6
	iflaVXLANLearning     = 7
	iflaVXLANAgeing       = 8
	iflaVXLANLimit        = 9
	iflaVXLANPortRange    = 10
	iflaVXLANProxy        = 11
	iflaVXLANRSC          = 12
	iflaVXLANL2Miss       = 13
	iflaVXLANL3Miss       = 14
	iflaVXLANPort         = 15
	iflaVXLANGroup6       = 16
	iflaVXLANLocal6       = 17
	iflaVXLANUDPCsum      = 18
	iflaVXLANZeroCsum6Tx  = 19
	iflaVXLANZeroCsum6Rx  = 20
	iflaVXLANRemcsumTx    = 21
	iflaVXLANRemcsumRx    = 22
	iflaVXLANGBP          = 23
	iflaVXLANMetadata     = 25
	iflaVXLANLabel        = 26
	iflaVXLANGPE          = 27
	iflaVXLANTTLInherit   = 28
	iflaVXLANDF           = 29
	iflaVXLANVNIFilter    = 30
	iflaVXLANLocalBypass  = 31
	iflaVXLANReservedBits = 33
)

// The attributes IFLA_GENEVE_* of a geneve.
const (
	iflaGeneveID           = 1
	iflaGeneveRemote       = 2
	iflaGeneveTTL          = 3
	iflaGeneveTOS          = 4
	iflaGenevePort         = 5
	iflaGeneveMetadata     = 6
	iflaGeneveRemote6      = 7
	iflaGeneveUDPCsum      = 8
	iflaGeneveZeroCsum6Tx  = 9
	iflaGeneveZeroCsum6Rx  = 10
	iflaGeneveLabel        = 11
	iflaGeneveTTLInherit   = 12
	iflaGeneveDF           = 13
	iflaGeneveInnerInherit = 14
)

// udpTTL writes the time to live of a vxlan or a geneve: inherit, auto for
// 0, or the number.
func udpTTL(o *out, ttl, inherit []byte) {
	if v, ok := nlU8(inherit); ok && v != 0 {
		o.text("ttl inherit ")
		return
	}
	t, ok := nlU8(ttl)
	if !ok {
		return
	}
	s := "auto"
	if t != 0 {
		s = strconv.Itoa(int(t))
	}
	o.either("ttl", uint64(t), "ttl "+s+" ")
}

// udpDF writes the mode of the flag DF of a vxlan or a geneve. The text
// leaves out the mode unset.
func udpDF(o *out, v []byte) {
	d, ok := nlU8(v)
	if !ok {
		return
	}
	s := "unknown"
	switch d {
	case 0:
		o.either("df", "unset", "")
		return
	case 1:
		s = "set"
	case 2:
		s = "inherit"
	}
	o.str("df", "df %s ", s)
}

// udpLabel writes the flow label of a vxlan or a geneve, when it has one.
func udpLabel(o *out, v []byte) {
	if l, ok := nlBE32(v); ok && l != 0 {
		o.str("label", "flowlabel %s ", hexStr(uint64(l)))
	}
}

// udpBool writes a flag of a vxlan or a geneve: a bool in the JSON, and
// the text on or off in the text.
func udpBool(o *out, key string, v []byte, on, off string) {
	b, ok := nlU8(v)
	if !ok {
		return
	}
	o.either(key, b != 0, pick(b != 0, on, off))
}

// udpAddr writes an address of a vxlan: key4 or key6 in the JSON, and name
// in the text.
func udpAddr(o *out, name, key string, v []byte) {
	a, ok := netip.AddrFromSlice(v)
	if !ok || a.IsUnspecified() {
		return
	}
	if a.Is6() {
		key += "6"
	}
	o.either(key, a.String(), name+" "+a.String()+" ")
}

// printVXLAN writes the attributes of a vxlan.
func (c *cmd) printVXLAN(o *out, a map[uint16][]byte) {
	if v, ok := nlU32(a[iflaVXLANID]); ok {
		o.uint("id", "id %d ", uint64(v))
	}
	for _, t := range []uint16{iflaVXLANGroup, iflaVXLANGroup6} {
		v, ok := netip.AddrFromSlice(a[t])
		if !ok || v.IsUnspecified() {
			continue
		}
		key := "remote"
		if v.IsMulticast() {
			key = "group"
		}
		udpAddr(o, key, key, a[t])
	}
	udpAddr(o, "local", "local", a[iflaVXLANLocal])
	udpAddr(o, "local", "local", a[iflaVXLANLocal6])
	c.tunDev(o, a[iflaVXLANLink])
	if v := a[iflaVXLANPortRange]; len(v) >= 4 {
		lo, _ := nlBE16(v)
		hi, _ := nlBE16(v[2:])
		o.open("port_range", false)
		o.uint("low", "srcport %d ", uint64(lo))
		o.uint("high", "%d ", uint64(hi))
		o.close()
	}
	if v, ok := nlBE16(a[iflaVXLANPort]); ok {
		o.uint("port", "dstport %d ", uint64(v))
	}
	tunTOS(o, a[iflaVXLANTOS])
	udpTTL(o, a[iflaVXLANTTL], a[iflaVXLANTTLInherit])
	udpDF(o, a[iflaVXLANDF])
	udpLabel(o, a[iflaVXLANLabel])
	if v, ok := nlU32(a[iflaVXLANAgeing]); ok {
		o.uint("ageing", "ageing %d ", uint64(v))
	}
	if v, ok := nlU32(a[iflaVXLANLimit]); ok && v != 0 {
		o.uint("limit", "maxaddr %d ", uint64(v))
	}
	if v := a[iflaVXLANReservedBits]; len(v) >= 8 {
		var n uint64
		for _, b := range v[:8] {
			n = n<<8 | uint64(b)
		}
		o.str("reserved_bits", "reserved_bits %s ", hexStr(n))
	}
	if _, ok := a[iflaVXLANGBP]; ok {
		o.nullf("gbp", "gbp ")
	}
	if _, ok := a[iflaVXLANGPE]; ok {
		o.nullf("gpe", "gpe ")
	}
	udpBool(o, "external", a[iflaVXLANMetadata], "external ", "")
	udpBool(o, "vnifilter", a[iflaVXLANVNIFilter], "vnifilter ", "")
	udpBool(o, "learning", a[iflaVXLANLearning], "", "nolearning ")
	udpBool(o, "proxy", a[iflaVXLANProxy], "proxy ", "")
	udpBool(o, "rsc", a[iflaVXLANRSC], "rsc ", "")
	udpBool(o, "l2miss", a[iflaVXLANL2Miss], "l2miss ", "")
	udpBool(o, "l3miss", a[iflaVXLANL3Miss], "l3miss ", "")
	udpBool(o, "udp_csum", a[iflaVXLANUDPCsum], "", "noudp_csum ")
	udpBool(o, "udp_zero_csum6_tx", a[iflaVXLANZeroCsum6Tx], "udp_zero_csum6_tx ", "")
	udpBool(o, "udp_zero_csum6_rx", a[iflaVXLANZeroCsum6Rx], "udp_zero_csum6_rx ", "")
	udpBool(o, "remcsum_tx", a[iflaVXLANRemcsumTx], "remcsum_tx ", "")
	udpBool(o, "remcsum_rx", a[iflaVXLANRemcsumRx], "remcsum_rx ", "")
	udpBool(o, "localbypass", a[iflaVXLANLocalBypass], "", "nolocalbypass ")
}

// printGeneve writes the attributes of a geneve.
func (c *cmd) printGeneve(o *out, a map[uint16][]byte) {
	if _, ok := a[iflaGeneveMetadata]; ok {
		o.flag("external", "external ")
	}
	if v, ok := nlU32(a[iflaGeneveID]); ok {
		o.uint("id", "id %d ", uint64(v))
	}
	udpAddr(o, "remote", "remote", a[iflaGeneveRemote])
	udpAddr(o, "remote", "remote", a[iflaGeneveRemote6])
	udpTTL(o, a[iflaGeneveTTL], a[iflaGeneveTTLInherit])
	tunTOS(o, a[iflaGeneveTOS])
	udpDF(o, a[iflaGeneveDF])
	udpLabel(o, a[iflaGeneveLabel])
	if v, ok := nlBE16(a[iflaGenevePort]); ok {
		o.uint("port", "dstport %d ", uint64(v))
	}
	udpBool(o, "udp_csum", a[iflaGeneveUDPCsum], "udpcsum ", "noudpcsum ")
	udpBool(o, "udp_zero_csum6_tx", a[iflaGeneveZeroCsum6Tx], "udp6zerocsumtx ", "noudp6zerocsumtx ")
	udpBool(o, "udp_zero_csum6_rx", a[iflaGeneveZeroCsum6Rx], "udp6zerocsumrx ", "noudp6zerocsumrx ")
	if _, ok := a[iflaGeneveInnerInherit]; ok {
		o.flag("inner_proto_inherit", "innerprotoinherit ")
	}
}
