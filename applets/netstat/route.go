package netstat

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// The numbers of rtnetlink that the part NetConfig uses on every system.
const (
	tableMain     = 254
	typeBroadcast = 3
	typeMulticast = 5
	typeBlackhole = 6
	typeProhibit  = 8
	familyInet    = 2
	familyInet6   = 10
)

// routeTables lists the routes of IPv4, of IPv6, or of both.
func (n *netstat) routeTables() error {
	o := &n.o
	if o.unix {
		return &fatal{status: statusUsage, text: "No routing for address family `unix'.\n"}
	}
	if o.old != "" {
		return failure("no routes for the address family %s", oldFamilies[o.old])
	}
	// The option -C asks for the cache in place of the table, and -FC for
	// both.
	table := o.fib || !o.cache
	if o.inet || !o.inet6 {
		if table {
			if err := n.routes4(); err != nil {
				return err
			}
		}
		if o.cache {
			// Linux has had no cache of the routes of IPv4 since 3.6. Its
			// file has only a line of titles. The other systems have none.
			if _, err := n.procFile("net/rt_cache"); err == nil {
				_, _ = n.out.WriteString("Kernel IP routing cache\nSource          Destination     Gateway         Flags   MSS Window  irtt Iface\n")
				return n.cached6(table)
			}
			n.warn("/proc/net/rt_cache: No such file or directory")
			return n.notConfigured("INET (IPv4)")
		}
	}
	return n.cached6(table)
}

// cached6 lists the routes of IPv6 when the options ask for them.
func (n *netstat) cached6(table bool) error {
	if !n.o.inet6 {
		return nil
	}
	return n.routes6(table, n.o.cache)
}

// notConfigured says on the standard output that the system has no routes of
// the family name, as the reference does, and ends netstat.
func (n *netstat) notConfigured(name string) error {
	_, _ = n.out.WriteString(name + " not configured in this system.\n")
	return &fatal{status: statusError}
}

// systemRoutes returns the routes of the main table of the family family.
func (n *netstat) systemRoutes(family int) ([]applet.Route, error) {
	objs, err := n.inv.NetConfigOf().Dump(applet.NetRoutes, family)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil, failure("-r: %s", applet.ErrorText(err))
		}
		return nil, err
	}
	var routes []applet.Route
	for _, r := range objs.Routes {
		if r.Family == family {
			routes = append(routes, r)
		}
	}
	return routes, nil
}

// routes4 lists the routes of IPv4.
func (n *netstat) routes4() error {
	routes, err := n.systemRoutes(familyInet)
	if err != nil {
		return err
	}
	_, _ = n.out.WriteString("Kernel IP routing table\n")
	switch n.o.extend {
	case 0:
		_, _ = n.out.WriteString("Destination     Gateway         Genmask         Flags   MSS Window  irtt Iface\n")
	case 1:
		_, _ = n.out.WriteString("Destination     Gateway         Genmask         Flags Metric Ref    Use Iface\n")
	case 2:
		_, _ = n.out.WriteString("Destination     Gateway         Genmask         Flags Metric Ref    Use Iface    MSS   Window irtt\n")
	default:
		// The reference prints the title alone.
		return nil
	}
	for i := range routes {
		r := &routes[i]
		if r.Table != tableMain || r.Type == typeBroadcast || r.Type == typeMulticast {
			continue
		}
		n.route4(r)
	}
	return nil
}

// route4 prints the row of the route r of IPv4.
func (n *netstat) route4(r *applet.Route) {
	gateway, link := r.Gateway, r.OutIndex
	if len(r.Nexthops) > 0 {
		gateway, link = r.Nexthops[0].Gateway, r.Nexthops[0].OutIndex
	}
	reject := r.Type > typeBlackhole && r.Type <= typeProhibit
	flags := "U"
	if reject {
		flags = "!"
	}
	if gateway.IsValid() && gateway.Is4() {
		flags += "G"
	}
	if r.DstLen == 32 {
		flags += "H"
	}
	dst, via, iface := "0.0.0.0", "0.0.0.0", "*"
	switch {
	case r.Dst.IsValid() && !r.Dst.IsUnspecified():
		dst = n.host(r.Dst)
	case !n.o.numericHosts && r.DstLen == 0:
		dst = "default"
	}
	if gateway.IsValid() && gateway.Is4() {
		via = n.host(gateway)
	}
	if link != 0 {
		iface = n.names.Link(link)
	}
	mask := netip.PrefixFrom(netip.AddrFrom4([4]byte{255, 255, 255, 255}), max(0, min(r.DstLen, 32))).Masked().Addr().String()
	mss, window, irtt, ref, use := "-", "-", "-", "-", "-"
	if r.HasMetrics {
		mss, window, irtt, ref, use = "0", strconv.FormatUint(uint64(r.Window), 10), strconv.FormatUint(uint64(r.RTT>>3), 10), "0", "0"
		if r.AdvMSS != 0 {
			mss = strconv.FormatUint(uint64(r.AdvMSS)+40, 10)
		}
	}
	if reject {
		via, iface, mss, window, irtt, ref = "-", "-", "-", "-", "-", "-"
	}
	if !n.o.wide {
		dst, via = dst[:min(len(dst), 15)], via[:min(len(via), 15)]
	}
	fmt.Fprintf(n.out, "%-15s %-15s %-15s ", dst, via, mask)
	metric := int32(r.Metric)
	switch n.o.extend {
	case 0:
		fmt.Fprintf(n.out, "%-5s %5s %-5s %6s %s\n", flags, mss, window, irtt, iface)
	case 1:
		fmt.Fprintf(n.out, "%-5s %-6d %-2s %7s %s\n", flags, metric, ref, use, iface)
	default:
		fmt.Fprintf(n.out, "%-5s %-6d %-2s %7s %-6s   %-5s %-6s %s\n", flags, metric, ref, use, iface[:min(len(iface), 6)], mss, window, irtt)
	}
}

