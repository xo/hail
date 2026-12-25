package ip

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// link runs ip link.
func (c *cmd) link(args []string) error {
	if len(args) == 0 {
		return c.showLinks(nil, false)
	}
	sub, rest := args[0], args[1:]
	switch {
	case matches(sub, "show"), matches(sub, "lst"), matches(sub, "list"):
		return c.showLinks(rest, false)
	case matches(sub, "set"), matches(sub, "change"):
		return c.setLink(rest)
	case matches(sub, "help"):
		return c.objectUsage("link", "{ show [ [ dev ] DEVICE ] [ up ] | set [ dev ] DEVICE { up | down | mtu MTU |\n"+
			"                name NAME | txqueuelen PACKETS | address LLADDR } ... }")
	}
	return c.unknownCommand(sub, "link")
}

// address runs ip address.
func (c *cmd) address(args []string) error {
	if len(args) == 0 {
		return c.showLinks(nil, true)
	}
	sub, rest := args[0], args[1:]
	switch {
	case matches(sub, "add"):
		return c.changeAddr(rest, applet.NetAddAddr)
	case matches(sub, "delete"):
		return c.changeAddr(rest, applet.NetDelAddr)
	case matches(sub, "list"), matches(sub, "show"), matches(sub, "lst"):
		return c.showLinks(rest, true)
	case matches(sub, "help"):
		return c.objectUsage("address", "{ show [ [ dev ] DEVICE ] [ up ] | { add | del } PREFIX dev DEVICE\n"+
			"                [ peer PREFIX ] [ broadcast ADDR ] [ label LABEL ] [ scope SCOPE ] }")
	}
	return c.unknownCommand(sub, "address")
}

// linkFilter is what ip link show and ip address show select.
type linkFilter struct {
	dev string
	up  bool
}

// parseLinkFilter reads the arguments of show.
func (c *cmd) parseLinkFilter(args []string) (linkFilter, error) {
	var f linkFilter
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch {
		case a == "up":
			f.up = true
		case a == "dev":
			if len(args) == 0 {
				return f, c.incomplete()
			}
			if f.dev != "" {
				return f, c.garbage("dev", args[0])
			}
			f.dev = args[0]
			args = args[1:]
		default:
			if f.dev != "" {
				return f, c.garbage("dev", a)
			}
			f.dev = a
		}
	}
	return f, nil
}

// showLinks runs ip link show, or ip address show when addrs is true.
func (c *cmd) showLinks(args []string, addrs bool) error {
	f, err := c.parseLinkFilter(args)
	if err != nil {
		return err
	}
	links, err := c.readLinks()
	if err != nil {
		return err
	}
	if addrs && c.o.family == afInet6 && f.dev == "" {
		// ip asks for the links of IPv6, which have fewer attributes.
		objs, err := c.nc.Dump(applet.NetLinks, afInet6)
		if err != nil {
			return c.dumpError(err)
		}
		links = objs.Links
	}
	if f.dev != "" {
		l, ok := c.linkByName(f.dev)
		if !ok {
			return c.fail(1, `Device "%s" does not exist.`, f.dev)
		}
		links = []applet.Link{*l}
	}
	var all []applet.Addr
	if addrs && c.o.family != afPacket {
		fam := c.o.family
		if fam == afPacket {
			fam = 0
		}
		objs, err := c.nc.Dump(applet.NetAddrs, fam)
		if err != nil {
			return c.dumpError(err)
		}
		all = objs.Addrs
	}
	o := c.newOut()
	for i := range links {
		if err := c.check(); err != nil {
			return err
		}
		l := &links[i]
		if f.up && l.Flags&iffUp == 0 {
			continue
		}
		var mine []applet.Addr
		for _, a := range all {
			if a.Index == l.Index && (c.o.family == 0 || c.o.family == afPacket || a.Family == c.o.family) {
				mine = append(mine, a)
			}
		}
		// With -4 or -6, a link without an address of the family is left
		// out.
		if addrs && (c.o.family == afInet || c.o.family == afInet6) && len(mine) == 0 {
			continue
		}
		switch {
		case c.o.brief:
			c.briefLink(o, l, addrs, mine)
		case addrs && c.o.oneline:
			c.onelineAddrs(o, l, mine)
		default:
			c.printLink(o, l, addrs, mine)
		}
	}
	o.finish()
	return nil
}

