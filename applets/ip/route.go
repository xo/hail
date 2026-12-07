package ip

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// route runs ip route.
func (c *cmd) route(args []string) error {
	if len(args) == 0 {
		return c.showRoutes(nil)
	}
	sub, rest := args[0], args[1:]
	switch {
	case matches(sub, "add"):
		return c.changeRoute(rest, applet.NetAddRoute)
	case matches(sub, "delete"):
		return c.changeRoute(rest, applet.NetDelRoute)
	case matches(sub, "list"), matches(sub, "show"), matches(sub, "lst"):
		return c.showRoutes(rest)
	case matches(sub, "help"):
		return c.objectUsage("route", "{ show [ table TABLE ] [ dev DEVICE ] | { add | del } PREFIX\n"+
			"                [ via ADDR ] [ dev DEVICE ] [ src ADDR ] [ metric NUMBER ] [ table TABLE ]\n"+
			"                [ proto PROTO ] [ scope SCOPE ] }")
	}
	return c.unknownCommand(sub, "route")
}

// parseTable reads the name or the number of a table of routes. all is
// true for "all".
func parseTable(s string) (t uint32, all, ok bool) {
	switch s {
	case "all":
		return 0, true, true
	case "main":
		return tableMain, false, true
	case "local":
		return tableLocal, false, true
	case "default":
		return tableDefault, false, true
	}
	n, err := strconv.ParseUint(s, 0, 32)
	if err != nil {
		return 0, false, false
	}
	return uint32(n), n == 0, true
}

// routeFamily returns the family of a listing of routes or rules: IPv4
// unless -6 asks for IPv6.
func (c *cmd) routeFamily() int {
	if c.o.family == afInet6 {
		return afInet6
	}
	return afInet
}

// showRoutes runs ip route show.
func (c *cmd) showRoutes(args []string) error {
	tbl, all := uint32(tableMain), false
	tableSet := false
	dev := 0
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch {
		case matches(a, "table"):
			if len(args) == 0 {
				return c.incomplete()
			}
			t, al, ok := parseTable(args[0])
			if !ok {
				return c.invalid("table id value is invalid\n", args[0])
			}
			tbl, all, tableSet = t, al, true
			args = args[1:]
		case a == "dev", matches(a, "oif"):
			if len(args) == 0 {
				return c.incomplete()
			}
			l, err := c.device(args[0])
			if err != nil {
				return err
			}
			dev = l.Index
			args = args[1:]
		default:
			return c.fail(1, `Error: %s prefix is expected rather than "%s".`, family(c.routeFamily()), a)
		}
	}
	if _, err := c.readLinks(); err != nil {
		return err
	}
	fam := c.routeFamily()
	if all && c.o.family != afInet {
		// ip lists every family for the table all.
		fam = 0
		if c.o.family == afInet6 {
			fam = afInet6
		}
	}
	objs, err := c.nc.Dump(applet.NetRoutes, fam)
	if err != nil {
		return c.dumpError(err)
	}
	o := c.newOut()
	for i := range objs.Routes {
		if err := c.check(); err != nil {
			return err
		}
		r := &objs.Routes[i]
		if fam != 0 && r.Family != fam || r.Family != afInet && r.Family != afInet6 || r.Flags&0x200 != 0 {
			// 0x200 is RTM_F_CLONED: a route of the cache.
			continue
		}
		if !all && r.Table != tbl {
			continue
		}
		if dev != 0 && r.OutIndex != dev {
			continue
		}
		c.printRoute(o, r, tableSet && !all)
	}
	o.finish()
	return nil
}

// routeFlags names the flags RTNH_F_* of a route, in the order that ip
// writes them.
var routeFlags = []struct {
	bit  uint32
	name string
}{
	{0x1, "dead"}, {0x4, "onlink"}, {0x2, "pervasive"}, {0x8, "offload"},
	{0x40, "trap"}, {0x100, "notify"}, {0x10, "linkdown"}, {0x20, "unresolved"},
}