// route6 is a row of the routes of IPv6.
type route6 struct {
	dst       netip.Addr
	bits      int
	next      netip.Addr
	flags     uint32
	metric    int32
	refs, use string
	iface     string
}

// flags6 are the flags RTF_* of a route of IPv6, in the order of their
// letters.
var flags6 = []struct {
	flag   uint32
	letter byte
}{
	{0x1, 'U'}, {rejectFlag, '!'}, {0x2, 'G'}, {0x4, 'H'}, {0x10000, 'D'}, {0x40000, 'A'}, {cacheFlag, 'C'}, {0x20000, 'a'},
	{0x400000, 'e'}, {0x20, 'm'}, {0x200000, 'n'}, {0x2000000, 'f'},
}

const (
	rejectFlag = 0x200
	cacheFlag  = 0x1000000
)

// routes6 lists the routes of IPv6: the table, the cache, or both.
func (n *netstat) routes6(table, cache bool) error {
	routes, err := n.procRoutes6()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		n.warn("/proc/net/ipv6_route: No such file or directory")
		return n.notConfigured("INET6 (IPv6)")
	case errors.Is(err, errors.ErrUnsupported):
		if routes, err = n.netRoutes6(); err != nil {
			return err
		}
	case err != nil:
		return err
	}
	for _, list := range []struct {
		on, cache bool
		title     string
	}{{table, false, "Kernel IPv6 routing table\n"}, {cache, true, "Kernel IPv6 routing cache\n"}} {
		if !list.on {
			continue
		}
		_, _ = n.out.WriteString(list.title + "Destination                    Next Hop                   Flag Met Ref  Use If\n")
		for _, r := range routes {
			if (r.flags&cacheFlag != 0) == list.cache {
				n.row6(r)
			}
		}
	}
	return nil
}

// row6 prints the row of the route r of IPv6.
func (n *netstat) row6(r route6) {
	var flags []byte
	for _, f := range flags6 {
		if r.flags&f.flag != 0 {
			flags = append(flags, f.letter)
		}
	}
	dst, next := n.host(r.dst), n.host(r.next)
	bits := "/" + strconv.Itoa(r.bits)
	if !n.o.wide {
		dst, next = dst[:min(len(dst), 30-len(bits))], next[:min(len(next), 26)]
	}
	fmt.Fprintf(n.out, "%-30s %-26s %-4s %-3d %s%7s %s\n", dst+bits, next, flags, r.metric, r.refs, r.use, r.iface)
}

// procRoutes6 returns the routes of /proc/net/ipv6_route, which has the counts
// of the uses. A line that does not parse is left out.
func (n *netstat) procRoutes6() ([]route6, error) {
	if n.inv.Host.Procs == nil {
		return nil, errors.ErrUnsupported
	}
	b, err := n.inv.Host.Procs.ReadFile(0, "net/ipv6_route")
	if err != nil {
		return nil, err
	}
	var routes []route6
	for line := range strings.Lines(string(b)) {
		if r, ok := parseRoute6(line); ok {
			routes = append(routes, r)
		}
	}
	return routes, nil
}

// parseRoute6 reads a line of /proc/net/ipv6_route: the destination, the
// source and the next hop as hexadecimal, the first two with their lengths,
// then the metric, the references, the uses, the flags and the link.
func parseRoute6(line string) (route6, bool) {
	f := strings.Fields(line)
	if len(f) != 10 {
		return route6{}, false
	}
	var addrs [2]netip.Addr
	for i, s := range []string{f[0], f[4]} {
		b, err := hex.DecodeString(s)
		if err != nil || len(b) != 16 {
			return route6{}, false
		}
		addrs[i], _ = netip.AddrFromSlice(b)
	}
	var nums [5]uint32
	for i, s := range []string{f[1], f[5], f[6], f[7], f[8]} {
		b, err := hex.DecodeString(strings.Repeat("0", max(0, 8-len(s))) + s)
		if err != nil || len(b) != 4 {
			return route6{}, false
		}
		nums[i] = binary.BigEndian.Uint32(b)
	}
	if nums[0] > 128 {
		return route6{}, false
	}
	return route6{
		dst: addrs[0], next: addrs[1], bits: int(nums[0]), metric: int32(nums[1]), flags: nums[4], iface: cleanLink(f[9]),
		refs: strconv.FormatInt(int64(int32(nums[2])), 10), use: strconv.FormatInt(int64(int32(nums[3])), 10),
	}, true
}

// netRoutes6 returns the routes of IPv6 of the part NetConfig, for a system
// without /proc. It gives no counts.
func (n *netstat) netRoutes6() ([]route6, error) {
	routes, err := n.systemRoutes(familyInet6)
	if err != nil {
		return nil, err
	}
	var rows []route6
	for i := range routes {
		r := &routes[i]
		x := route6{
			dst: r.Dst, bits: r.DstLen, next: r.Gateway, flags: 0x1, metric: int32(r.Metric), refs: "-", use: "-", iface: "*",
		}
		if !x.dst.IsValid() {
			x.dst = netip.IPv6Unspecified()
		}
		if x.next.IsValid() {
			x.flags |= 0x2
		} else {
			x.next = netip.IPv6Unspecified()
		}
		if r.OutIndex != 0 {
			x.iface = n.names.Link(r.OutIndex)
		}
		if r.DstLen == 128 {
			x.flags |= 0x4
		}
		if r.Type >= typeBlackhole {
			x.flags |= rejectFlag
		}
		rows = append(rows, x)
	}
	return rows, nil
}
