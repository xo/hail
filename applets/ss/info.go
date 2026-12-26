package ss

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// inetRest writes the rest of a socket with addresses of IP.
func (s *ss) inetRest(b *strings.Builder, x *applet.Socket, has applet.SocketFields) {
	if s.o.timers || s.o.extended {
		if x.Timer != 0 {
			name := "unknown"
			if int(x.Timer) < len(timerNames) {
				name = timerNames[x.Timer]
			}
			if netid(x) == "sctp" {
				// SCTP has one timer, which sends lost data again.
				name = "T3_RTX"
			}
			fmt.Fprintf(b, " timer:(%s,%s,%d)", name, timeText(x.Expires), x.Retrans)
		}
	}
	if s.o.extended {
		s.identity(b, x, has)
		if v, ok := x.Attr(inetMark); ok && words(v).at(0) != 0 {
			fmt.Fprintf(b, " fwmark:0x%x", words(v).at(0))
		}
		if v, ok := x.Attr(inetCgroupID); ok && words(v).long(0) != 0 {
			s.writeCgroup(b, x)
		}
		if v, ok := x.Attr(inetV6Only); ok && x.Family == 6 {
			fmt.Fprintf(b, " v6only:%d", words(v).octet(0))
		}
		if v, ok := x.Attr(inetShutdown); ok {
			b.WriteString(arrow(v))
		}
	}
	if s.o.tos {
		if v, ok := x.Attr(inetTOS); ok {
			fmt.Fprintf(b, " tos:%s", hex(uint32(words(v).octet(0))))
		}
		if v, ok := x.Attr(inetTClass); ok {
			fmt.Fprintf(b, " tclass:%s", hex(uint32(words(v).octet(0))))
		}
		if v, ok := x.Attr(inetClassID); ok {
			fmt.Fprintf(b, " class_id:%s", hex(words(v).at(0)))
		}
	}
	if s.o.cgroup {
		s.writeCgroup(b, x)
	}
	if s.o.sockopt {
		if v, ok := x.Attr(inetSockOpt); ok && len(v) >= 2 {
			flags := words(v).short(0)
			b.WriteString(s.lineBreak() + "inet-sockopt: (")
			for i, name := range sockOptNames {
				if flags&(1<<i) != 0 {
					b.WriteString(" " + name)
				}
			}
			b.WriteByte(')')
		}
	}
	// UDP says nothing about itself for -i.
	udp := x.Kind == applet.SocketUDP
	if v, ok := x.Attr(inetProtocol); ok && x.Kind == applet.SocketRaw {
		udp = words(v).octet(0) == ipprotoUDP
	}
	if !s.o.memory && (!s.o.info || udp) {
		return
	}
	if !s.o.oneline {
		b.WriteString("\n\t")
	}
	// The kernel gives the memory when -m asked for it.
	if m, ok := x.Attr(inetSkMem); ok {
		b.WriteString(skmem(m))
	} else if m, ok := x.Attr(inetMemInfo); ok {
		w := words(m)
		fmt.Fprintf(b, " mem:(r%d,w%d,f%d,t%d)", w.at(0), w.at(1), w.at(2), w.at(3))
	}
	switch x.Kind {
	case applet.SocketSCTP:
		s.sctpInfo(b, x)
	case applet.SocketMPTCP:
		s.mptcpInfo(b, x)
	default:
		s.tcpInfo(b, x)
	}
}

// timerNames are the names of the timers of a socket, from 1.
var timerNames = [...]string{"", "on", "keepalive", "timewait", "persist", "delack"}

// sockOptNames are the names of the options of --inet-sockopt, from the bit
// 0.
var sockOptNames = [...]string{
	"recverr", "is_icsk", "freebind", "hdrincl", "mc_loop", "transparent", "mc_all", "nodefrag", "bind_addr_no_port",
	"recverr_rfc4884", "defer_connect",
}

// hex returns v as %#x of C writes it: 0 has no prefix.
func hex(v uint32) string {
	if v == 0 {
		return "0"
	}
	return "0x" + strconv.FormatUint(uint64(v), 16)
}

