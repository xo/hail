package applet

import (
	"net/netip"
	"slices"
)

// This file and the files btopstat_*.go hold the part Counters of the host:
// the counters of the disks and of the network interfaces, and what the
// machine says about its processors and its battery, for btop. The files
// btopstat_GOOS.go hold the calls of a system. The other files build on
// every system, so that their tests run on Linux.

// Counters reads the counters of the machine that a monitor shows over
// time. A system that lacks one of them fails with an error that wraps
// errors.ErrUnsupported.
type Counters interface {
	// Disks returns the counters of the disks and of their partitions.
	Disks() ([]DiskCounter, error)
	// Nets returns the counters of the network interfaces.
	Nets() ([]NetCounter, error)
	// Machine returns the name, the speed and the temperatures of the
	// processors, and the battery. What the system does not give is empty.
	Machine() (Machine, error)
}

// DiskCounter holds the counters of a disk or of a partition since the
// system started.
type DiskCounter struct {
	// Name is the name of the device without /dev/, such as sda1, or a
	// drive of Windows, such as C:.
	Name string
	// Read and Written count bytes.
	Read, Written uint64
	// Busy is how long the device had work, in nanoseconds.
	Busy uint64
}

// NetCounter holds the counters of a network interface since it started.
type NetCounter struct {
	Name string
	// Up is true for an interface that is on and has a carrier.
	Up bool
	// Loopback is true for the interface of the host itself.
	Loopback bool
	// Received and Sent count bytes.
	Received, Sent uint64
	// Addrs holds the addresses, those of IPv4 first.
	Addrs []netip.Addr
}

// Machine is what the machine says about its processors and its battery.
type Machine struct {
	// CPU is the name of the processors, such as "AMD Ryzen 9 7950X".
	CPU string
	// MHz holds the speed of each processor, or one speed for all.
	MHz []float64
	// Temps holds the temperatures.
	Temps []Temperature
	// Battery is the battery, or nil when there is none, or when the
	// system does not say.
	Battery *Battery
	// NoLoad says that the system has no load average, so that the numbers
	// in loadavg of Procs mean nothing.
	NoLoad bool
}

// Temperature is the temperature of a part of the machine.
type Temperature struct {
	// Sensor names the chip and the part, such as "coretemp/Package id 0".
	Sensor string
	// Core is the number of the core, or -1 for another part.
	Core int
	// Celsius is the temperature, and Critical the one at which the part
	// is too hot, or 0 when the system does not say.
	Celsius, Critical float64
}

// BatteryState says what a battery does.
type BatteryState int

// The states of a battery.
const (
	BatteryUnknown BatteryState = iota
	BatteryCharging
	BatteryDischarging
	BatteryFull
)

// Battery is a battery.
type Battery struct {
	Name  string
	State BatteryState
	// Percent is the charge, from 0 to 100.
	Percent float64
	// Seconds is the time until the battery is empty, or until it is full
	// while it charges, or 0 when it is not known.
	Seconds int64
	// Watts is the power that goes in or out, or 0 when it is not known.
	Watts float64
}

// The flags IFF_* of a link that [Link.Flags] holds, with the values that
// Linux, macOS and the BSD systems share.
const (
	flagUp       = 0x1
	flagLoopback = 0x8
	flagRunning  = 0x40
)

// netCounters returns the counters of the links that cfg lists.
func netCounters(cfg NetConfig) ([]NetCounter, error) {
	links, err := cfg.Dump(NetLinks, 0)
	if err != nil {
		return nil, err
	}
	// Links without addresses are better than no links.
	addrs := make(map[int][]netip.Addr)
	if objs, err := cfg.Dump(NetAddrs, 0); err == nil {
		for _, a := range objs.Addrs {
			addrs[a.Index] = append(addrs[a.Index], a.Local)
		}
	}
	nets := make([]NetCounter, 0, len(links.Links))
	for _, l := range links.Links {
		n := NetCounter{
			Name:     l.Name,
			Up:       l.Flags&(flagUp|flagRunning) == flagUp|flagRunning,
			Loopback: l.Flags&flagLoopback != 0,
			Addrs:    sortAddrs(addrs[l.Index]),
		}
		if l.Stats != nil {
			n.Received, n.Sent = l.Stats.RxBytes, l.Stats.TxBytes
		}
		nets = append(nets, n)
	}
	return nets, nil
}

// sortAddrs puts the addresses of IPv4 first, and those of one link last.
func sortAddrs(addrs []netip.Addr) []netip.Addr {
	rank := func(a netip.Addr) int {
		switch {
		case a.Unmap().Is4():
			return 0
		case !a.IsLinkLocalUnicast():
			return 1
		}
		return 2
	}
	slices.SortStableFunc(addrs, func(a, b netip.Addr) int { return rank(a) - rank(b) })
	return addrs
}
