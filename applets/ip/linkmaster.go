package ip

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"

	"github.com/xo/hail/applet"
)

// This file writes the attributes of bridge, bond, ipvlan and ipvtap for
// ip -d. The numbers of the attributes come from the header
// linux/if_link.h of the kernel. The layout follows ip of iproute2 7.3.0.

// The attributes IFLA_BR_* of a bridge.
const (
	iflaBRForwardDelay       = 1
	iflaBRHelloTime          = 2
	iflaBRMaxAge             = 3
	iflaBRAgeingTime         = 4
	iflaBRSTPState           = 5
	iflaBRPriority           = 6
	iflaBRVLANFiltering      = 7
	iflaBRVLANProtocol       = 8
	iflaBRGroupFwdMask       = 9
	iflaBRRootID             = 10
	iflaBRBridgeID           = 11
	iflaBRRootPort           = 12
	iflaBRRootPathCost       = 13
	iflaBRTopologyChange     = 14
	iflaBRTopologyChangeDet  = 15
	iflaBRHelloTimer         = 16
	iflaBRTCNTimer           = 17
	iflaBRTopologyChangeTmr  = 18
	iflaBRGCTimer            = 19
	iflaBRGroupAddr          = 20
	iflaBRMcastRouter        = 22
	iflaBRMcastSnooping      = 23
	iflaBRMcastQueryUseIfadr = 24
	iflaBRMcastQuerier       = 25
	iflaBRMcastHashElast     = 26
	iflaBRMcastHashMax       = 27
	iflaBRMcastLastMemberCnt = 28
	iflaBRMcastStartupQCnt   = 29
	iflaBRMcastLastMemberInt = 30
	iflaBRMcastMemberInt     = 31
	iflaBRMcastQuerierInt    = 32
	iflaBRMcastQueryInt      = 33
	iflaBRMcastQueryRespInt  = 34
	iflaBRMcastStartupQInt   = 35
	iflaBRNFCallIPTables     = 36
	iflaBRNFCallIP6Tables    = 37
	iflaBRNFCallARPTables    = 38
	iflaBRVLANDefaultPVID    = 39
	iflaBRVLANStatsEnabled   = 41
	iflaBRMcastStatsEnabled  = 42
	iflaBRMcastIGMPVersion   = 43
	iflaBRMcastMLDVersion    = 44
	iflaBRVLANStatsPerPort   = 45
	iflaBRMultiBoolopt       = 46
	iflaBRFDBNLearned        = 48
	iflaBRFDBMaxLearned      = 49
)

// brBoolopts names the bits BR_BOOLOPT_* of IFLA_BR_MULTI_BOOLOPT, in the
// order of the bits.
var brBoolopts = []string{
	"no_linklocal_learn", "mcast_vlan_snooping", "mst_enabled",
	"mdb_offload_fail_notification", "fdb_local_vlan_0",
}

// brUint writes a number of a bridge, of 8, 16, 32 or 64 bits, under the
// same name in the text and in the JSON, or under key in the JSON when key
// is not empty.
func brUint(o *out, name, key string, v []byte) {
	var n uint64
	switch len(v) {
	case 1:
		n = uint64(v[0])
	case 2:
		n = uint64(binary.NativeEndian.Uint16(v))
	case 4:
		n = uint64(binary.NativeEndian.Uint32(v))
	case 8:
		n = binary.NativeEndian.Uint64(v)
	default:
		return
	}
	if key == "" {
		key = name
	}
	o.uint(key, name+" %d ", n)
}

// brID returns the identifier of a bridge, struct ifla_bridge_id: the
// priority in hex, a dot, and the address with a byte in hex each.
func brID(v []byte) string {
	if len(v) < 8 {
		return ""
	}
	return fmt.Sprintf("%02x%02x.%x:%x:%x:%x:%x:%x", v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7])
}

// brTimer writes a timer of a bridge, which the kernel gives in hundredths
// of a second.
func brTimer(o *out, name string, v []byte) {
	if len(v) < 8 {
		return
	}
	t := binary.NativeEndian.Uint64(v)
	s := fmt.Sprintf("%d.%02d", t/100, t%100)
	o.either(name, rawJSON(s), fmt.Sprintf("%s %7s ", name, s))
}