// writeCgroup writes the control group of x.
func (s *ss) writeCgroup(b *strings.Builder, x *applet.Socket) {
	v, ok := x.Attr(inetCgroupID)
	if !ok || len(v) < 8 {
		return
	}
	b.WriteString(" cgroup:" + s.cgroup.path(words(v).long(0)))
}

// timeText returns ms milliseconds as ss shows the time of a timer: minutes
// from ten minutes on have no seconds, and seconds from ten seconds on no
// fraction.
func timeText(ms uint32) string {
	minutes := ms / 60000
	seconds := ms / 1000 % 60
	rest := ms % 1000
	var b strings.Builder
	if minutes > 0 {
		fmt.Fprintf(&b, "%dmin", minutes)
	}
	switch {
	case minutes > 9:
	case minutes > 0 || seconds > 9:
		if seconds > 0 {
			fmt.Fprintf(&b, "%dsec", seconds)
		}
	case seconds > 0:
		fmt.Fprintf(&b, "%d.%03dsec", seconds, rest)
	case rest > 0:
		fmt.Fprintf(&b, "%03dms", rest)
	}
	return b.String()
}

// general returns v as %g of C writes it.
func general(v float64) string { return strconv.FormatFloat(v, 'g', 6, 64) }

// milli returns us microseconds as milliseconds.
func milli(us uint32) string { return general(float64(us) / 1000) }

// rate returns the text of bits bits in a second. With -n it has every digit.
func (s *ss) rate(bits float64) string {
	if s.o.numeric {
		return strconv.FormatFloat(bits, 'f', 0, 64) + "bps"
	}
	unit := ""
	for _, u := range []struct {
		size float64
		name string
	}{{1e12, "T"}, {1e9, "G"}, {1e6, "M"}, {1e3, "k"}} {
		if bits >= u.size {
			bits, unit = bits/u.size, u.name
			break
		}
	}
	digits := 3
	if unit == "" {
		digits = 6
	}
	return strconv.FormatFloat(bits, 'g', digits, 64) + unit + "bps"
}

// The offsets of the fields of struct tcp_info of linux/tcp.h.
const (
	tcpBackoff      = 4
	tcpOptions      = 5
	tcpWscale       = 6
	tcpBits         = 7
	tcpRTO          = 8
	tcpATO          = 12
	tcpSndMSS       = 16
	tcpRcvMSS       = 20
	tcpUnacked      = 24
	tcpSacked       = 28
	tcpLost         = 32
	tcpRetrans      = 36
	tcpFackets      = 40
	tcpLastSnd      = 44
	tcpLastRcv      = 52
	tcpLastAck      = 56
	tcpPMTU         = 60
	tcpRcvSsthresh  = 64
	tcpRTT          = 68
	tcpRTTVar       = 72
	tcpSndSsthresh  = 76
	tcpSndCwnd      = 80
	tcpAdvMSS       = 84
	tcpReordering   = 88
	tcpRcvRTT       = 92
	tcpRcvSpace     = 96
	tcpTotalRetrans = 100
	tcpPacing       = 104
	tcpMaxPacing    = 112
	tcpBytesAcked   = 120
	tcpBytesRcvd    = 128
	tcpSegsOut      = 136
	tcpSegsIn       = 140
	tcpNotSent      = 144
	tcpMinRTT       = 148
	tcpDataSegsIn   = 152
	tcpDataSegsOut  = 156
	tcpDelivery     = 160
	tcpBusy         = 168
	tcpRwndLimited  = 176
	tcpSndbuf       = 184
	tcpDelivered    = 192
	tcpDeliveredCE  = 196
	tcpBytesSent    = 200
	tcpBytesRetrans = 208
	tcpDsackDups    = 216
	tcpReordSeen    = 220
	tcpRcvOoopack   = 224
	tcpSndWnd       = 228
	tcpRcvWnd       = 232
	tcpRehash       = 236
)

// noThreshold is the least threshold that ss takes for none, and infinity the
// time of a round trip that vegas has not measured.
const (
	noThreshold = 0xffff
	infinity    = 0x7fffffff
)

// tcpOptionNames are the names of the bits of the options of a connection
// that -e adds to -i, in the order of the output.
var tcpOptionNames = []struct {
	bit  uint8
	name string
}{{1, "ts"}, {64, "usec_ts"}, {2, "sack"}, {8, "ecn"}, {16, "ecnseen"}, {32, "fastopen"}}

