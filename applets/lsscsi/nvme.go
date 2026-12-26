package lsscsi

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// controller is a controller of NVMe.
type controller struct {
	number, id int
	dir        string
}

// numberAfter returns the number after prefix in s, and what follows it.
func numberAfter(s, prefix string) (n int, rest string, ok bool) {
	s, ok = strings.CutPrefix(s, prefix)
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	v, err := strconv.ParseUint(s[:end], 10, 31)
	return int(v), s[end:], ok && err == nil
}

// showNVMe writes the controllers of NVMe, or their namespaces.
func (l *lister) showNVMe(ctx context.Context) {
	names, _ := l.sys.Names("/class/nvme")
	var list []controller
	for _, name := range names[:min(len(names), maxDevices)] {
		if n, rest, ok := numberAfter(name, "nvme"); ok && rest == "" {
			c := controller{number: n, dir: "/class/nvme/" + name}
			id, _ := l.sys.Uint(c.dir+"/cntlid", 10)
			c.id = int(id & 0xffff)
			list = append(list, c)
		}
	}
	slices.SortFunc(list, func(a, b controller) int { return a.number - b.number })
	for _, c := range list {
		switch {
		case ctx.Err() != nil:
			return
		case l.hosts:
			f := l.filter
			f.target, f.lun = nil, nil
			if f.keep(address{host: nvmeHost, channel: c.number}) {
				l.controller(c)
			}
		default:
			l.namespaces(ctx, c)
		}
	}
}

// controller writes a controller.
func (l *lister) controller(c controller) {
	l.printf("[N:%d]  ", c.number)
	name, dev := l.node(c.dir)
	l.printf("%-9s", name)
	if l.numbers && dev != "" {
		l.printf(" [%s]", dev)
	}
	trimmed := func(name string) string { return strings.TrimSpace(l.valueOr(c.dir+"/"+name, "?")) }
	switch {
	case l.transport:
		l.printf("    %s", l.nvmeLink(c))
	case l.wwn:
		l.printf("   %s", l.valueOr(c.dir+"/subsysnqn", "?"))
	case l.long == 0 && !l.brief:
		l.printf("  %-32s  %-18s  %-8s", trimmed("model"), trimmed("serial"), cut(trimmed("firmware_rev"), 8))
	}
	l.printf("\n")
	if l.long > 0 && !l.transport {
		if l.long >= 3 {
			for _, name := range []string{"cntlid", "state", "firmware_rev"} {
				l.printf("  %s=%s\n", name, l.valueOr(c.dir+"/"+name, "?"))
			}
			l.printf("  model=%s\n  serial=%s\n", trimmed("model"), trimmed("serial"))
		} else {
			l.printf("  cntlid=%s  state=%s  firmware_rev=%s\n", l.valueOr(c.dir+"/cntlid", "?"), l.valueOr(c.dir+"/state", "?"), l.valueOr(c.dir+"/firmware_rev", "?"))
			if l.long == 2 {
				l.printf("  model=%s  serial=%s\n", trimmed("model"), trimmed("serial"))
			}
		}
	}
	if l.verbose > 0 {
		l.printf("  dir: %s\n  device dir: %s\n", l.sys.At(c.dir), l.sys.Real(c.dir+"/device"))
	}
}

// nvmeLink returns how a controller is connected.
func (l *lister) nvmeLink(c controller) string {
	kind := l.valueOr(c.dir+"/transport", "transport?")
	if kind != "pcie" {
		return kind
	}
	return fmt.Sprintf("pcie %s:%s", l.valueOr(c.dir+"/device/subsystem_vendor", "?"), l.valueOr(c.dir+"/device/subsystem_device", "?"))
}

// namespaces writes the namespaces of a controller.
func (l *lister) namespaces(ctx context.Context, c controller) {
	prefix := fmt.Sprintf("nvme%dn", c.number)
	names, _ := l.sys.Names(c.dir)
	var devs []*device
	for _, name := range names[:min(len(names), maxDevices)] {
		n, rest, ok := numberAfter(name, prefix)
		if !ok || rest != "" {
			continue
		}
		d := &device{address: address{host: nvmeHost, channel: c.number, target: c.id, lun: uint64(n)}, dir: c.dir + "/" + name}
		d.block = d.dir
		if l.filter.keep(d.address) {
			devs = append(devs, d)
		}
	}
	slices.SortFunc(devs, func(a, b *device) int { return a.compare(b.address) })
	for _, d := range devs {
		if ctx.Err() != nil {
			return
		}
		l.namespace(c, d)
	}
}

// namespace writes a namespace.
func (l *lister) namespace(c controller, d *device) {
	l.printf("%s", l.tupleText(d.address))
	if !l.brief || l.pdt {
		if l.verbose > 0 && !l.pdt {
			l.printf("dsk/nvm ")
		} else {
			l.printf("%s", l.kindText(0))
		}
	}
	wwid := l.valueOr(d.dir+"/wwid", "wwid?")
	switch {
	case l.unit > 0:
		if l.unit < 4 {
			wwid = strings.TrimPrefix(wwid, "eui.")
		}
		l.printf("%-41s  ", wwid)
	case l.transport:
		l.printf("%-41s  ", l.nvmeLink(c))
	case !l.brief:
		model := strings.TrimSpace(l.valueOr(c.dir+"/model", "?"))
		l.printf("%-41s  ", fmt.Sprintf("%s__%d", model, d.lun))
	}
	if l.wwn {
		l.printf("%-41s  ", l.valueOr(d.dir+"/wwid", "wwid?"))
	}
	l.nodeColumn(d.block, "", " ")
	if l.generic {
		l.printf("  %-9s", "-")
	}
	l.sizeColumn(d.block, 0)
	l.printf("\n")
	l.namespaceDetails(d)
	if l.verbose > 0 {
		l.printf("  dir: %s  [%s]\n", l.sys.At(d.dir), l.sys.Real(d.dir))
	}
}

// namespaceDetails writes what -l, -ll and -L add to a namespace.
func (l *lister) namespaceDetails(d *device) {
	if l.long == 0 {
		return
	}
	groups := [][]string{
		{"capability", "ext_range", "hidden", "nsid", "range", "removable"},
		{"nr_requests", "read_ahead_kb", "write_cache"},
		{"logical_block_size", "physical_block_size"},
	}
	for i, names := range groups {
		if i > 0 && l.long < 2 {
			return
		}
		dir := d.dir
		if i > 0 {
			dir += "/queue"
		}
		for j, name := range names {
			l.printf("  %s=%s", name, l.valueOr(dir+"/"+name, "?"))
			if l.long > 2 || j == len(names)-1 {
				l.printf("\n")
			}
		}
	}
}