// printRoute writes the route r. oneTable is true when the user named the
// table, so that ip does not write it.
func (c *cmd) printRoute(o *out, r *applet.Route, oneTable bool) {
	o.open("", false)
	if r.Type != rtnUnicast {
		o.str("type", "%s ", routeType(r.Type))
	}
	if r.DstLen == 0 && !r.Dst.IsValid() || r.DstLen == 0 {
		o.str("dst", "%s ", "default")
	} else {
		o.cstr(familyColor(r.Family), "dst", "", "%s ", prefix(r.Dst, r.DstLen))
	}
	if r.SrcLen > 0 && r.Src.IsValid() {
		o.cstr(familyColor(r.Family), "from", "from ", "%s ", prefix(r.Src, r.SrcLen))
	}
	if r.TOS != 0 {
		o.str("tos", "tos 0x%s ", strconv.FormatUint(uint64(r.TOS), 16))
	}
	if r.Gateway.IsValid() {
		o.cstr(familyColor(r.Family), "gateway", "via ", "%s ", r.Gateway.String())
	}
	if r.OutIndex != 0 {
		o.cstr(colorIfname, "dev", "dev ", "%s ", c.linkName(r.OutIndex))
	}
	if r.Table != tableMain && !oneTable {
		o.str("table", "table %s ", table(r.Table))
	}
	if r.Protocol != rtprotBoot {
		o.str("protocol", "proto %s ", proto(r.Protocol))
	}
	if r.Scope != 0 {
		o.str("scope", "scope %s ", scope(r.Scope))
	}
	if r.PrefSrc.IsValid() {
		o.cstr(familyColor(r.Family), "prefsrc", "src ", "%s ", r.PrefSrc.String())
	}
	if r.HasMetric {
		o.uint("metric", "metric %d ", uint64(r.Metric))
	}
	o.open("flags", true)
	for _, f := range routeFlags {
		if r.Flags&f.bit != 0 {
			if o.json {
				o.add("", f.name)
			}
			o.textf("%s ", f.name)
		}
	}
	o.close()
	for i, nh := range r.Nexthops {
		if i == 0 {
			o.open("nexthops", true)
		}
		o.open("", false)
		o.text("\n\tnexthop ")
		if nh.Gateway.IsValid() {
			o.cstr(familyColor(r.Family), "gateway", "via ", "%s ", nh.Gateway.String())
		}
		o.cstr(colorIfname, "dev", "dev ", "%s ", c.linkName(nh.OutIndex))
		o.uint("weight", "weight %d ", uint64(nh.Weight))
		o.close()
		if i == len(r.Nexthops)-1 {
			o.close()
		}
	}
	if r.HasPref {
		p := strconv.Itoa(int(r.Pref))
		switch r.Pref {
		case 0:
			p = "medium"
		case 1:
			p = "high"
		case 3:
			p = "low"
		}
		o.str("pref", "pref %s", p)
	}
	o.close()
	o.endRecord()
}

// neigh runs ip neigh.
func (c *cmd) neigh(args []string) error {
	if len(args) == 0 {
		return c.showNeighbors(nil)
	}
	sub, rest := args[0], args[1:]
	switch {
	case matches(sub, "add"):
		return c.changeNeighbor(rest, applet.NetAddNeighbor)
	case matches(sub, "delete"):
		return c.changeNeighbor(rest, applet.NetDelNeighbor)
	case matches(sub, "list"), matches(sub, "show"), matches(sub, "lst"):
		return c.showNeighbors(rest)
	case matches(sub, "help"):
		return c.objectUsage("neigh", "{ show [ dev DEVICE ] [ nud STATE ] | { add | del } ADDR\n"+
			"                [ lladdr LLADDR ] dev DEVICE [ nud STATE ] }")
	}
	return c.unknownCommand(sub, "neigh")
}

// parseNud reads a state of a neighbor, as nud takes it.
func parseNud(s string) (uint16, bool) {
	switch s {
	case "all":
		return 0xffff, true
	case "none":
		return 0, true
	case "noarp":
		return nudNoarp, true
	case "permanent", "perm":
		return nudPermanent, true
	}
	for _, n := range nudStates {
		if strings.EqualFold(s, n.name) {
			return n.bit, true
		}
	}
	return 0, false
}