// numbers writes " name:value" for each number of w that is not 0. A field of
// 8 bytes has long true.
func numbers(b *strings.Builder, w words, fields ...infoField) {
	for _, f := range fields {
		var v uint64
		switch f.size {
		case 1:
			v = uint64(w.octet(f.off))
		case 2:
			v = uint64(w.short(f.off))
		case 8:
			v = w.long(f.off)
		default:
			v = uint64(w.word(f.off))
		}
		if v != 0 {
			fmt.Fprintf(b, " %s:%d", f.name, v)
		}
	}
}

// infoField is a field of a structure: its name in the output, its offset
// and its size in bytes, where 0 is 4.
type infoField struct {
	name string
	off  int
	size int
}

// word returns the number of 32 bits at the offset off in bytes, or 0.
func (w words) word(off int) uint32 {
	if off+4 > len(w) {
		return 0
	}
	return binary.NativeEndian.Uint32(w[off:])
}

// tcpInfo writes the information of a connection of TCP.
func (s *ss) tcpInfo(b *strings.Builder, x *applet.Socket) {
	raw, ok := x.Attr(inetInfo)
	w := words(raw)
	if ok && (s.o.timers || s.o.extended) {
		for _, o := range tcpOptionNames {
			if w.octet(tcpOptions)&o.bit != 0 {
				b.WriteString(" " + o.name)
			}
		}
	}
	if v, has := x.Attr(inetCongest); has && ok {
		name, _, _ := strings.Cut(string(v), "\x00")
		b.WriteString(" " + cleanWord(name))
	}
	if ok {
		s.tcpNumbers(b, x, w)
	}
	if v, ok := x.Attr(inetMD5); ok {
		md5Keys(b, v)
	}
	if v, ok := x.Attr(inetULP); ok {
		upperProtocol(b, v)
	}
}