// printBridge writes the attributes of a bridge.
func (c *cmd) printBridge(o *out, a map[uint16][]byte) {
	for _, n := range []struct {
		typ  uint16
		name string
	}{
		{iflaBRForwardDelay, "forward_delay"}, {iflaBRHelloTime, "hello_time"}, {iflaBRMaxAge, "max_age"},
		{iflaBRAgeingTime, "ageing_time"}, {iflaBRSTPState, "stp_state"}, {iflaBRPriority, "priority"},
		{iflaBRVLANFiltering, "vlan_filtering"},
	} {
		brUint(o, n.name, "", a[n.typ])
	}
	if p, ok := nlBE16(a[iflaBRVLANProtocol]); ok {
		o.str("vlan_protocol", "vlan_protocol %s ", vlanProto(p))
	}
	if v, ok := a[iflaBRBridgeID]; ok {
		o.str("bridge_id", "bridge_id %s ", brID(v))
	}
	if v, ok := a[iflaBRRootID]; ok {
		o.str("root_id", "designated_root %s ", brID(v))
	}
	for _, n := range []struct {
		typ  uint16
		name string
	}{
		{iflaBRRootPort, "root_port"}, {iflaBRRootPathCost, "root_path_cost"},
		{iflaBRTopologyChange, "topology_change"}, {iflaBRTopologyChangeDet, "topology_change_detected"},
	} {
		brUint(o, n.name, "", a[n.typ])
	}
	brTimer(o, "hello_timer", a[iflaBRHelloTimer])
	brTimer(o, "tcn_timer", a[iflaBRTCNTimer])
	brTimer(o, "topology_change_timer", a[iflaBRTopologyChangeTmr])
	brTimer(o, "gc_timer", a[iflaBRGCTimer])
	for _, n := range []struct {
		typ  uint16
		name string
	}{
		{iflaBRFDBNLearned, "fdb_n_learned"}, {iflaBRFDBMaxLearned, "fdb_max_learned"},
		{iflaBRVLANDefaultPVID, "vlan_default_pvid"}, {iflaBRVLANStatsEnabled, "vlan_stats_enabled"},
		{iflaBRVLANStatsPerPort, "vlan_stats_per_port"},
	} {
		brUint(o, n.name, "", a[n.typ])
	}
	if m, ok := nlU16(a[iflaBRGroupFwdMask]); ok {
		s := "0"
		if m != 0 {
			s = hexStr(uint64(m))
		}
		o.str("group_fwd_mask", "group_fwd_mask %s ", s)
	}
	if v := a[iflaBRGroupAddr]; len(v) >= 6 {
		o.str("group_addr", "group_address %s ", hwAddr(v[:6]))
	}
	brUint(o, "mcast_snooping", "", a[iflaBRMcastSnooping])
	if v := a[iflaBRMultiBoolopt]; len(v) >= 8 {
		val := binary.NativeEndian.Uint32(v)
		mask := binary.NativeEndian.Uint32(v[4:])
		for i, name := range brBoolopts {
			if mask&(1<<i) != 0 {
				o.uint(name, name+" %d ", uint64(val>>i&1))
			}
		}
	}
	for _, n := range []struct {
		typ       uint16
		name, key string
	}{
		{iflaBRMcastRouter, "mcast_router", ""}, {iflaBRMcastQueryUseIfadr, "mcast_query_use_ifaddr", ""},
		{iflaBRMcastQuerier, "mcast_querier", ""}, {iflaBRMcastHashElast, "mcast_hash_elasticity", ""},
		{iflaBRMcastHashMax, "mcast_hash_max", ""},
		{iflaBRMcastLastMemberCnt, "mcast_last_member_count", "mcast_last_member_cnt"},
		{iflaBRMcastStartupQCnt, "mcast_startup_query_count", "mcast_startup_query_cnt"},
		{iflaBRMcastLastMemberInt, "mcast_last_member_interval", "mcast_last_member_intvl"},
		{iflaBRMcastMemberInt, "mcast_membership_interval", "mcast_membership_intvl"},
		{iflaBRMcastQuerierInt, "mcast_querier_interval", "mcast_querier_intvl"},
		{iflaBRMcastQueryInt, "mcast_query_interval", "mcast_query_intvl"},
		{iflaBRMcastQueryRespInt, "mcast_query_response_interval", "mcast_query_response_intvl"},
		{iflaBRMcastStartupQInt, "mcast_startup_query_interval", "mcast_startup_query_intvl"},
		{iflaBRMcastStatsEnabled, "mcast_stats_enabled", ""},
		{iflaBRMcastIGMPVersion, "mcast_igmp_version", ""}, {iflaBRMcastMLDVersion, "mcast_mld_version", ""},
		{iflaBRNFCallIPTables, "nf_call_iptables", ""}, {iflaBRNFCallIP6Tables, "nf_call_ip6tables", ""},
		{iflaBRNFCallARPTables, "nf_call_arptables", ""},
	} {
		brUint(o, n.name, n.key, a[n.typ])
	}
}