// showNeighbors runs ip neigh show.
func (c *cmd) showNeighbors(args []string) error {
	dev := 0
	var states uint16
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch {
		case a == "dev":
			if len(args) == 0 {
				return c.incomplete()
			}
			l, err := c.device(args[0])
			if err != nil {
				return err
			}
			dev = l.Index
			args = args[1:]
		case a == "nud":
			if len(args) == 0 {
				return c.incomplete()
			}
			s, ok := parseNud(args[0])
			if !ok {
				return c.invalid(`nud state is bad`, args[0])
			}
			if s == 0 {
				s = 0x100
			}
			states |= s
			args = args[1:]
		default:
			return c.fail(1, `Error: any valid prefix is expected rather than "%s".`, a)
		}
	}
	if states == 0 {
		// ip leaves out the entries without ARP unless nud asks for
		// them.
		states = 0xff &^ nudNoarp
	}
	if _, err := c.readLinks(); err != nil {
		return err
	}
	fam := c.o.family
	if fam == afPacket {
		fam = 0
	}
	objs, err := c.nc.Dump(applet.NetNeighbors, fam)
	if err != nil {
		return c.dumpError(err)
	}
	o := c.newOut()
	for i := range objs.Neighbors {
		if err := c.check(); err != nil {
			return err
		}
		n := &objs.Neighbors[i]
		if n.Family != afInet && n.Family != afInet6 || fam != 0 && n.Family != fam {
			continue
		}
		if dev != 0 && n.Index != dev {
			continue
		}
		st := n.State
		if st == 0 {
			st = 0x100
		}
		if states&st == 0 {
			continue
		}
		c.printNeighbor(o, n, dev != 0)
	}
	o.finish()
	return nil
}

// printNeighbor writes the neighbor n. oneDev is true when the user named
// the device, so that ip does not write it.
func (c *cmd) printNeighbor(o *out, n *applet.Neighbor, oneDev bool) {
	o.open("", false)
	if c.o.brief {
		o.cstr(familyColor(n.Family), "dst", "", "%-39s ", n.Dst.String())
		o.cstr(colorIfname, "dev", "", "%-16s ", c.linkName(n.Index))
		if len(n.LLAddr) > 0 {
			o.cstr(colorMac, "lladdr", "", "%s", hwAddr(n.LLAddr))
		}
		o.close()
		o.endRecord()
		return
	}
	o.cstr(familyColor(n.Family), "dst", "", "%s ", n.Dst.String())
	if !oneDev {
		o.cstr(colorIfname, "dev", "dev ", "%s ", c.linkName(n.Index))
	}
	if len(n.LLAddr) > 0 {
		o.cstr(colorMac, "lladdr", "lladdr ", "%s ", hwAddr(n.LLAddr))
	}
	if n.Flags&0x80 != 0 {
		o.nullf("router", "router ")
	}
	if n.Flags&0x08 != 0 {
		o.nullf("proxy", "proxy ")
	}
	if n.Flags&0x10 != 0 {
		o.nullf("extern_learn", "extern_learn ")
	}
	if c.o.stats > 0 && n.HasCache {
		if n.RefCnt != 0 {
			o.uint("refcnt", " ref %d", uint64(n.RefCnt))
		}
		o.uint("used", " used %d", uint64(n.Used/100))
		o.uint("confirmed", "/%d", uint64(n.Confirmed/100))
		o.uint("updated", "/%d", uint64(n.Updated/100))
	}
	if c.o.stats > 0 && n.HasProbes {
		o.uint("probes", "probes %d ", uint64(n.Probes))
	}
	o.open("state", true)
	for _, s := range nudNames(n.State) {
		if o.json {
			o.add("", s)
		}
		o.textf("%s ", s)
	}
	o.close()
	o.close()
	o.endRecord()
}

// rule runs ip rule.
func (c *cmd) rule(args []string) error {
	if len(args) == 0 {
		return c.showRules(nil)
	}
	sub, rest := args[0], args[1:]
	switch {
	case matches(sub, "add"):
		return c.changeRule(rest, applet.NetAddRule)
	case matches(sub, "delete"):
		return c.changeRule(rest, applet.NetDelRule)
	case matches(sub, "list"), matches(sub, "show"), matches(sub, "lst"):
		return c.showRules(rest)
	case matches(sub, "help"):
		return c.objectUsage("rule", "{ show | { add | del } [ not ] [ from PREFIX ] [ to PREFIX ]\n"+
			"                [ fwmark MARK[/MASK] ] [ iif DEV ] [ oif DEV ] [ priority NUMBER ]\n"+
			"                [ table TABLE | lookup TABLE | goto NUMBER | blackhole | unreachable | prohibit ] }")
	}
	return c.unknownCommand(sub, "rule")
}

