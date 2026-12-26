package lscpu

import (
	"slices"
	"strings"
)

// unknown is the number of a thing that the system does not number.
const unknown = -1

// machine is what lscpu knows about a system.
type machine struct {
	arch      string
	modes     string
	addrSizes string
	bigEndian bool
	// present holds the processors, and online the ones that run. hasOnline
	// is false when the system does not say which ones run.
	present, online cpuSet
	hasOnline       bool
	types           []*cpuType
	cpus            []*cpu
	caches          []*cache
	nodes           []node
	// vulns holds the lines of the vulnerabilities: a name and a state.
	vulns [][2]string

	// boost and dispatching hold a word, or "".
	boost, dispatching string
	virtFeature        string
	hypervisorVendor   string
	virtType           string
	// cluster says that the groups of cores are clusters and not sockets.
	cluster                           bool
	biosVendor, biosModel, biosFamily string
}

// cpuType is a model of processor.
type cpuType struct {
	vendor, family, model, modelName string
	stepping, microcode, bogomips    string
	flags, isa, addrSizes            string
	// part is the number of the part of ARM, which tells two types apart.
	part                  string
	dynamicMHz, staticMHz string
	cpus                  []*cpu
	topo                  topology
	// speed holds the frequencies of a type outside Linux.
	speed *cpu
}

// topology holds the counts of a type.
type topology struct {
	known                          bool
	threads, cores, sockets, books int
	// drawers and the counts per drawer are those of the mainframes of IBM.
	drawers int
}

// cpu is a logical processor.
type cpu struct {
	id  int
	typ *cpuType
	// The logical numbers count from 0, and the raw numbers are those of
	// the system. Each is unknown when the system does not say.
	core, socket, book, drawer             int
	rawCore, rawSocket, rawBook, rawDrawer int
	// The frequencies in MHz, or 0. infoMHz is that of /proc/cpuinfo.
	curMHz, maxMHz, minMHz, infoMHz float32
	polarization, address           string
	configured                      string
	bogomips                        string
	present                         bool
}

// now returns the frequency of c at the moment, or 0.
func (c *cpu) now() float32 {
	if c.curMHz > 0 {
		return c.curMHz
	}
	return c.infoMHz
}

// cache is one cache of the system.
type cache struct {
	name        string
	level       int
	kind        string
	id          int
	size        uint64
	ways, sets  uint64
	line, lines uint64
	alloc       string
	write       string
	shared      cpuSet
	// count is the number of caches of this shape, when the system says
	// only how many there are.
	count uint64
}

// instances returns the number of caches that c stands for.
func (c *cache) instances() uint64 {
	return max(c.count, 1)
}

// node is a NUMA node.
type node struct {
	id   int
	cpus cpuSet
}

// cacheNames returns the names of the caches, in order.
func (m *machine) cacheNames() []string {
	var names []string
	for _, c := range m.caches {
		if !slices.Contains(names, c.name) {
			names = append(names, c.name)
		}
	}
	slices.Sort(names)
	return names
}

// cachesOf returns the caches of the name name.
func (m *machine) cachesOf(name string) []*cache {
	var list []*cache
	for _, c := range m.caches {
		if c.name == name {
			list = append(list, c)
		}
	}
	return list
}

// nodeOf returns the node of the processor id, or unknown.
func (m *machine) nodeOf(id int) int {
	for _, n := range m.nodes {
		if n.cpus.has(id) {
			return n.id
		}
	}
	return unknown
}

// typeOf returns the type of the system that has the vendor, the model, the
// part and the name of t, and adds t when there is none. A field that t or
// the type does not have fits every value. Two processors of one type can
// differ in the other fields. The first one gives them, except that the
// stepping is the last one in the order of text.
func (m *machine) typeOf(t *cpuType) *cpuType {
	fits := func(a, b string) bool { return a == b || a == "" || b == "" }
	for _, o := range m.types {
		if fits(o.vendor, t.vendor) && fits(o.model, t.model) && fits(o.part, t.part) && fits(o.modelName, t.modelName) {
			o.stepping = max(o.stepping, t.stepping)
			for _, f := range [][2]*string{{&o.vendor, &t.vendor}, {&o.model, &t.model}, {&o.part, &t.part}, {&o.modelName, &t.modelName}} {
				if *f[0] == "" {
					*f[0] = *f[1]
				}
			}
			return o
		}
	}
	m.types = append(m.types, t)
	return t
}

// sortTypes sorts the types by the vendor, the model and its name.
func (m *machine) sortTypes() {
	slices.SortStableFunc(m.types, func(a, b *cpuType) int {
		for _, p := range [][2]string{{a.vendor, b.vendor}, {a.part, b.part}, {a.model, b.model}, {a.modelName, b.modelName}} {
			if c := strings.Compare(p[0], p[1]); c != 0 {
				return c
			}
		}
		return 0
	})
}

// scaling returns the frequency of the processors of t now, as a percentage
// of their highest one. ok is false when the system does not say both.
func scaling(cpus []*cpu) (percent float64, ok bool) {
	var cur, top float64
	for _, c := range cpus {
		if now := c.now(); c.present && now > 0 && c.maxMHz > 0 {
			cur += float64(now)
			top += float64(c.maxMHz)
		}
	}
	if top == 0 {
		return 0, false
	}
	return 100 * cur / top, true
}

// frequencies returns the highest and the lowest frequency of cpus.
func frequencies(cpus []*cpu) (top, low float32) {
	for _, c := range cpus {
		if !c.present {
			continue
		}
		top = max(top, c.maxMHz)
		if c.minMHz > 0 && (low == 0 || c.minMHz < low) {
			low = c.minMHz
		}
	}
	return top, low
}
