package lsusb

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// maxDepth is more than the depth of a tree of USB, which has at most seven
// levels.
const maxDepth = 32

// tree holds the devices below each device.
type tree struct {
	*lister
	// below holds the devices by the bus and the way to the hub that they
	// are on.
	below map[hub][]*device
}

// hub is a hub on a bus.
type hub struct {
	bus  int
	path string
}

// showTree writes the devices as a tree. The options that choose devices
// have no effect, as in the reference. A system that does not tell the hubs
// has no tree.
func (l *lister) showTree(ctx context.Context, devs []*device) error {
	t := &tree{lister: l, below: make(map[hub][]*device)}
	for _, d := range devs {
		if d.isRoot() {
			continue
		}
		if d.path == "" {
			return errors.New("the system does not tell which hub a device is on")
		}
		at := hub{d.bus, "0"}
		if i := strings.LastIndexByte(d.path, '.'); i >= 0 {
			at.path = d.path[:i]
		}
		t.below[at] = append(t.below[at], d)
	}
	for _, list := range t.below {
		slices.SortStableFunc(list, func(a, b *device) int { return cmp.Compare(a.port(), b.port()) })
	}
	for _, d := range devs {
		if ctx.Err() != nil {
			return nil
		}
		if d.isRoot() {
			l.printf("/:  Bus %03d.Port 001: Dev %03d, Class=root_hub, Driver=%s%s, %s\n", d.bus, d.address, d.driver, d.hubPorts(), d.pace())
			t.more(d, 4)
			t.branch(d, 1)
		}
	}
	return nil
}

// port returns the number of the port that d is on.
func (d *device) port() int {
	n, _ := strconv.Atoi(d.path[strings.LastIndexByte(d.path, '.')+1:])
	return n
}

// hubPorts returns the number of ports of a hub, such as "/4p".
func (d *device) hubPorts() string {
	if d.ports == 0 {
		return ""
	}
	return fmt.Sprintf("/%dp", d.ports)
}

// pace returns the speed and the lanes.
func (d *device) pace() string {
	if d.speed == "" {
		return "unknown speed"
	}
	if d.lanes > 1 {
		return fmt.Sprintf("%sM/x%d", d.speed, d.lanes)
	}
	return d.speed + "M"
}

// branch writes the devices on the hub d, at the level depth.
func (t *tree) branch(d *device, depth int) {
	if depth > maxDepth {
		return
	}
	in := 4 * depth
	for _, c := range t.below[hub{d.bus, d.path}] {
		if len(c.interfaces) == 0 {
			t.printf("%*s|__ Port %03d: Dev %03d, %s\n", in, "", c.port(), c.address, c.pace())
			t.more(c, in+4)
		}
		for _, i := range c.interfaces {
			class, _, _ := (&printer{list: t.list}).class(i.class, 0, 0)
			driver := i.driver
			if driver == "" {
				driver = "[none]"
			}
			t.printf("%*s|__ Port %03d: Dev %03d, If %d, Class=%s, Driver=%s%s, %s\n", in, "", c.port(), c.address, i.number, class, driver, c.hubPorts(), c.pace())
			t.more(c, in+4)
		}
		t.branch(c, depth+1)
	}
}

// more writes what -v adds to a device of the tree.
func (t *tree) more(d *device, in int) {
	if t.verbosity > 0 && d.address != 0 {
		vendor, product := hex4(d.vendor), hex4(d.product)
		t.printf("%*sID %s:%s %s %s\n", in, "", vendor, product, d.vendorName(t.list), d.productName(t.list))
	}
	if t.verbosity > 1 && d.file != "" {
		t.printf("%*s%s  /dev/bus/usb/%03d/%03d\n", in, "", d.file, d.bus, d.address)
	}
}