// vlanProto returns the name of the protocol of a vlan, in the order of
// the host.
func vlanProto(p uint16) string {
	switch p {
	case 0x8100:
		return "802.1Q"
	case 0x88a8:
		return "802.1ad"
	}
	return fmt.Sprintf("[%d]", p)
}

// The attributes IFLA_BOND_* of a bond.
const (
	iflaBondMode            = 1
	iflaBondActiveSlave     = 2
	iflaBondMIIMon          = 3
	iflaBondUpDelay         = 4
	iflaBondDownDelay       = 5
	iflaBondUseCarrier      = 6
	iflaBondARPInterval     = 7
	iflaBondARPIPTarget     = 8
	iflaBondARPValidate     = 9
	iflaBondARPAllTargets   = 10
	iflaBondPrimary         = 11
	iflaBondPrimaryReselect = 12
	iflaBondFailOverMAC     = 13
	iflaBondXmitHashPolicy  = 14
	iflaBondResendIGMP      = 15
	iflaBondNumPeerNotif    = 16
	iflaBondAllSlavesActive = 17
	iflaBondMinLinks        = 18
	iflaBondLPInterval      = 19
	iflaBondPacketsPerSlave = 20
	iflaBondADLACPRate      = 21
	iflaBondADSelect        = 22
	iflaBondADInfo          = 23
	iflaBondTLBDynamicLB    = 27
	iflaBondPeerNotifDelay  = 28
	iflaBondADLACPActive    = 29
	iflaBondMissedMax       = 30
	iflaBondNSIP6Target     = 31
	iflaBondCoupledControl  = 32
	iflaBondBroadcastNeigh  = 33
	iflaBondLACPStrict      = 34
)

// The names of the values of the enumerations of a bond.
var (
	bondModes        = []string{"balance-rr", "active-backup", "balance-xor", "broadcast", "802.3ad", "balance-tlb", "balance-alb"}
	bondARPValidate  = []string{"none", "active", "backup", "all", "filter", "filter_active", "filter_backup"}
	bondAllTargets   = []string{"any", "all"}
	bondReselect     = []string{"always", "better", "failure"}
	bondFailOverMAC  = []string{"none", "active", "follow"}
	bondXmitHash     = []string{"layer2", "layer3+4", "layer2+3", "encap2+3", "encap3+4", "vlan+srcmac"}
	bondLACPRate     = []string{"slow", "fast"}
	bondADSelect     = []string{"stable", "bandwidth", "count"}
	bondLACPActive   = []string{"off", "on"}
	bondOnOffStrings = []string{"off", "on"}
)

// nlNum returns the number in v, of 8, 16 or 32 bits.
func nlNum(v []byte) (uint32, bool) {
	switch {
	case len(v) >= 4:
		return binary.NativeEndian.Uint32(v), true
	case len(v) == 2:
		return uint32(binary.NativeEndian.Uint16(v)), true
	case len(v) == 1:
		return uint32(v[0]), true
	}
	return 0, false
}

// enumName returns the name of the value v in names, or its number.
func enumName(names []string, v uint32) string {
	if int(v) < len(names) {
		return names[v]
	}
	return fmt.Sprint(v)
}