// linkLabel returns the name of the link l as ip writes it, with the link
// that it sits on: tsmh1@if2.
func (c *cmd) linkLabel(l *applet.Link) string {
	if l.Parent == 0 && l.HasParent {
		return l.Name + "@NONE"
	}
	if l.Parent == 0 || l.Parent == l.Index && !l.HasNetNSID {
		return l.Name
	}
	if l.HasNetNSID {
		return fmt.Sprintf("%s@if%d", l.Name, l.Parent)
	}
	return l.Name + "@" + c.linkName(l.Parent)
}

// linkNames writes the JSON of the name of the link l and of the link
// that it sits on.
func (c *cmd) linkNames(o *out, l *applet.Link) {
	if !o.json {
		return
	}
	other := l.Parent != 0 && (l.Parent != l.Index || l.HasNetNSID)
	switch {
	case l.Parent == 0 && l.HasParent:
		o.add("link", null{})
	case other && l.HasNetNSID:
		o.uint("link_index", "", uint64(l.Parent))
	case other:
		o.str("link", "", c.linkName(l.Parent))
	}
	o.str("ifname", "", l.Name)
}

// briefLink writes a line of ip -br link or ip -br address.
func (c *cmd) briefLink(o *out, l *applet.Link, addrs bool, mine []applet.Addr) {
	o.open("", false)
	c.linkNames(o, l)
	o.paint(colorIfname, fmt.Sprintf("%-16s ", c.linkLabel(l)))
	o.cstr(stateColor(l.OperState), "operstate", "", "%-14s ", operState(l.OperState))
	if addrs {
		o.open("addr_info", true)
		for _, a := range mine {
			o.open("", false)
			o.cstr(familyColor(a.Family), "local", "", "%s", a.Local.String())
			if a.Peer.IsValid() {
				o.cstr(familyColor(a.Family), "address", " peer ", "%s", a.Peer.String())
			}
			o.uint("prefixlen", "/%d ", uint64(a.Prefix))
			if a.HasMetric {
				o.uint("metric", "metric %d ", uint64(a.Metric))
			}
			o.close()
		}
		o.close()
	} else {
		if len(l.Addr) > 0 {
			o.cstr(colorMac, "address", "", "%s ", linkAddr(l.Type, l.Addr))
		}
		c.flagList(o, l.Flags, c.lowerDown(l))
		o.text(" ")
	}
	o.close()
	o.endRecord()
}

// lowerDown reports whether the link that l sits on, in the same
// namespace, is down. ip then writes the flag M-DOWN. A link that ip does
// not know counts as down, as it does for ip.
func (c *cmd) lowerDown(l *applet.Link) bool {
	if l.Parent == 0 || l.Parent == l.Index || l.HasNetNSID {
		return false
	}
	for i := range c.links {
		if c.links[i].Index == l.Parent {
			return c.links[i].Flags&0x1 == 0
		}
	}
	return true
}

// flagList writes the flags of a link: <UP,LOWER_UP>, with M-DOWN at the
// end when mdown is true.
func (c *cmd) flagList(o *out, flags uint32, mdown bool) {
	names := linkFlags(flags)
	if mdown {
		names = append(names, "M-DOWN")
	}
	o.open("flags", true)
	if o.json {
		for _, n := range names {
			o.add("", n)
		}
	}
	o.close()
	o.text("<" + strings.Join(names, ",") + ">")
}

