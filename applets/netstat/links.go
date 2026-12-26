package netstat

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
)

// linkUp is the flag IFF_UP of a link.
const linkUp = 0x1

// linkFlags are the flags IFF_* of a link, in the order of their letters.
var linkFlags = []struct {
	flag   uint32
	letter byte
}{
	{0x200, 'A'}, {0x2, 'B'}, {0x4, 'D'}, {0x8, 'L'}, {0x1000, 'M'}, {0x400, 'm'}, {0x8000, 'd'}, {0x100, 'P'},
	{0x20, 'N'}, {0x80, 'O'}, {0x10, 'P'}, {0x800, 's'}, {0x40, 'R'}, {linkUp, 'U'},
}

// cleanLink returns the name of a link without bytes that a terminal does not
// print.
func cleanLink(name string) string {
	return sockets.Clean(name, false)
}

// linkTable lists the links and their counters. The labels of addresses that
// name an alias of a link, such as eth0:1, have a row without counters.
func (n *netstat) linkTable() error {
	if n.o.extend > 0 {
		return failure("-ie: hail does not show the table of ifconfig. Use ip -s addr")
	}
	conf := n.inv.NetConfigOf()
	objs, err := conf.Dump(applet.NetLinks, 0)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return failure("-i: %s", applet.ErrorText(err))
		}
		return err
	}
	type row struct {
		name  string
		link  *applet.Link
		alias bool
	}
	var rows []row
	byIndex := make(map[int]*applet.Link)
	for i := range objs.Links {
		l := &objs.Links[i]
		byIndex[l.Index] = l
		rows = append(rows, row{name: l.Name, link: l})
	}
	addrs, err := conf.Dump(applet.NetAddrs, familyInet)
	if err != nil {
		return err
	}
	for _, a := range addrs.Addrs {
		if l := byIndex[a.Index]; l != nil && strings.Contains(a.Label, ":") && a.Label != l.Name {
			rows = append(rows, row{name: a.Label, link: l, alias: true})
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int { return compareNames(a.name, b.name) })
	rows = slices.CompactFunc(rows, func(a, b row) bool { return a.name == b.name })
	fmt.Fprintf(n.out, "Iface             MTU    RX-OK RX-ERR RX-DRP RX-OVR    TX-OK TX-ERR TX-DRP TX-OVR Flg\n")
	for _, r := range rows {
		if r.link.Flags&linkUp == 0 && !n.o.all {
			continue
		}
		fmt.Fprintf(n.out, "%-15s %5d ", cleanLink(r.name), r.link.MTU)
		if s := r.link.Stats; s != nil && !r.alias {
			fmt.Fprintf(n.out, "%8d %6d %6d %-6d %8d %6d %6d %6d ", s.RxPackets, s.RxErrors, s.RxDropped+s.RxMissedErrors, s.RxFIFOErrors,
				s.TxPackets, s.TxErrors, s.TxDropped, s.TxFIFOErrors)
		} else {
			fmt.Fprintf(n.out, "%-56s", "     - no statistics available -")
		}
		var flags []byte
		for _, f := range linkFlags {
			if r.link.Flags&f.flag != 0 {
				flags = append(flags, f.letter)
			}
		}
		if len(flags) == 0 {
			flags = []byte("[NO FLAGS]")
		}
		fmt.Fprintf(n.out, "%s\n", flags)
	}
	return nil
}

// compareNames compares the names a and b of links. A run of digits compares
// by its number, so eth2 comes before eth10.
func compareNames(a, b string) int {
	digits := func(s string) int {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i
	}
	x, y := a, b
	for x != "" && y != "" {
		i, j := digits(x), digits(y)
		if i == 0 || j == 0 {
			if x[0] != y[0] {
				return cmp.Compare(x[0], y[0])
			}
			x, y = x[1:], y[1:]
			continue
		}
		p, q := strings.TrimLeft(x[:i], "0"), strings.TrimLeft(y[:j], "0")
		if c := cmp.Or(cmp.Compare(len(p), len(q)), strings.Compare(p, q)); c != 0 {
			return c
		}
		// More zeros at the start come first, as in 007 and 07.
		if i != j {
			return cmp.Compare(j, i)
		}
		x, y = x[i:], y[j:]
	}
	return cmp.Compare(len(x), len(y))
}

