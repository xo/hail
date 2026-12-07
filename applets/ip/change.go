package ip

import (
	"net"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// needDev is the error of a change without the argument dev.
func (c *cmd) needDev(status int) error {
	return c.fail(status, `Not enough information: "dev" argument is required.`)
}

// next returns the value after the argument a, or the error of a command
// line that is not complete.
func (c *cmd) next(args *[]string) (string, error) {
	if len(*args) == 0 {
		return "", c.incomplete()
	}
	v := (*args)[0]
	*args = (*args)[1:]
	return v, nil
}

// setLink runs ip link set.
func (c *cmd) setLink(args []string) error {
	var name string
	var ch applet.NetChange
	ch.Op = applet.NetSetLink
	for len(args) > 0 {
		a := args[0]
		args = args[1:]
		switch {
		case a == "up":
			ch.Set |= applet.SetUp
			ch.Link.Flags |= iffUp
		case a == "down":
			ch.Set |= applet.SetUp
			ch.Link.Flags &^= iffUp
		case a == "mtu":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			n, err := strconv.ParseUint(v, 0, 32)
			if err != nil {
				return c.invalid("Invalid \"mtu\" value\n", v)
			}
			ch.Set |= applet.SetMTU
			ch.Link.MTU = uint32(n)
		case matches(a, "txqueuelen"), a == "qlen", matches(a, "txqlen"):
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			n, err := strconv.ParseUint(v, 0, 32)
			if err != nil {
				return c.invalid("Invalid \"txqueuelen\" value\n", v)
			}
			ch.Set |= applet.SetTxQLen
			ch.Link.TxQLen = uint32(n)
		case a == "name":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			if v == "" || len(v) >= 16 {
				return c.fail(1, `Error: argument "%s" is wrong: "name" not a valid ifname`, v)
			}
			ch.Set |= applet.SetName
			ch.Link.Name = v
		case matches(a, "address"):
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			hw, err := net.ParseMAC(v)
			if err != nil {
				return c.fail(1, `"%s" is invalid lladdr.`, v)
			}
			ch.Set |= applet.SetAddr
			ch.Link.Addr = hw
		case a == "dev":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			if name != "" {
				return c.garbage("dev", v)
			}
			name = v
		default:
			if name != "" {
				return c.garbage("dev", a)
			}
			name = a
		}
	}
	if name == "" {
		return c.needDev(255)
	}
	l, err := c.device(name)
	if err != nil {
		return err
	}
	ch.Link.Index = l.Index
	if err := c.nc.Change(ch); err != nil {
		return c.netError(err)
	}
	return nil
}

// parseScope reads the name or the number of a scope.
func parseScope(s string) (uint8, bool) {
	for n, name := range scopes {
		if name == s {
			return n, true
		}
	}
	n, err := strconv.ParseUint(s, 0, 8)
	return uint8(n), err == nil
}

// changeAddr runs ip address add and ip address del.
func (c *cmd) changeAddr(args []string, op applet.NetOp) error {
	var a applet.Addr
	var dev string
	scopeSet := false
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "dev":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			dev = v
		case matches(arg, "peer"), matches(arg, "remote"):
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			p, _, ok := parseAddrPrefix(v)
			if !ok {
				return c.fail(1, `Error: any valid prefix is expected rather than "%s".`, v)
			}
			a.Peer = p
		case matches(arg, "broadcast"), arg == "brd":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			b, ok := parseHostAddr(v, 0)
			if !ok {
				return c.fail(1, `Error: any valid address is expected rather than "%s".`, v)
			}
			a.Broadcast = b
		case arg == "label":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			a.Label = v
		case arg == "scope":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			s, ok := parseScope(v)
			if !ok {
				return c.invalid(`invalid scope value.`, v)
			}
			a.Scope, scopeSet = s, true
		default:
			if arg == "local" {
				v, err := c.next(&args)
				if err != nil {
					return err
				}
				arg = v
			}
			if a.Local.IsValid() {
				return c.garbage("local", arg)
			}
			l, n, ok := parseAddrPrefix(arg)
			if !ok || c.o.family == afInet && !l.Is4() || c.o.family == afInet6 && !l.Is6() {
				return c.fail(1, `Error: any valid prefix is expected rather than "%s".`, arg)
			}
			a.Local, a.Prefix, a.Family = l, n, addrFamily(l)
		}
	}
	if dev == "" {
		return c.needDev(1)
	}
	if !a.Local.IsValid() {
		return c.fail(1, `Not enough information: "local" argument is required.`)
	}
	l, err := c.device(dev)
	if err != nil {
		return err
	}
	a.Index = l.Index
	if !scopeSet && a.Local.IsLoopback() {
		a.Scope = 254
	}
	if err := c.nc.Change(applet.NetChange{Op: op, Addr: a}); err != nil {
		return c.netError(err)
	}
	return nil
}