// printLink writes a link, and its addresses when addrs is true.
func (c *cmd) printLink(o *out, l *applet.Link, addrs bool, mine []applet.Addr) {
	o.open("", false)
	o.uint("ifindex", "%d: ", uint64(l.Index))
	c.linkNames(o, l)
	o.paint(colorIfname, c.linkLabel(l)+": ")
	c.flagList(o, l.Flags, c.lowerDown(l))
	o.uint("mtu", " mtu %d ", uint64(l.MTU))
	if l.Qdisc != "" {
		o.str("qdisc", "qdisc %s ", l.Qdisc)
	}
	if l.Master != 0 {
		o.str("master", "master %s ", c.linkName(l.Master))
	}
	o.cstr(stateColor(l.OperState), "operstate", "state ", "%s ", operState(l.OperState))
	if !addrs {
		o.str("linkmode", "mode %s ", linkMode(l.LinkMode))
	}
	if l.HasGroup {
		o.str("group", "group %s ", group(l.Group))
	}
	if l.HasTxQLen {
		o.uint("txqlen", "qlen %d", uint64(l.TxQLen))
	}
	familyOnly := addrs && (c.o.family == afInet || c.o.family == afInet6)
	if familyOnly {
		if l.HasNetNSID {
			c.printNetNSID(o, l.NetNSID)
		}
	} else {
		o.text("\n    ")
		o.str("link_type", "link/%s ", linkType(l.Type))
		if len(l.Addr) > 0 {
			o.cstr(colorMac, "address", "", "%s", linkAddr(l.Type, l.Addr))
		}
		if len(l.Broadcast) > 0 {
			if l.Flags&0x10 != 0 {
				o.flag("link_pointtopoint", "")
				o.cstr(colorMac, "broadcast", " peer ", "%s", linkAddr(l.Type, l.Broadcast))
			} else {
				o.cstr(colorMac, "broadcast", " brd ", "%s", linkAddr(l.Type, l.Broadcast))
			}
		}
		if len(l.PermAddr) > 0 && linkAddr(l.Type, l.PermAddr) != linkAddr(l.Type, l.Addr) {
			o.cstr(colorMac, "permaddr", " permaddr ", "%s", linkAddr(l.Type, l.PermAddr))
		}
		if l.HasNetNSID {
			c.printNetNSID(o, l.NetNSID)
		}
		if c.o.details && l.HasDetails {
			c.printDetails(o, l, addrs)
		}
		// ip link writes the counters before the other names.
		if !addrs && c.o.stats > 0 && l.Stats != nil {
			c.printStats(o, l.Stats)
		}
		for i, alt := range l.AltNames {
			if i == 0 {
				o.open("altnames", true)
			}
			if o.json {
				o.add("", alt)
			}
			o.textf("\n    altname %s", alt)
			if i == len(l.AltNames)-1 {
				o.close()
			}
		}
	}
	if addrs {
		o.open("addr_info", true)
		for i := range mine {
			o.text("\n")
			c.printAddr(o, l, &mine[i])
		}
		o.close()
	}
	if addrs && c.o.stats > 0 && l.Stats != nil && !familyOnly {
		c.printStats(o, l.Stats)
	}
	o.close()
	o.endRecord()
}

// genModes names the modes of the addresses of IPv6 of a link.
var genModes = []string{"eui64", "none", "stable_secret", "random"}

// printDetails writes the details of ip -d.
// ip address leaves out the mode of the addresses of IPv6, which it
// writes only for a link, when addrs is false.
func (c *cmd) printDetails(o *out, l *applet.Link, addrs bool) {
	d := &l.Details
	o.uint("promiscuity", " promiscuity %d ", uint64(d.Promiscuity))
	o.uint("allmulti", "allmulti %d ", uint64(d.Allmulti))
	o.uint("min_mtu", "minmtu %d ", uint64(d.MinMTU))
	o.uint("max_mtu", "maxmtu %d ", uint64(d.MaxMTU))
	if d.NetNSImmutable {
		o.flag("netns-immutable", "netns-immutable ")
	}
	if l.Kind != "" || l.SlaveKind != "" {
		o.open("linkinfo", false)
		if l.Kind != "" {
			o.str("info_kind", "\n    %s ", l.Kind)
			c.printInfoData(o, l)
		}
		if l.SlaveKind != "" {
			c.printSlaveData(o, l)
		}
		o.close()
	}
	if d.HasGenMode && !addrs {
		mode := strconv.Itoa(int(d.AddrGenMode))
		if int(d.AddrGenMode) < len(genModes) {
			mode = genModes[d.AddrGenMode]
		}
		o.str("inet6_addr_gen_mode", "addrgenmode %s ", mode)
	}
	o.uint("num_tx_queues", "numtxqueues %d ", uint64(d.NumTxQueues))
	o.uint("num_rx_queues", "numrxqueues %d ", uint64(d.NumRxQueues))
	o.uint("gso_max_size", "gso_max_size %d ", uint64(d.GSOMaxSize))
	o.uint("gso_max_segs", "gso_max_segs %d ", uint64(d.GSOMaxSegs))
	o.uint("tso_max_size", "tso_max_size %d ", uint64(d.TSOMaxSize))
	o.uint("tso_max_segs", "tso_max_segs %d ", uint64(d.TSOMaxSegs))
	o.uint("gro_max_size", "gro_max_size %d ", uint64(d.GROMaxSize))
	o.uint("gso_ipv4_max_size", "gso_ipv4_max_size %d ", uint64(d.GSOIPv4MaxSize))
	o.uint("gro_ipv4_max_size", "gro_ipv4_max_size %d ", uint64(d.GROIPv4MaxSize))
	if d.ParentBus != "" {
		o.str("parentbus", "parentbus %s ", d.ParentBus)
	}
	if d.ParentDev != "" {
		o.str("parentdev", "parentdev %s ", d.ParentDev)
	}
}

