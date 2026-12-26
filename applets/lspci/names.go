package lspci

import (
	"fmt"

	"github.com/xo/hail/applets/internal/sysdev"
)

// ids gives the names of devices, from the list pci.ids, or their numbers.
type ids struct {
	list *sysdev.List
	// numeric is the count of -n: 1 shows only numbers, and more shows both.
	numeric int
}

// hex4 returns the four digits of n.
func hex4(n uint32) string { return fmt.Sprintf("%04x", n) }

// one joins the name and the number of one thing. unknown stands for a name
// that the list does not have.
func (n ids) one(name, unknown, id string) string {
	switch {
	case n.numeric == 1:
		return id
	case n.numeric > 1:
		if name == "" {
			name = unknown
		}
		return name + " [" + id + "]"
	case name == "":
		return unknown + " " + id
	}
	return name
}

// pair joins the names and the numbers of a maker and of its device.
func (n ids) pair(maker, dev, id string) string {
	numbers, start := id, ""
	if n.numeric > 1 {
		numbers = "[" + id + "]"
	}
	if maker != "" {
		start = maker + " "
	}
	switch {
	case n.numeric == 1:
		return id
	case dev != "" && n.numeric > 1:
		return start + dev + " " + numbers
	case dev != "":
		return start + dev
	case maker != "" && n.numeric == 0:
		return start + "Device " + id[5:]
	}
	return start + "Device " + numbers
}

// class returns the name of the class c, which holds the subclass in its low
// byte.
func (n ids) class(c uint32) string {
	key, id := fmt.Sprintf("C %02x", c>>8), hex4(c)
	name := n.list.Name(key, fmt.Sprintf("%02x", c&0xff))
	if name == "" && n.numeric != 1 {
		if name = n.list.Name(key); name != "" {
			return name + " [" + id + "]"
		}
	}
	return n.one(name, "Class", id)
}

// progIf returns the name of the programming interface p of the class c, or
// "".
func (n ids) progIf(c, p uint32) string {
	return n.list.Name(fmt.Sprintf("C %02x", c>>8), fmt.Sprintf("%02x", c&0xff), fmt.Sprintf("%02x", p))
}

// devicePair returns the maker and the name of the device d.
func (n ids) devicePair(d *device) string {
	v, dev := hex4(d.vendor), hex4(d.device)
	return n.pair(n.list.Name(v), n.list.Name(v, dev), v+":"+dev)
}

// subsystemPair returns the maker and the name of the card of the device d.
func (n ids) subsystemPair(d *device, vendor, dev uint32) string {
	return n.pair(n.list.Name(hex4(vendor)), n.subsystem(d, vendor, dev), hex4(vendor)+":"+hex4(dev))
}

// subsystem returns the name of the card with the numbers vendor and dev,
// which is below the device, or in a part of its own. A card with the numbers
// of the device has the name of the device.
func (n ids) subsystem(d *device, vendor, dev uint32) string {
	v, s := hex4(vendor), hex4(dev)
	name := n.list.Name(hex4(d.vendor), hex4(d.device), v+" "+s)
	if name == "" {
		name = n.list.Name("S "+v, s)
	}
	if name == "" && vendor == d.vendor && dev == d.device {
		name = n.list.Name(v, s)
	}
	return name
}
