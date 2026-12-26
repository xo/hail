package lscpu

import (
	"slices"

	"github.com/xo/hail/applet"
)

// hostMachine returns the machine that info describes, for a system without
// the files of Linux. What the system does not say stays unknown, and has no
// line in the summary.
func hostMachine(inv *applet.Invocation, info applet.CPUInfo) *machine {
	m := &machine{
		modes: info.Modes, addrSizes: info.AddressSizes, virtFeature: info.Virtualization,
		hasOnline: info.Online != nil,
	}
	if inv.Host.System != nil {
		if u, err := inv.Host.System.Uname(); err == nil {
			m.arch = u.Machine
		}
	}
	for _, id := range info.Online {
		m.online.add(id)
	}
	for _, k := range info.Kinds {
		t := &cpuType{
			vendor: info.Vendor, family: info.Family, model: info.Model, stepping: info.Stepping,
			microcode: info.Microcode, modelName: k.Name,
			topo: topology{known: k.Threads > 0 && k.Cores > 0 && k.Sockets > 0, threads: k.Threads, cores: k.Cores, sockets: k.Sockets},
			// The frequencies of the kind stand for those of its
			// processors.
			speed: &cpu{curMHz: float32(k.MHz), maxMHz: float32(k.MaxMHz), minMHz: float32(k.MinMHz)},
		}
		m.types = append(m.types, t)
	}
	places := info.CPUs
	if places == nil {
		for id := range info.Count {
			kind := unknown
			if len(info.Kinds) == 1 {
				kind = 0
			}
			places = append(places, applet.LogicalCPU{ID: id, Kind: kind, Core: unknown, Package: unknown, Node: unknown})
		}
	}
	for _, l := range places {
		if l.ID < 0 || l.ID >= maxCPUs {
			continue
		}
		c := &cpu{
			id: l.ID, present: true, core: l.Core, rawCore: l.Core, socket: l.Package, rawSocket: l.Package,
			book: unknown, rawBook: unknown, drawer: unknown, rawDrawer: unknown,
		}
		if l.Kind >= 0 && l.Kind < len(m.types) {
			c.typ = m.types[l.Kind]
			c.curMHz, c.maxMHz, c.minMHz = c.typ.speed.curMHz, c.typ.speed.maxMHz, c.typ.speed.minMHz
			c.typ.cpus = append(c.typ.cpus, c)
		}
		m.present.add(l.ID)
		m.cpus = append(m.cpus, c)
		if l.Node >= 0 {
			m.addToNode(l.Node, l.ID)
		}
	}
	for _, k := range info.Caches {
		c := &cache{
			name: cacheName(k.Level, k.Type), level: k.Level, kind: k.Type, id: unknown,
			size: k.Size, ways: k.Ways, sets: k.Sets, line: k.Line, count: uint64(max(k.Count, 1)),
		}
		for _, id := range k.CPUs {
			c.shared.add(id)
		}
		m.caches = append(m.caches, c)
	}
	if inv.Host.CPUs != nil {
		if s := inv.Host.CPUs.Hypervisor(); hypervisors[s] != "" {
			m.hypervisorVendor, m.virtType = hypervisors[s], virtFull
		}
	}
	return m
}

// addToNode adds the processor id to the node n.
func (m *machine) addToNode(n, id int) {
	i := slices.IndexFunc(m.nodes, func(o node) bool { return o.id == n })
	if i < 0 {
		m.nodes = append(m.nodes, node{id: n})
		slices.SortFunc(m.nodes, func(a, b node) int { return a.id - b.id })
		i = slices.IndexFunc(m.nodes, func(o node) bool { return o.id == n })
	}
	m.nodes[i].cpus.add(id)
}