// addrFlags names the flags IFA_F_* of an address, in the order that ip
// writes them. The first is "temporary" for IPv6, and "dynamic" stands
// for the lack of IFA_F_PERMANENT.
var addrFlags = []struct {
	bit  uint32
	name string
}{
	{0x01, "secondary"}, {0x02, "nodad"}, {0x04, "optimistic"}, {0x08, "dadfailed"},
	{0x10, "home"}, {0x20, "deprecated"}, {0x40, "tentative"}, {0x80, "dynamic"},
	{0x100, "mngtmpaddr"}, {0x200, "noprefixroute"}, {0x400, "autojoin"},
	{0x800, "stable-privacy"},
}

// lifetime returns a lifetime of an address as ip writes it.
func lifetime(v uint32) string {
	if v == 0xffffffff {
		return "forever"
	}
	return strconv.FormatUint(uint64(v), 10) + "sec"
}

// printAddr writes the address a of the link l.
func (c *cmd) printAddr(o *out, l *applet.Link, a *applet.Addr) {
	o.open("", false)
	o.str("family", "    %s ", family(a.Family))
	o.cstr(familyColor(a.Family), "local", "", "%s", a.Local.String())
	if a.Peer.IsValid() {
		o.cstr(familyColor(a.Family), "address", " peer ", "%s", a.Peer.String())
	}
	o.uint("prefixlen", "/%d ", uint64(a.Prefix))
	if a.HasMetric {
		o.uint("metric", "metric %d ", uint64(a.Metric))
	}
	if a.Broadcast.IsValid() {
		o.cstr(familyColor(a.Family), "broadcast", "brd ", "%s ", a.Broadcast.String())
	}
	if a.Anycast.IsValid() {
		o.cstr(familyColor(a.Family), "anycast", "any ", "%s ", a.Anycast.String())
	}
	o.str("scope", "scope %s ", scope(a.Scope))
	flags := a.Flags ^ ifaFPermanent
	for _, f := range addrFlags {
		if flags&f.bit == 0 {
			continue
		}
		name := f.name
		if f.bit == ifaFSecondary && a.Family == afInet6 {
			name = "temporary"
		}
		o.flag(name, name+" ")
	}
	if a.HasProto {
		names := []string{"unspec", "kernel_lo", "kernel_ra", "kernel_ll"}
		p := fmt.Sprintf("0x%x", a.Proto)
		if int(a.Proto) < len(names) {
			p = names[a.Proto]
		}
		o.str("protocol", "proto %s ", p)
	}
	if a.Family == afInet {
		label := a.Label
		if label == "" {
			label = l.Name
		}
		o.str("label", "%s", label)
	}
	o.uint("valid_life_time", "", uint64(a.Valid))
	o.uint("preferred_life_time", "", uint64(a.Preferred))
	o.textf("\n       valid_lft %s preferred_lft %s", lifetime(a.Valid), lifetime(a.Preferred))
	o.close()
}

// onelineAddrs writes the addresses of the link l, one to a line, for ip
// -o address.
func (c *cmd) onelineAddrs(o *out, l *applet.Link, mine []applet.Addr) {
	if o.json {
		c.printLink(o, l, true, mine)
		return
	}
	for i := range mine {
		o.textf("%d: %s", l.Index, l.Name)
		c.printAddr(o, l, &mine[i])
		o.endRecord()
	}
}

// statsColumns are the widths of the columns of ip -s, before the
// numbers widen them.
var statsColumns = [7]int{len("*X errors:"), len("packets"), len("errors"), len("dropped"), len("heartbt"), len("overrun"), len("compressed")}