// tcpNumbers writes the numbers of struct tcp_info.
func (s *ss) tcpNumbers(b *strings.Builder, x *applet.Socket, w words) {
	if w.octet(tcpOptions)&4 != 0 {
		fmt.Fprintf(b, " wscale:%d,%d", w.octet(tcpWscale)&15, w.octet(tcpWscale)>>4)
	}
	if v := w.word(tcpRTO); v != 0 {
		b.WriteString(" rto:" + milli(v))
	}
	numbers(b, w, infoField{"backoff", tcpBackoff, 1})
	if v := w.word(tcpRTT); v != 0 {
		b.WriteString(" rtt:" + milli(v) + "/" + milli(w.word(tcpRTTVar)))
	}
	if v := w.word(tcpATO); v != 0 {
		b.WriteString(" ato:" + milli(v))
	}
	numbers(b, w, infoField{"mss", tcpSndMSS, 4}, infoField{"pmtu", tcpPMTU, 4}, infoField{"rcvmss", tcpRcvMSS, 4},
		infoField{"advmss", tcpAdvMSS, 4}, infoField{"cwnd", tcpSndCwnd, 4})
	if v := w.word(tcpSndSsthresh); v != 0 && v < noThreshold {
		fmt.Fprintf(b, " ssthresh:%d", v)
	}
	numbers(b, w, infoField{"bytes_sent", tcpBytesSent, 8}, infoField{"bytes_retrans", tcpBytesRetrans, 8},
		infoField{"bytes_acked", tcpBytesAcked, 8}, infoField{"bytes_received", tcpBytesRcvd, 8},
		infoField{"segs_out", tcpSegsOut, 4}, infoField{"segs_in", tcpSegsIn, 4},
		infoField{"data_segs_out", tcpDataSegsOut, 4}, infoField{"data_segs_in", tcpDataSegsIn, 4})
	s.congestion(b, x)
	rtt := w.word(tcpRTT)
	if v, ok := x.Attr(inetVegas); ok && words(v).at(0) != 0 && words(v).at(2) != 0 && words(v).at(2) != infinity {
		rtt = words(v).at(2)
	}
	if mss, cwnd := w.word(tcpSndMSS), w.word(tcpSndCwnd); rtt != 0 && mss != 0 && cwnd != 0 {
		b.WriteString(" send " + s.rate(float64(cwnd)*float64(mss)*8e6/float64(rtt)))
	}
	numbers(b, w, infoField{"lastsnd", tcpLastSnd, 4}, infoField{"lastrcv", tcpLastRcv, 4}, infoField{"lastack", tcpLastAck, 4})
	if v := w.long(tcpPacing); v != 0 && v != 1<<64-1 {
		b.WriteString(" pacing_rate " + s.rate(float64(v)*8))
		if m := w.long(tcpMaxPacing); m != 0 && m != 1<<64-1 {
			b.WriteString("/" + s.rate(float64(m)*8))
		}
	}
	if v := w.long(tcpDelivery); v != 0 {
		b.WriteString(" delivery_rate " + s.rate(float64(v)*8))
	}
	numbers(b, w, infoField{"delivered", tcpDelivered, 4}, infoField{"delivered_ce", tcpDeliveredCE, 4})
	if w.octet(tcpBits)&1 != 0 {
		b.WriteString(" app_limited")
	}
	if busy := w.long(tcpBusy); busy != 0 {
		fmt.Fprintf(b, " busy:%dms", busy/1000)
		for _, f := range []infoField{{"rwnd_limited", tcpRwndLimited, 8}, {"sndbuf_limited", tcpSndbuf, 8}} {
			if v := w.long(f.off); v != 0 {
				fmt.Fprintf(b, " %s:%dms(%.1f%%)", f.name, v/1000, 100*float64(v)/float64(busy))
			}
		}
	}
	numbers(b, w, infoField{"unacked", tcpUnacked, 4})
	if now, all := w.word(tcpRetrans), w.word(tcpTotalRetrans); now|all != 0 {
		fmt.Fprintf(b, " retrans:%d/%d", now, all)
	}
	numbers(b, w, infoField{"lost", tcpLost, 4})
	if x.State != applet.SocketListening {
		// A socket that listens counts its queue there.
		numbers(b, w, infoField{"sacked", tcpSacked, 4})
	}
	numbers(b, w, infoField{"dsack_dups", tcpDsackDups, 4}, infoField{"fackets", tcpFackets, 4})
	if v := w.word(tcpReordering); v != 3 {
		fmt.Fprintf(b, " reordering:%d", v)
	}
	numbers(b, w, infoField{"reord_seen", tcpReordSeen, 4})
	if v := w.word(tcpRcvRTT); v != 0 {
		b.WriteString(" rcv_rtt:" + milli(v))
	}
	numbers(b, w, infoField{"rcv_space", tcpRcvSpace, 4}, infoField{"rcv_ssthresh", tcpRcvSsthresh, 4}, infoField{"notsent", tcpNotSent, 4})
	if v := w.word(tcpMinRTT); v != 0 && v != 1<<32-1 {
		b.WriteString(" minrtt:" + milli(v))
	}
	numbers(b, w, infoField{"rcv_ooopack", tcpRcvOoopack, 4}, infoField{"snd_wnd", tcpSndWnd, 4},
		infoField{"rcv_wnd", tcpRcvWnd, 4}, infoField{"rehash", tcpRehash, 4})
}

// congestion writes what the congestion controls dctcp and bbr say.
func (s *ss) congestion(b *strings.Builder, x *applet.Socket) {
	if v, ok := x.Attr(inetDCTCP); ok {
		w := words(v)
		if w.short(0) == 0 {
			b.WriteString(" dctcp:fallback_mode")
		} else {
			fmt.Fprintf(b, " dctcp:(ce_state:%d,alpha:%d,ab_ecn:%d,ab_tot:%d)", w.short(2), w.at(1), w.at(2), w.at(3))
		}
	}
	v, ok := x.Attr(inetBBR)
	if !ok {
		return
	}
	w := words(v)
	fmt.Fprintf(b, " bbr:(bw:%s,mrtt:%s", s.rate(float64(w.long(0))*8), milli(w.at(2)))
	for i, name := range []string{"pacing_gain", "cwnd_gain"} {
		if g := w.at(3 + i); g != 0 {
			fmt.Fprintf(b, ",%s:%s", name, general(float64(g)/256))
		}
	}
	b.WriteByte(')')
}

// md5Size is the size of struct tcp_diag_md5sig.
const md5Size = 100