// groupTable lists the multicast groups that the links listen to.
func (n *netstat) groupTable() error {
	_, _ = n.out.WriteString("IPv6/IPv4 Group Memberships\nInterface       RefCnt Group\n--------------- ------ ---------------------\n")
	family := n.o.family()
	row := func(link, refs, group string) {
		fmt.Fprintf(n.out, "%-15s %-6s %s\n", cleanLink(link), refs, group)
	}
	if lister, ok := n.inv.SocketTableOf().(applet.MulticastLister); ok {
		groups, err := lister.ListMulticast()
		if err != nil {
			return err
		}
		for _, want := range []int{4, 6} {
			for _, g := range groups {
				if g.Group.Is4() == (want == 4) && (family == 0 || family == want) {
					row(g.Link, "-", n.host(g.Group))
				}
			}
		}
		return nil
	}
	if family != 6 {
		b, err := n.procFile("net/igmp")
		if errors.Is(err, fs.ErrNotExist) {
			return noSupport("AF INET (igmp)")
		}
		if err != nil {
			return n.groupError(err)
		}
		n.groups4(string(b), row)
	}
	if family != 4 {
		b, err := n.procFile("net/igmp6")
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return n.groupError(err)
		}
		n.groups6(string(b), row)
	}
	return nil
}

// groupError returns the error for the groups of a system that does not give
// them.
func (n *netstat) groupError(err error) error {
	if errors.Is(err, errors.ErrUnsupported) {
		return failure("-g: the system does not list the multicast groups")
	}
	return err
}

// procFile returns the file name of /proc.
func (n *netstat) procFile(name string) ([]byte, error) {
	if n.inv.Host.Procs == nil {
		return nil, errors.ErrUnsupported
	}
	return n.inv.Host.Procs.ReadFile(0, name)
}

// groups4 prints the groups of /proc/net/igmp. A line of a link has its index,
// its name and a colon, and a line of a group starts with a space.
func (n *netstat) groups4(text string, row func(link, refs, group string)) {
	link, num := "", 0
	for line := range strings.Lines(text) {
		num++
		f := strings.Fields(line)
		if num == 1 || len(f) == 0 {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			if _, err := strconv.ParseUint(f[0], 10, 32); err != nil || len(f) < 2 {
				n.warn("warning, got bogus igmp line %d.", num)
				continue
			}
			link = strings.TrimSuffix(f[1], ":")
			continue
		}
		var addr uint64
		var refs int64
		var err1, err2 error
		if len(f) > 1 {
			addr, err1 = strconv.ParseUint(f[0], 16, 32)
			refs, err2 = strconv.ParseInt(f[1], 10, 32)
		}
		if len(f) < 2 || err1 != nil || err2 != nil {
			n.warn("warning, got bogus igmp line %d.", num)
			continue
		}
		row(link, strconv.FormatInt(refs, 10), n.host(nativeAddr4(uint32(addr))))
	}
}

// nativeAddr4 returns the address whose 4 bytes are v in the order of the
// host, as /proc/net/igmp gives it.
func nativeAddr4(v uint32) netip.Addr {
	var b [4]byte
	binary.NativeEndian.PutUint32(b[:], v)
	return netip.AddrFrom4(b)
}

// groups6 prints the groups of /proc/net/igmp6: the index, the name, the
// address and the count of the users.
func (n *netstat) groups6(text string, row func(link, refs, group string)) {
	num := 0
	for line := range strings.Lines(text) {
		num++
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		var a netip.Addr
		var err1, err2 error
		var refs int64
		if len(f) > 3 && len(f[2]) == 32 {
			var b [16]byte
			for i := range b {
				var v uint64
				if v, err1 = strconv.ParseUint(f[2][2*i:2*i+2], 16, 8); err1 != nil {
					break
				}
				b[i] = byte(v)
			}
			a = netip.AddrFrom16(b)
			refs, err2 = strconv.ParseInt(f[3], 10, 32)
		}
		if !a.IsValid() || err1 != nil || err2 != nil {
			n.warn("warning, got bogus igmp6 line %d.", num)
			continue
		}
		row(f[1], strconv.FormatInt(refs, 10), n.host(a))
	}
}