// printStats writes the counters of a link.
func (c *cmd) printStats(o *out, s *applet.LinkStats) {
	if o.json {
		o.open("stats64", false)
		o.open("rx", false)
		for _, kv := range []struct {
			k string
			v uint64
		}{{"bytes", s.RxBytes}, {"packets", s.RxPackets}, {"errors", s.RxErrors}, {"dropped", s.RxDropped}, {"over_errors", s.RxOverErrors}, {"multicast", s.Multicast}} {
			o.uint(kv.k, "", kv.v)
		}
		if s.RxCompressed != 0 {
			o.uint("compressed", "", s.RxCompressed)
		}
		if c.o.stats > 1 {
			o.uint("length_errors", "", s.RxLengthErrors)
			o.uint("crc_errors", "", s.RxCRCErrors)
			o.uint("frame_errors", "", s.RxFrameErrors)
			o.uint("fifo_errors", "", s.RxFIFOErrors)
			o.uint("missed_errors", "", s.RxMissedErrors)
			if s.RxNoHandler != 0 {
				o.uint("nohandler", "", s.RxNoHandler)
			}
		}
		o.close()
		o.open("tx", false)
		for _, kv := range []struct {
			k string
			v uint64
		}{{"bytes", s.TxBytes}, {"packets", s.TxPackets}, {"errors", s.TxErrors}, {"dropped", s.TxDropped}, {"carrier_errors", s.TxCarrierErrors}, {"collisions", s.Collisions}} {
			o.uint(kv.k, "", kv.v)
		}
		if s.TxCompressed != 0 {
			o.uint("compressed", "", s.TxCompressed)
		}
		if c.o.stats > 1 {
			o.uint("aborted_errors", "", s.TxAbortedErrors)
			o.uint("fifo_errors", "", s.TxFIFOErrors)
			o.uint("window_errors", "", s.TxWindowErrors)
			o.uint("heartbeat_errors", "", s.TxHeartbeatErrors)
			if s.HasCarrierChanges {
				o.uint("carrier_changes", "", s.CarrierChanges)
			}
		}
		o.close()
		o.close()
		return
	}
	rows := [][]uint64{
		{s.RxBytes, s.RxPackets, s.RxErrors, s.RxDropped, s.RxMissedErrors, s.Multicast, s.RxCompressed},
		{s.TxBytes, s.TxPackets, s.TxErrors, s.TxDropped, s.TxCarrierErrors, s.Collisions, s.TxCompressed},
	}
	errRows := [][]uint64{
		{0, s.RxLengthErrors, s.RxCRCErrors, s.RxFrameErrors, s.RxFIFOErrors, s.RxOverErrors},
		{0, s.TxAbortedErrors, s.TxFIFOErrors, s.TxWindowErrors, s.TxHeartbeatErrors, s.CarrierChanges},
	}
	cols := statsColumns
	widen := func(row []uint64) {
		for i, v := range row {
			if n := len(strconv.FormatUint(v, 10)); n > cols[i] {
				cols[i] = n
			}
		}
	}
	widen(rows[0])
	widen(rows[1])
	if c.o.stats > 1 {
		widen(errRows[0])
		widen(errRows[1])
	}
	nums := func(row []uint64, n int) {
		o.text("    ")
		for i := 0; i < n; i++ {
			o.textf("%*d ", cols[i], row[i])
		}
	}
	compressed := func(v uint64) string {
		if v != 0 {
			return "compressed"
		}
		return ""
	}
	o.textf("\n    RX: %*s %*s %*s %*s %*s %*s %*s\n", cols[0]-4, "bytes", cols[1], "packets", cols[2], "errors", cols[3], "dropped", cols[4], "missed", cols[5], "mcast", cols[6], compressed(s.RxCompressed))
	nums(rows[0], 6)
	if s.RxCompressed != 0 {
		o.textf("%*d ", cols[6], s.RxCompressed)
	}
	if c.o.stats > 1 {
		o.textf("\n    RX errors: %*s %*s %*s %*s %*s\n", cols[1], "length", cols[2], "crc", cols[3], "frame", cols[4], "fifo", cols[5], "overrun")
		o.textf("    %*s ", cols[0], "")
		for i := 1; i < 6; i++ {
			o.textf("%*d ", cols[i], errRows[0][i])
		}
	}
	o.textf("\n    TX: %*s %*s %*s %*s %*s %*s %*s\n", cols[0]-4, "bytes", cols[1], "packets", cols[2], "errors", cols[3], "dropped", cols[4], "carrier", cols[5], "collsns", cols[6], compressed(s.TxCompressed))
	nums(rows[1], 6)
	if s.TxCompressed != 0 {
		o.textf("%*d ", cols[6], s.TxCompressed)
	}
	if c.o.stats > 1 {
		o.textf("\n    TX errors: %*s %*s %*s %*s %*s\n", cols[1], "aborted", cols[2], "fifo", cols[3], "window", cols[4], "heartbt", cols[5], "transns")
		o.textf("    %*s ", cols[0], "")
		for i := 1; i < 6; i++ {
			o.textf("%*d ", cols[i], errRows[1][i])
		}
	}
}

// parseAddrPrefix reads an address with an optional length, as
// 192.0.2.1/24. A missing length is the length of the whole address.
func parseAddrPrefix(s string) (netip.Addr, int, bool) {
	a, n, found := strings.Cut(s, "/")
	addr, err := netip.ParseAddr(a)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, 0, false
	}
	bits := addr.BitLen()
	if !found {
		return addr, bits, true
	}
	l, err := strconv.Atoi(n)
	if err != nil || l < 0 || l > bits || n == "" || n[0] == '+' {
		return netip.Addr{}, 0, false
	}
	return addr, l, true
}