// md5Keys writes the keys of the signature MD5, which the kernel gives to
// root.
func md5Keys(b *strings.Builder, v []byte) {
	sep := " md5keys:"
	for ; len(v) >= md5Size; v = v[md5Size:] {
		size := 4
		if v[0] == afInet6 {
			size = 16
		}
		a, _ := netip.AddrFromSlice(v[4 : 4+size])
		key := v[20 : 20+min(int(words(v).short(2)), 80)]
		fmt.Fprintf(b, "%s%s/%d=", sep, a, v[1])
		for _, c := range key {
			if c > ' ' && c < 0x7f {
				b.WriteByte(c)
			} else {
				fmt.Fprintf(b, "\\%03o", c)
			}
		}
		sep = ","
	}
}

// afInet6 is AF_INET6 of Linux.
const afInet6 = 10

// upperProtocol writes the protocol on top of TCP, such as TLS or a part of
// MPTCP.
func upperProtocol(b *strings.Builder, v []byte) {
	const (
		ulpName  = 1
		ulpTLS   = 2
		ulpMPTCP = 3
	)
	attrs := applet.SocketAttrs(v)
	if name, ok := find(attrs, ulpName); ok {
		text, _, _ := strings.Cut(string(name), "\x00")
		b.WriteString(" tcp-ulp-" + cleanWord(text))
	}
	if t, ok := find(attrs, ulpTLS); ok {
		tlsInfo(b, applet.SocketAttrs(t))
	}
	if m, ok := find(attrs, ulpMPTCP); ok {
		subflowInfo(b, applet.SocketAttrs(m))
	}
}

// find returns the value of the attribute typ of attrs.
func find(attrs []applet.SocketAttr, typ uint16) (words, bool) {
	x := applet.Socket{Attrs: attrs}
	v, ok := x.Attr(typ)
	return v, ok
}

// tlsInfo writes what the kernel says about a connection of TLS that it
// encrypts.
func tlsInfo(b *strings.Builder, attrs []applet.SocketAttr) {
	if v, ok := find(attrs, 1); ok {
		switch v.short(0) {
		case 0x303:
			b.WriteString(" version: 1.2")
		case 0x304:
			b.WriteString(" version: 1.3")
		}
	}
	if v, ok := find(attrs, 2); ok {
		switch v.short(0) {
		case 51:
			b.WriteString(" cipher: aes-gcm-128")
		case 52:
			b.WriteString(" cipher: aes-gcm-256")
		}
	}
	// The kernel says how it handles each direction.
	modes := [...]string{1: "none", 2: "sw", 3: "hw", 4: "hw-record"}
	for _, d := range []struct {
		attr uint16
		name string
	}{{4, "rxconf"}, {3, "txconf"}} {
		if v, ok := find(attrs, d.attr); ok {
			n := int(v.short(0))
			text := fmt.Sprintf("unknown(%d)", n)
			if n > 0 && n < len(modes) {
				text = modes[n]
			}
			fmt.Fprintf(b, " %s: %s", d.name, text)
		}
	}
	if _, ok := find(attrs, 5); ok {
		b.WriteString(" zc_ro_tx")
	}
	if _, ok := find(attrs, 6); ok {
		b.WriteString(" no_pad_rx")
	}
}

// subflowInfo writes what the kernel says about a connection of TCP that is a
// part of one of MPTCP.
func subflowInfo(b *strings.Builder, attrs []applet.SocketAttr) {
	if v, ok := find(attrs, 8); ok && v.at(0) != 0 {
		b.WriteString(" flags:")
		for i, c := range "MmJjBbecv" {
			if v.at(0)&(1<<i) != 0 {
				b.WriteRune(c)
			}
		}
	}
	remote, ok1 := find(attrs, 1)
	local, ok2 := find(attrs, 2)
	remoteID, ok3 := find(attrs, 9)
	localID, ok4 := find(attrs, 10)
	if ok1 && ok2 && ok3 && ok4 {
		fmt.Fprintf(b, " token:%04x(id:%d)/%04x(id:%d)", remote.at(0), remoteID.octet(0), local.at(0), localID.octet(0))
	}
	if v, ok := find(attrs, 4); ok {
		fmt.Fprintf(b, " seq:%d", v.long(0))
	}
	for _, f := range []struct {
		attr uint16
		name string
	}{{5, "sfseq"}, {6, "ssnoff"}, {7, "maplen"}} {
		if v, ok := find(attrs, f.attr); ok {
			n := v.at(0)
			if len(v) < 4 {
				n = uint32(v.short(0))
			}
			fmt.Fprintf(b, " %s:%d", f.name, n)
		}
	}
}