// ruleActions names the actions FR_ACT_* of a rule that is not a lookup.
var ruleActions = map[uint8]string{3: "nop", 6: "blackhole", 7: "unreachable", 8: "prohibit"}

// showRules runs ip rule show.
func (c *cmd) showRules(args []string) error {
	if len(args) > 0 {
		return c.fail(1, `Error: %s prefix is expected rather than "%s".`, family(c.routeFamily()), args[0])
	}
	fam := c.routeFamily()
	objs, err := c.nc.Dump(applet.NetRules, fam)
	if err != nil {
		return c.dumpError(err)
	}
	o := c.newOut()
	for i := range objs.Rules {
		if err := c.check(); err != nil {
			return err
		}
		r := &objs.Rules[i]
		if r.Family != fam {
			continue
		}
		c.printRule(o, r)
	}
	o.finish()
	return nil
}

// printRule writes the rule r.
func (c *cmd) printRule(o *out, r *applet.Rule) {
	o.open("", false)
	o.uint("priority", "%d:\t", uint64(r.Priority))
	if r.Flags&fibRuleInvert != 0 {
		o.nullf("not", "not ")
	}
	if r.SrcLen > 0 && r.Src.IsValid() {
		o.cstr(familyColor(r.Family), "src", "from ", "%s", r.Src.String())
		if r.SrcLen != r.Src.BitLen() {
			o.uint("srclen", "/%d", uint64(r.SrcLen))
		}
		o.text(" ")
	} else {
		o.str("src", "from %s ", "all")
	}
	if r.DstLen > 0 && r.Dst.IsValid() {
		o.cstr(familyColor(r.Family), "dst", "to ", "%s", r.Dst.String())
		if r.DstLen != r.Dst.BitLen() {
			o.uint("dstlen", "/%d", uint64(r.DstLen))
		}
		o.text(" ")
	}
	if r.TOS != 0 {
		o.str("tos", "tos 0x%s ", strconv.FormatUint(uint64(r.TOS), 16))
	}
	if r.HasMark || r.HasMask && r.Mask != 0 {
		o.str("fwmark", "fwmark %s", fmt.Sprintf("0x%x", r.Mark))
		if r.HasMask && r.Mask != 0xffffffff {
			o.str("fwmask", "/%s", fmt.Sprintf("0x%x", r.Mask))
		}
		o.text(" ")
	}
	if r.IIf != "" {
		o.cstr(colorIfname, "iif", "iif ", "%s", r.IIf)
		o.text(" ")
	}
	if r.OIf != "" {
		o.cstr(colorIfname, "oif", "oif ", "%s", r.OIf)
		o.text(" ")
	}
	switch {
	case r.Action == frActToTbl:
		o.str("table", "lookup %s ", table(r.Table))
		if r.HasSuppress && r.SuppressPrefix >= 0 {
			o.int("suppress_prefixlen", "suppress_prefixlength %d ", int64(r.SuppressPrefix))
		}
	case r.Action == frActGoto:
		o.uint("goto", "goto %d ", uint64(r.Goto))
	default:
		name, ok := ruleActions[r.Action]
		if !ok {
			name = "unknown action " + strconv.Itoa(int(r.Action))
		}
		o.str("action", "%s ", name)
	}
	if c.o.details && r.HasProtocol {
		o.str("protocol", "proto %s ", proto(r.Protocol))
	}
	o.close()
	// ip ends a rule without the space after its last word.
	o.trimRight()
	o.endRecord()
}

// parseHostAddr reads an address of the family fam, or of any family when
// fam is 0.
func parseHostAddr(s string, fam int) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, false
	}
	a = a.Unmap()
	if fam == afInet && !a.Is4() || fam == afInet6 && !a.Is6() {
		return netip.Addr{}, false
	}
	return a, true
}

// addrFamily returns the family of the address a.
func addrFamily(a netip.Addr) int {
	if a.Is4() {
		return afInet
	}
	return afInet6
}