// printBond writes the attributes of a bond.
func (c *cmd) printBond(o *out, a map[uint16][]byte) {
	enum := func(typ uint16, name, key string, names []string) {
		if v, ok := nlNum(a[typ]); ok {
			if key == "" {
				key = name
			}
			o.str(key, name+" %s ", enumName(names, v))
		}
	}
	num := func(typ uint16, name, key string) {
		if v, ok := nlNum(a[typ]); ok {
			if key == "" {
				key = name
			}
			o.uint(key, name+" %d ", uint64(v))
		}
	}
	onOff := func(typ uint16, name, key string) {
		if v, ok := nlNum(a[typ]); ok {
			if key == "" {
				key = name
			}
			o.either(key, v != 0, name+" "+enumName(bondOnOffStrings, min(v, 1))+" ")
		}
	}
	slave := func(typ uint16, name string) {
		if v, ok := nlU32(a[typ]); ok && v != 0 {
			o.str(name, name+" %s ", c.linkName(int(v)))
		}
	}
	enum(iflaBondMode, "mode", "", bondModes)
	slave(iflaBondActiveSlave, "active_slave")
	num(iflaBondMIIMon, "miimon", "")
	num(iflaBondUpDelay, "updelay", "")
	num(iflaBondDownDelay, "downdelay", "")
	num(iflaBondPeerNotifDelay, "peer_notify_delay", "")
	num(iflaBondUseCarrier, "use_carrier", "")
	num(iflaBondARPInterval, "arp_interval", "")
	num(iflaBondMissedMax, "arp_missed_max", "")
	bondTargets(o, "arp_ip_target", a[iflaBondARPIPTarget])
	bondTargets(o, "ns_ip6_target", a[iflaBondNSIP6Target])
	if v, ok := nlNum(a[iflaBondARPValidate]); ok {
		if v == 0 {
			o.nullf("arp_validate", "arp_validate none ")
		} else {
			o.str("arp_validate", "arp_validate %s ", enumName(bondARPValidate, v))
		}
	}
	enum(iflaBondARPAllTargets, "arp_all_targets", "", bondAllTargets)
	slave(iflaBondPrimary, "primary")
	enum(iflaBondPrimaryReselect, "primary_reselect", "", bondReselect)
	enum(iflaBondFailOverMAC, "fail_over_mac", "", bondFailOverMAC)
	enum(iflaBondXmitHashPolicy, "xmit_hash_policy", "", bondXmitHash)
	num(iflaBondResendIGMP, "resend_igmp", "")
	num(iflaBondNumPeerNotif, "num_grat_arp", "num_peer_notif")
	num(iflaBondAllSlavesActive, "all_slaves_active", "")
	onOff(iflaBondLACPStrict, "lacp_strict", "")
	num(iflaBondMinLinks, "min_links", "")
	num(iflaBondLPInterval, "lp_interval", "")
	num(iflaBondPacketsPerSlave, "packets_per_slave", "")
	enum(iflaBondADLACPActive, "lacp_active", "ad_lacp_active", bondLACPActive)
	enum(iflaBondADLACPRate, "lacp_rate", "ad_lacp_rate", bondLACPRate)
	onOff(iflaBondCoupledControl, "coupled_control", "")
	onOff(iflaBondBroadcastNeigh, "broadcast_neighbor", "")
	enum(iflaBondADSelect, "ad_select", "", bondADSelect)
	if v, ok := a[iflaBondADInfo]; ok {
		info := nlMap(v)
		o.open("ad_info", false)
		for i, name := range []string{"aggregator", "num_ports", "actor_key", "partner_key"} {
			if n, ok := nlU16(info[uint16(i+1)]); ok {
				o.uint(name, "ad_"+name+" %d ", uint64(n))
			}
		}
		if m := info[5]; len(m) >= 6 {
			o.str("partner_mac", "ad_partner_mac %s ", hwAddr(m[:6]))
		}
		o.close()
	}
	num(iflaBondTLBDynamicLB, "tlb_dynamic_lb", "")
}

// bondTargets writes the addresses of the targets of a bond: a list
// joined by commas in the text, and an array in the JSON.
func bondTargets(o *out, name string, v []byte) {
	list := nlAttrs(v)
	if len(list) == 0 {
		return
	}
	var names []string
	o.open(name, true)
	for _, t := range list {
		if a, ok := netip.AddrFromSlice(t.val); ok {
			names = append(names, a.String())
			if o.json {
				o.add("", a.String())
			}
		}
	}
	o.close()
	o.textf("%s %s ", name, strings.Join(names, ","))
}