// mptcpInfo writes struct mptcp_info of linux/mptcp.h.
func (s *ss) mptcpInfo(b *strings.Builder, x *applet.Socket) {
	raw, ok := x.Attr(inetInfo)
	if !ok {
		return
	}
	w := words(raw)
	numbers(b, w, infoField{"subflows", 0, 1}, infoField{"add_addr_signal", 1, 1}, infoField{"add_addr_accepted", 2, 1},
		infoField{"subflows_max", 3, 1}, infoField{"add_addr_signal_max", 4, 1}, infoField{"add_addr_accepted_max", 5, 1})
	for i, name := range []string{"fallback", "remote_key"} {
		if w.word(8)&(1<<i) != 0 {
			b.WriteString(" " + name)
		}
	}
	if v := w.word(12); v != 0 {
		fmt.Fprintf(b, " token:%x", v)
	}
	numbers(b, w, infoField{"write_seq", 16, 8}, infoField{"snd_una", 24, 8}, infoField{"rcv_nxt", 32, 8},
		infoField{"local_addr_used", 40, 1}, infoField{"local_addr_max", 41, 1}, infoField{"csum_enabled", 42, 1},
		infoField{"retransmits", 44, 4}, infoField{"bytes_retrans", 48, 8}, infoField{"bytes_sent", 56, 8},
		infoField{"bytes_received", 64, 8}, infoField{"bytes_acked", 72, 8}, infoField{"subflows_total", 80, 1},
		infoField{"endp_laminar_max", 81, 1}, infoField{"last_data_sent", 84, 4}, infoField{"last_data_recv", 88, 4},
		infoField{"last_ack_recv", 92, 4})
}

// sctpInfo writes the addresses of an association of SCTP, and struct
// sctp_info of linux/sctp.h.
func (s *ss) sctpInfo(b *strings.Builder, x *applet.Socket) {
	for _, l := range []struct {
		attr uint16
		name string
	}{{inetLocals, "locals"}, {inetPeers, "peers"}} {
		v, ok := x.Attr(l.attr)
		if !ok {
			continue
		}
		sep := " " + l.name + ":"
		// Each address is a struct sockaddr_storage.
		for ; len(v) >= 128; v = v[128:] {
			size, off := 4, 4
			if words(v).short(0) == afInet6 {
				size, off = 16, 8
			}
			a, _ := netip.AddrFromSlice(v[off : off+size])
			b.WriteString(sep + a.String())
			sep = ","
		}
	}
	raw, ok := x.Attr(inetInfo)
	if !ok {
		return
	}
	w := words(raw)
	if v := w.word(0); v != 0 {
		fmt.Fprintf(b, " tag:%x", v)
	}
	if v := w.word(4); v != 0 {
		b.WriteString(" state:" + nameOf(sctpStates[:], int(v)))
	}
	numbers(b, w, infoField{"rwnd", 8, 4}, infoField{"unackdata", 12, 2}, infoField{"penddata", 14, 2},
		infoField{"instrms", 16, 2}, infoField{"outstrms", 18, 2}, infoField{"inqueue", 24, 4}, infoField{"outqueue", 28, 4},
		infoField{"overerr", 32, 4}, infoField{"maxburst", 36, 4}, infoField{"maxseg", 40, 4}, infoField{"prwnd", 44, 4})
	if v := w.word(48); v != 0 {
		fmt.Fprintf(b, " ptag:%x", v)
	}
	numbers(b, w, infoField{"pcapable", 52, 1}, infoField{"psack", 53, 1}, infoField{"autoclose", 344, 4},
		infoField{"adapind", 348, 4}, infoField{"pdpoint", 352, 4}, infoField{"nodelay", 356, 1}, infoField{"nofrag", 357, 1},
		infoField{"v4mapped", 358, 1}, infoField{"fraginl", 359, 1})
}