// changeRoute runs ip route add and ip route del.
func (c *cmd) changeRoute(args []string, op applet.NetOp) error {
	if len(args) == 0 {
		return c.objectUsage("route", "{ add | del } PREFIX [ via ADDR ] [ dev DEVICE ] ...")
	}
	r := applet.Route{Family: c.o.family, Protocol: rtprotBoot, Type: rtnUnicast, Table: tableMain}
	if r.Family == afPacket {
		r.Family = 0
	}
	if op == applet.NetDelRoute {
		r.Protocol, r.Scope = 0, 255
	}
	fam := func() string {
		if r.Family == afInet6 {
			return "inet6"
		}
		if r.Family == afInet {
			return "inet"
		}
		return "any valid"
	}
	dstSet, scopeSet := false, false
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "via":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			gw, ok := parseHostAddr(v, r.Family)
			if !ok {
				return c.fail(1, `Error: %s address is expected rather than "%s".`, fam(), v)
			}
			r.Gateway, r.Family = gw, addrFamily(gw)
		case arg == "dev", arg == "oif":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			l, err := c.device(v)
			if err != nil {
				return err
			}
			r.OutIndex = l.Index
		case arg == "src":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			s, ok := parseHostAddr(v, r.Family)
			if !ok {
				return c.fail(1, `Error: %s address is expected rather than "%s".`, fam(), v)
			}
			r.PrefSrc = s
		case arg == "metric", arg == "priority", arg == "preference":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			n, err := strconv.ParseUint(v, 0, 32)
			if err != nil {
				return c.invalid(`"metric" value is invalid`+"\n", v)
			}
			r.Metric, r.HasMetric = uint32(n), true
		case arg == "table":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			t, all, ok := parseTable(v)
			if !ok || all {
				return c.invalid("\"table\" value is invalid\n", v)
			}
			r.Table = t
		case matches(arg, "protocol"):
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			p, ok := parseProto(v)
			if !ok {
				return c.invalid("\"protocol\" value is invalid\n", v)
			}
			r.Protocol = p
		case arg == "scope":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			s, ok := parseScope(v)
			if !ok {
				return c.invalid(`invalid "scope" value`+"\n", v)
			}
			r.Scope, scopeSet = s, true
		default:
			if arg == "to" {
				v, err := c.next(&args)
				if err != nil {
					return err
				}
				arg = v
			}
			if dstSet {
				return c.garbage("to", arg)
			}
			if arg == "default" || arg == "all" || arg == "any" {
				dstSet = true
				continue
			}
			d, n, ok := parseAddrPrefix(arg)
			if !ok || r.Family != 0 && addrFamily(d) != r.Family {
				return c.fail(1, `Error: %s prefix is expected rather than "%s".`, fam(), arg)
			}
			r.Dst, r.DstLen, r.Family = d, n, addrFamily(d)
			dstSet = true
		}
	}
	if r.Family == 0 {
		r.Family = afInet
	}
	if op == applet.NetAddRoute && !scopeSet {
		if r.Gateway.IsValid() {
			r.Scope = 0
		} else {
			r.Scope = 253
		}
	}
	if err := c.nc.Change(applet.NetChange{Op: op, Route: r}); err != nil {
		return c.netError(err)
	}
	return nil
}

// parseProto reads the name or the number of a protocol of a route.
func parseProto(s string) (uint8, bool) {
	for n, name := range protos {
		if name == s {
			return n, true
		}
	}
	n, err := strconv.ParseUint(s, 0, 8)
	return uint8(n), err == nil
}

