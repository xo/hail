package lsfd

import "strings"

// ipNames holds the names of the protocols of IP by their numbers, from the
// registry of IANA. A protocol without a name is empty.
var ipNames = protocolNames("" +
	"ip icmp igmp ggp ipip st tcp cbt egp igp bbn-rcc-mon nvp-ii pup - emcon xnet chaos udp mux dcn-meas hmp prm idp trunk-1 trunk-2 leaf-1 " +
	"leaf-2 rdp irtp tp netblt mfe-nsp merit-inp dccp 3pc idpr xtp ddp idpr-cmtp tp++ il ipv6 sdrp routing fragment idrp rsvp gre dsr bna esp ah " +
	"i-nlsp - narp min-ipv4 tlsp skip icmpv6 none dstopts - cftp - sat-expak kryptolan rvd ippc - sat-mon visa ipcv cpnx cphb wsn pvp br-sat-mon " +
	"sun-nd wb-mon wb-expak iso-ip vmtp secure-vmtp vines iptm nsfnet-igp dgp tcf eigrp ospfigp sprite-rpc larp mtp ax.25 beetph - scc-sp etherip " +
	"encap - gmtp ifmp pnni pim aris scps qnx a/n comp snp compaq-peer ipx-in-ip vrrp pgm - l2tp ddx iatp stp srp uti smp - ptp - fire crtp crudp " +
	"sscopmce iplt sps pipe sctp fc rsvp-e2e-ignore mh udplite mpls manet hip shim6 wesp rohc ethernet aggfrag nsh homa bit-emu")

// protocolNames splits text into names. The name - stands for a missing one.
func protocolNames(text string) []string {
	names := strings.Fields(text)
	for i, name := range names {
		if name == "-" {
			names[i] = ""
		}
	}
	return names
}

// netlinkNames holds the names of the protocols of netlink, from the header
// netlink.h of the kernel, which is under the Linux-syscall-note.
var netlinkNames = [...]string{
	0: "route", 1: "unused", 2: "usersock", 3: "firewall", 4: "sock_diag", 5: "nflog", 6: "xfrm", 7: "selinux", 8: "iscsi", 9: "audit", 10: "fib_lookup",
	11: "connector", 12: "netfilter", 13: "ip6_fw", 14: "dnrtmsg", 15: "kobject_uevent", 16: "generic", 18: "scsitransport", 19: "ecryptfs", 20: "rdma",
	21: "crypto", 22: "smc",
}

// etherNames holds the names of the protocols of packet sockets, from the
// header if_ether.h of the kernel, which is under the Linux-syscall-note.
var etherNames = map[int]string{
	0x0001: "802_3", 0x0002: "ax25", 0x0003: "all", 0x0004: "802_2", 0x0005: "snap", 0x0006: "ddcmp", 0x0007: "wan_ppp", 0x0008: "ppp_mp",
	0x0009: "localtalk", 0x000c: "can", 0x000d: "canfd", 0x000e: "canxl", 0x0010: "ppptalk", 0x0011: "tr_802_2", 0x0015: "mobitex",
	0x0016: "control", 0x0017: "irda", 0x0018: "econet", 0x0019: "hdlc", 0x001a: "arcnet", 0x001b: "dsa", 0x001c: "trailer", 0x0060: "loop",
	0x00f5: "phonet", 0x00f6: "ieee802154", 0x00f7: "caif", 0x00f8: "xdsa", 0x00f9: "map", 0x00fa: "mctp", 0x0200: "pup",
	0x0201: "pupat", 0x0600: "802_3_min", 0x0800: "ip", 0x0805: "x25", 0x0806: "arp", 0x08ff: "bpq", 0x0a00: "ieeepup", 0x0a01: "ieeepupat",
	0x22eb: "erspan2", 0x22f0: "tsn", 0x4305: "batman", 0x6000: "dec", 0x6001: "dna_dl", 0x6002: "dna_rc", 0x6003: "dna_rt", 0x6004: "lat",
	0x6005: "diag", 0x6006: "cust", 0x6007: "sca", 0x6558: "teb", 0x8035: "rarp", 0x809b: "atalk", 0x80f3: "aarp", 0x8100: "8021q",
	0x8137: "ipx", 0x86dd: "ipv6", 0x8808: "pause", 0x8809: "slow", 0x883e: "wccp", 0x8847: "mpls_uc", 0x8848: "mpls_mc", 0x884c: "atmmpoa",
	0x8863: "ppp_disc", 0x8864: "ppp_ses", 0x886c: "link_ctl", 0x8884: "atmfate", 0x888e: "pae", 0x8892: "profinet",
	0x8899: "realtek", 0x88a2: "aoe", 0x88a4: "ethercat", 0x88a8: "8021ad", 0x88b5: "802_ex1", 0x88be: "erspan",
	0x88c7: "preauth", 0x88ca: "tipc", 0x88cc: "lldp", 0x88e3: "mrp", 0x88e5: "macsec", 0x88e7: "8021ah", 0x88f5: "mvrp", 0x88f7: "1588",
	0x88f8: "ncsi", 0x88fb: "prp", 0x8902: "cfm", 0x8906: "fcoe", 0x890d: "tdls", 0x8914: "fip", 0x8915: "iboe", 0x8917: "80221", 0x892f: "hsr",
	0x894f: "nsh", 0x9000: "loopback", 0x9100: "qinq1", 0x9200: "qinq2", 0x9300: "qinq3", 0xdada: "edsa", 0xdadb: "dsa_8021q",
	0xe001: "dsa_a5psw", 0xed3e: "ife", 0xfbfb: "af_iucv",
}