// The attributes IFLA_IPVLAN_* of an ipvlan, and its flags.
const (
	iflaIPVlanMode  = 1
	iflaIPVlanFlags = 2
	ipvlanPrivate   = 0x01
	ipvlanVEPA      = 0x02
)

// printIPVlan writes the attributes of an ipvlan or an ipvtap.
func printIPVlan(o *out, a map[uint16][]byte) {
	if m, ok := nlU16(a[iflaIPVlanMode]); ok {
		o.str("mode", " mode %s ", enumName([]string{"l2", "l3", "l3s"}, uint32(m)))
	}
	if f, ok := nlU16(a[iflaIPVlanFlags]); ok {
		switch {
		case f&ipvlanPrivate != 0:
			o.flag("private", "private ")
		case f&ipvlanVEPA != 0:
			o.flag("vepa", "vepa ")
		default:
			o.flag("bridge", "bridge ")
		}
	}
}

// The attributes IFLA_BRPORT_* of a port of a bridge.
const (
	iflaBRPortState            = 1
	iflaBRPortPriority         = 2
	iflaBRPortCost             = 3
	iflaBRPortMode             = 4
	iflaBRPortGuard            = 5
	iflaBRPortProtect          = 6
	iflaBRPortFastLeave        = 7
	iflaBRPortLearning         = 8
	iflaBRPortUnicastFlood     = 9
	iflaBRPortProxyARP         = 10
	iflaBRPortProxyARPWifi     = 12
	iflaBRPortRootID           = 13
	iflaBRPortBridgeID         = 14
	iflaBRPortDesignatedPort   = 15
	iflaBRPortDesignatedCost   = 16
	iflaBRPortID               = 17
	iflaBRPortNo               = 18
	iflaBRPortTopologyChgAck   = 19
	iflaBRPortConfigPending    = 20
	iflaBRPortMessageAgeTimer  = 21
	iflaBRPortForwardDelayTmr  = 22
	iflaBRPortHoldTimer        = 23
	iflaBRPortMulticastRouter  = 25
	iflaBRPortMcastFlood       = 27
	iflaBRPortMcastToUcast     = 28
	iflaBRPortVLANTunnel       = 29
	iflaBRPortBcastFlood       = 30
	iflaBRPortGroupFwdMask     = 31
	iflaBRPortNeighSuppress    = 32
	iflaBRPortIsolated         = 33
	iflaBRPortBackupPort       = 34
	iflaBRPortLocked           = 39
	iflaBRPortMAB              = 40
	iflaBRPortNeighVLANSuppres = 43
	iflaBRPortBackupNHID       = 44
)

// brPortStates names the states BR_STATE_* of a port.
var brPortStates = []string{"disabled", "listening", "learning", "forwarding", "blocking"}

// printSlaveData writes the attributes of the link l as a port of its
// master, as ip -d writes them on a line of their own.
func (c *cmd) printSlaveData(o *out, l *applet.Link) {
	o.str("info_slave_kind", "\n    %s_slave ", l.SlaveKind)
	var print func(*out, map[uint16][]byte)
	switch l.SlaveKind {
	case "bridge":
		print = c.printBridgePort
	case "bond":
		print = printBondPort
	default:
		return
	}
	o.open("info_slave_data", false)
	if l.SlaveData != nil {
		print(o, nlMap(l.SlaveData))
	}
	o.close()
}

// portOnOff writes a flag of a port: a bool in the JSON, and its name with
// on or off in the text. An empty key writes only the text.
func portOnOff(o *out, name, key string, v []byte) {
	b, ok := nlU8(v)
	if !ok {
		return
	}
	o.either(key, b != 0, name+" "+pick(b != 0, "on", "off")+" ")
}