// changeNeighbor runs ip neigh add and ip neigh del.
func (c *cmd) changeNeighbor(args []string, op applet.NetOp) error {
	n := applet.Neighbor{State: nudPermanent}
	var dev string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "lladdr":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			hw, err := net.ParseMAC(v)
			if err != nil {
				return c.fail(1, `"%s" is invalid lladdr.`, v)
			}
			n.LLAddr = hw
		case arg == "dev":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			dev = v
		case arg == "nud":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			s, ok := parseNud(v)
			if !ok || s == 0xffff {
				return c.invalid("nud state is bad", v)
			}
			n.State = s
		case arg == "router":
			n.Flags |= 0x80
		case arg == "proxy":
			n.Flags |= 0x08
		default:
			if arg == "to" {
				v, err := c.next(&args)
				if err != nil {
					return err
				}
				arg = v
			}
			if n.Dst.IsValid() {
				return c.garbage("to", arg)
			}
			fam := c.o.family
			if fam == afPacket {
				fam = 0
			}
			d, ok := parseHostAddr(arg, fam)
			if !ok {
				return c.fail(1, `Error: any valid address is expected rather than "%s".`, arg)
			}
			n.Dst, n.Family = d, addrFamily(d)
		}
	}
	if !n.Dst.IsValid() || dev == "" {
		return c.fail(255, `Device and destination are required arguments.`)
	}
	l, err := c.device(dev)
	if err != nil {
		return err
	}
	n.Index = l.Index
	if err := c.nc.Change(applet.NetChange{Op: op, Neighbor: n}); err != nil {
		return c.netError(err)
	}
	return nil
}

// changeRule runs ip rule add and ip rule del.
func (c *cmd) changeRule(args []string, op applet.NetOp) error {
	r := applet.Rule{Family: c.o.family}
	if r.Family == afPacket {
		r.Family = 0
	}
	if op == applet.NetAddRule {
		r.Action, r.Table = frActToTbl, tableMain
	}
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "not":
			r.Flags |= fibRuleInvert
		case arg == "from", arg == "to":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			var p, n = r.Src, 0
			if v != "all" {
				a, l, ok := parseAddrPrefix(v)
				if !ok || r.Family != 0 && addrFamily(a) != r.Family {
					what := "any valid"
					if r.Family != 0 {
						what = family(r.Family)
					}
					return c.fail(1, `Error: %s prefix is expected rather than "%s".`, what, v)
				}
				p, n, r.Family = a, l, addrFamily(a)
			}
			if arg == "from" {
				r.Src, r.SrcLen = p, n
			} else {
				r.Dst, r.DstLen = p, n
			}
		case arg == "fwmark":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			m, mask, ok := parseMark(v)
			if !ok {
				return c.invalid(`fwmark value is invalid`+"\n", v)
			}
			r.Mark, r.HasMark = m, true
			if mask != nil {
				r.Mask, r.HasMask = *mask, true
			}
		case arg == "iif", arg == "dev":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			r.IIf = v
		case arg == "oif":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			r.OIf = v
		case matches(arg, "priority"), matches(arg, "preference"), arg == "order":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			n, err := strconv.ParseUint(v, 0, 32)
			if err != nil {
				return c.invalid(`preference value is invalid`+"\n", v)
			}
			r.Priority = uint32(n)
		case arg == "table", matches(arg, "lookup"):
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			t, all, ok := parseTable(v)
			if !ok || all {
				return c.invalid(`invalid table ID`+"\n", v)
			}
			r.Table, r.Action = t, frActToTbl
		case arg == "goto":
			v, err := c.next(&args)
			if err != nil {
				return err
			}
			n, err := strconv.ParseUint(v, 0, 32)
			if err != nil {
				return c.invalid(`invalid target`+"\n", v)
			}
			r.Goto, r.Action = uint32(n), frActGoto
		case arg == "blackhole":
			r.Action, r.Table = 6, 0
		case arg == "unreachable":
			r.Action, r.Table = 7, 0
		case arg == "prohibit":
			r.Action, r.Table = 8, 0
		case arg == "nop":
			r.Action, r.Table = 3, 0
		default:
			return c.fail(1, `Error: argument "%s" is wrong: Failed to parse rule type`, arg)
		}
	}
	if r.Family == 0 {
		r.Family = afInet
	}
	if err := c.nc.Change(applet.NetChange{Op: op, Rule: r}); err != nil {
		return c.netError(err)
	}
	return nil
}

// parseMark reads a mark of a rule, with an optional mask: 0x10/0xff.
func parseMark(s string) (mark uint32, mask *uint32, ok bool) {
	m, k, found := strings.Cut(s, "/")
	n, err := strconv.ParseUint(m, 0, 32)
	if err != nil {
		return 0, nil, false
	}
	if !found {
		return uint32(n), nil, true
	}
	km, err := strconv.ParseUint(k, 0, 32)
	if err != nil {
		return 0, nil, false
	}
	v := uint32(km)
	return uint32(n), &v, true
}