// fwdMaskNames returns the names of the bits of the mask of the groups
// that a port forwards: lldp for its bit, and the bit in hex for another.
func fwdMaskNames(m uint16) string {
	if m == 0 {
		return "0x0"
	}
	var names []string
	for i := range 16 {
		bit := uint16(1) << i
		switch {
		case m&bit == 0:
		case bit == 0x4000:
			names = append(names, "lldp")
		default:
			names = append(names, hexStr(uint64(bit)))
		}
	}
	return strings.Join(names, ",")
}

// printBridgePort writes the attributes of a port of a bridge.
func (c *cmd) printBridgePort(o *out, a map[uint16][]byte) {
	if v, ok := nlU8(a[iflaBRPortState]); ok {
		o.str("state", "state %s ", enumName(brPortStates, uint32(v)))
	}
	brUint(o, "priority", "", a[iflaBRPortPriority])
	brUint(o, "cost", "", a[iflaBRPortCost])
	portOnOff(o, "hairpin", "hairpin", a[iflaBRPortMode])
	portOnOff(o, "guard", "guard", a[iflaBRPortGuard])
	portOnOff(o, "root_block", "root_block", a[iflaBRPortProtect])
	portOnOff(o, "fastleave", "fastleave", a[iflaBRPortFastLeave])
	portOnOff(o, "learning", "learning", a[iflaBRPortLearning])
	portOnOff(o, "flood", "flood", a[iflaBRPortUnicastFlood])
	if v, ok := nlU16(a[iflaBRPortID]); ok {
		o.str("id", "port_id %s ", hexStr(uint64(v)))
	}
	if v, ok := nlU16(a[iflaBRPortNo]); ok {
		o.str("no", "port_no %s ", hexStr(uint64(v)))
	}
	brUint(o, "designated_port", "", a[iflaBRPortDesignatedPort])
	brUint(o, "designated_cost", "", a[iflaBRPortDesignatedCost])
	if v, ok := a[iflaBRPortBridgeID]; ok {
		o.str("bridge_id", "designated_bridge %s ", brID(v))
	}
	if v, ok := a[iflaBRPortRootID]; ok {
		o.str("root_id", "designated_root %s ", brID(v))
	}
	brTimer(o, "hold_timer", a[iflaBRPortHoldTimer])
	brTimer(o, "message_age_timer", a[iflaBRPortMessageAgeTimer])
	brTimer(o, "forward_delay_timer", a[iflaBRPortForwardDelayTmr])
	brUint(o, "topology_change_ack", "", a[iflaBRPortTopologyChgAck])
	brUint(o, "config_pending", "", a[iflaBRPortConfigPending])
	portOnOff(o, "proxy_arp", "proxy_arp", a[iflaBRPortProxyARP])
	portOnOff(o, "proxy_arp_wifi", "proxy_arp_wifi", a[iflaBRPortProxyARPWifi])
	brUint(o, "mcast_router", "multicast_router", a[iflaBRPortMulticastRouter])
	portOnOff(o, "mcast_fast_leave", "", a[iflaBRPortFastLeave])
	portOnOff(o, "mcast_flood", "mcast_flood", a[iflaBRPortMcastFlood])
	portOnOff(o, "bcast_flood", "bcast_flood", a[iflaBRPortBcastFlood])
	portOnOff(o, "mcast_to_unicast", "mcast_to_unicast", a[iflaBRPortMcastToUcast])
	portOnOff(o, "neigh_suppress", "neigh_suppress", a[iflaBRPortNeighSuppress])
	portOnOff(o, "neigh_vlan_suppress", "neigh_vlan_suppress", a[iflaBRPortNeighVLANSuppres])
	if m, ok := nlU16(a[iflaBRPortGroupFwdMask]); ok {
		s := "0"
		if m != 0 {
			s = hexStr(uint64(m))
		}
		o.str("group_fwd_mask", "group_fwd_mask %s ", s)
		o.str("group_fwd_mask_str", "group_fwd_mask_str %s ", fwdMaskNames(m))
	}
	portOnOff(o, "vlan_tunnel", "vlan_tunnel", a[iflaBRPortVLANTunnel])
	portOnOff(o, "isolated", "isolated", a[iflaBRPortIsolated])
	portOnOff(o, "locked", "locked", a[iflaBRPortLocked])
	portOnOff(o, "mab", "mab", a[iflaBRPortMAB])
	if v, ok := nlU32(a[iflaBRPortBackupPort]); ok {
		o.str("backup_port", "backup_port %s ", c.linkName(int(v)))
	}
	if v, ok := nlU32(a[iflaBRPortBackupNHID]); ok {
		o.uint("backup_nhid", "backup_nhid %d ", uint64(v))
	}
}

// The attributes IFLA_BOND_SLAVE_* of a port of a bond.
const (
	iflaBondSlaveState          = 1
	iflaBondSlaveMIIStatus      = 2
	iflaBondSlaveLinkFailures   = 3
	iflaBondSlavePermHWAddr     = 4
	iflaBondSlaveQueueID        = 5
	iflaBondSlaveADAggregatorID = 6
	iflaBondSlaveADActorState   = 7
	iflaBondSlaveADPartnerState = 8
	iflaBondSlavePrio           = 9
	iflaBondSlaveActorPortPrio  = 10
	iflaBondSlaveChurnActor     = 11
	iflaBondSlaveChurnPartner   = 12
)

// The names of the values of the states of a port of a bond.
var (
	bondSlaveStates = []string{"ACTIVE", "BACKUP"}
	bondMIIStatus   = []string{"UP", "GOING_DOWN", "DOWN", "GOING_BACK"}
	bondChurn       = []string{"MONITOR", "CHURN", "NO_CHURN"}
	// bondPortState names the bits of the state of a port of LACP, in
	// the order of the bits.
	bondPortState = []string{"active", "short_timeout", "aggregating", "in_sync", "collecting", "distributing", "defaulted", "expired"}
)

// printBondPort writes the attributes of a port of a bond.
func printBondPort(o *out, a map[uint16][]byte) {
	if v, ok := nlU8(a[iflaBondSlaveState]); ok {
		o.str("state", "state %s ", enumName(bondSlaveStates, uint32(v)))
	}
	if v, ok := nlU8(a[iflaBondSlaveMIIStatus]); ok {
		o.str("mii_status", "mii_status %s ", enumName(bondMIIStatus, uint32(v)))
	}
	if v, ok := nlU32(a[iflaBondSlaveLinkFailures]); ok {
		o.uint("link_failure_count", "link_failure_count %d ", uint64(v))
	}
	if v := a[iflaBondSlavePermHWAddr]; len(v) > 0 {
		o.str("perm_hwaddr", "perm_hwaddr %s ", hwAddr(v))
	}
	if v, ok := nlU16(a[iflaBondSlaveQueueID]); ok {
		o.uint("queue_id", "queue_id %d ", uint64(v))
	}
	if v, ok := nlU32(a[iflaBondSlavePrio]); ok {
		o.int("prio", "prio %d ", int64(int32(v)))
	}
	if v, ok := nlU16(a[iflaBondSlaveADAggregatorID]); ok {
		o.uint("ad_aggregator_id", "ad_aggregator_id %d ", uint64(v))
	}
	for _, s := range []struct {
		typ  uint16
		name string
	}{{iflaBondSlaveADActorState, "ad_actor_oper_port_state"}, {iflaBondSlaveADPartnerState, "ad_partner_oper_port_state"}} {
		v, ok := nlU8(a[s.typ])
		if !ok {
			continue
		}
		o.uint(s.name, s.name+" %d ", uint64(v))
		var names []string
		o.open(s.name+"_str", true)
		for i, n := range bondPortState {
			if v&(1<<i) != 0 {
				names = append(names, n)
				if o.json {
					o.add("", n)
				}
			}
		}
		o.close()
		o.textf("%s_str <%s> ", s.name, strings.Join(names, ","))
	}
	if v, ok := nlU8(a[iflaBondSlaveChurnActor]); ok {
		o.str("churn_actor_state", "churn_actor_state %s ", enumName(bondChurn, uint32(v)))
	}
	if v, ok := nlU8(a[iflaBondSlaveChurnPartner]); ok {
		o.str("churn_partner_state", "churn_partner_state %s ", enumName(bondChurn, uint32(v)))
	}
	if v, ok := nlU16(a[iflaBondSlaveActorPortPrio]); ok {
		o.uint("actor_port_prio", "actor_port_prio %d ", uint64(v))
	}
}
