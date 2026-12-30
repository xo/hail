package lscpu

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/smartcols"
)

// column is a column of the tables of -e, -p and -C.
type column struct {
	name string
	kind smartcols.Kind
	// right aligns the values to the right.
	right bool
	help  string
}

// typeName returns the type of c, as -H writes it.
func (c *column) typeName() string {
	if c.kind == smartcols.Number {
		return "<integer>"
	}
	return "<string>"
}

// cpuColumns holds the columns of -e and -p, in the order of util-linux.
var cpuColumns = []column{
	{name: "BOGOMIPS", kind: smartcols.Number, right: true, help: "a rough speed that the kernel measured"},
	{name: "CPU", kind: smartcols.Number, right: true, help: "number of the CPU"},
	{name: "CORE", kind: smartcols.Number, right: true, help: "number of the core"},
	{name: "SOCKET", kind: smartcols.Number, right: true, help: "number of the socket"},
	{name: "CLUSTER", kind: smartcols.Number, right: true, help: "number of the cluster"},
	{name: "NODE", kind: smartcols.Number, right: true, help: "number of the NUMA node"},
	{name: "BOOK", kind: smartcols.Number, right: true, help: "number of the book"},
	{name: "DRAWER", right: true, help: "number of the drawer"},
	{name: "CACHE", help: "numbers of the caches of the CPU"},
	{name: "POLARIZATION", help: "how the hypervisor dispatches the CPU"},
	{name: "ADDRESS", help: "address of the CPU in the hardware"},
	{name: "CONFIGURED", kind: smartcols.Bool, help: "whether the hypervisor gives the CPU"},
	{name: "ONLINE", kind: smartcols.Bool, right: true, help: "whether the system uses the CPU"},
	{name: "MICROCODE", help: "version of the microcode"},
	{name: "MHZ", kind: smartcols.Number, right: true, help: "speed of the CPU now, in MHz"},
	{name: "SCALMHZ%", right: true, help: "speed now, as a part of the highest one"},
	{name: "MAXMHZ", kind: smartcols.Number, right: true, help: "highest speed, in MHz"},
	{name: "MINMHZ", kind: smartcols.Number, right: true, help: "lowest speed, in MHz"},
	{name: "MODELNAME", help: "name of the model"},
}

// cacheColumns holds the columns of -C, in the order of util-linux.
var cacheColumns = []column{
	{name: "ALL-SIZE", right: true, help: "size of all caches of this name"},
	{name: "LEVEL", kind: smartcols.Number, right: true, help: "level of the cache"},
	{name: "NAME", help: "name of the cache"},
	{name: "ONE-SIZE", right: true, help: "size of one cache"},
	{name: "TYPE", help: "what the cache holds"},
	{name: "WAYS", kind: smartcols.Number, right: true, help: "places in the cache for one address"},
	{name: "ALLOC-POLICY", help: "when the cache takes data"},
	{name: "WRITE-POLICY", help: "when the cache writes data"},
	{name: "PHY-LINE", kind: smartcols.Number, right: true, help: "lines of the cache for each tag"},
	{name: "SETS", kind: smartcols.Number, right: true, help: "sets of lines in the cache"},
	{name: "COHERENCY-SIZE", kind: smartcols.Number, right: true, help: "bytes of a line of the cache"},
}

// columnID returns the index of the column name of list, or -1. The case of
// the letters does not count.
func columnID(list []column, name string) int {
	return slices.IndexFunc(list, func(c column) bool { return strings.EqualFold(c.name, name) })
}

// columnIDs returns the columns names of list.
func columnIDs(list []column, names ...string) []int {
	ids := make([]int, len(names))
	for i, n := range names {
		ids[i] = columnID(list, n)
	}
	return ids
}

// form is how a value of a table is written.
type form int

const (
	// formTable is a table for people, with - for a value that is not known.
	formTable form = iota
	// formParse is the output of -p, where such a value is empty.
	formParse
	// formJSON is a table in JSON, and has - too.
	formJSON
)

// defaultCPUColumns returns the columns of -e: those that the system says
// something about.
func (m *machine) defaultCPUColumns() []int {
	any := func(f func(*cpu) bool) bool { return slices.ContainsFunc(m.cpus, f) }
	names := []string{"CPU"}
	add := func(name string, ok bool) {
		if ok {
			names = append(names, name)
		}
	}
	add("NODE", len(m.nodes) > 0)
	add("DRAWER", any(func(c *cpu) bool { return c.drawer != unknown }))
	add("BOOK", any(func(c *cpu) bool { return c.book != unknown }))
	add("SOCKET", !m.cluster && any(func(c *cpu) bool { return c.socket != unknown }))
	add("CLUSTER", m.cluster && any(func(c *cpu) bool { return c.socket != unknown }))
	add("CORE", any(func(c *cpu) bool { return c.core != unknown }))
	add("CACHE", slices.ContainsFunc(m.caches, func(c *cache) bool { return c.shared != nil || c.count == 0 }))
	add("ONLINE", m.hasOnline)
	add("CONFIGURED", any(func(c *cpu) bool { return c.configured != "" }))
	add("POLARIZATION", any(func(c *cpu) bool { return c.polarization != "" }))
	add("ADDRESS", any(func(c *cpu) bool { return c.address != "" }))
	add("MAXMHZ", any(func(c *cpu) bool { return c.maxMHz > 0 }))
	add("MINMHZ", any(func(c *cpu) bool { return c.minMHz > 0 }))
	add("MHZ", any(func(c *cpu) bool { return c.curMHz > 0 }))
	return columnIDs(cpuColumns, names...)
}

// heading returns the heading of the column id of cpuColumns. The names of
// the caches are the heading of the column CACHE, with sep between them.
func (m *machine) heading(id int, sep string) string {
	c := cpuColumns[id]
	if names := m.cacheNames(); c.name == "CACHE" && len(names) > 0 {
		return strings.Join(names, sep)
	}
	return c.name
}

// parseHeading returns the heading of the column id for -p, whose first
// letter is large and whose other letters are small in the most columns.
func (m *machine) parseHeading(id int, sep string) string {
	switch n := m.heading(id, sep); n {
	case "CPU", "BOGOMIPS", "DRAWER", "SCALMHZ%":
		return n
	case "CACHE":
		return "Cache"
	default:
		if cpuColumns[id].name == "CACHE" {
			return n
		}
		return n[:1] + strings.ToLower(n[1:])
	}
}

// id returns the number logical, or raw with -y.
func (o *options) id(logical, raw int) string {
	if o.physical {
		logical = raw
	}
	if logical == unknown {
		return ""
	}
	return strconv.Itoa(logical)
}

// mhz returns the frequency n, or "" when it is not known.
func (o *options) mhz(n float32) string {
	if n <= 0 {
		return ""
	}
	return o.numbers.Fixed(float64(n), 4)
}

// cpuValue returns the value of the column id for the processor c, or "" when
// it is not known.
func (m *machine) cpuValue(o *options, c *cpu, id int, f form) string {
	switch cpuColumns[id].name {
	case "BOGOMIPS":
		text := c.bogomips
		if text == "" && c.typ != nil {
			text = c.typ.bogomips
		}
		if text != "" {
			return o.numbers.Fixed(number(text), 2)
		}
	case "CPU":
		return strconv.Itoa(c.id)
	case "CORE":
		return o.id(c.core, c.rawCore)
	case "SOCKET":
		if !m.cluster {
			return o.id(c.socket, c.rawSocket)
		}
	case "CLUSTER":
		if m.cluster {
			return o.id(c.socket, c.rawSocket)
		}
	case "NODE":
		return o.id(m.nodeOf(c.id), m.nodeOf(c.id))
	case "BOOK":
		return o.id(c.book, c.rawBook)
	case "DRAWER":
		return o.id(c.drawer, c.rawDrawer)
	case "CACHE":
		return m.cacheValue(c, ":")
	case "POLARIZATION":
		return polarization(c.polarization, f)
	case "ADDRESS":
		return c.address
	case "CONFIGURED":
		if c.configured != "" {
			return yes(c.configured != "0", f)
		}
	case "ONLINE":
		if m.hasOnline {
			return yes(m.online.has(c.id), f)
		}
	case "MICROCODE":
		if c.typ != nil {
			return c.typ.microcode
		}
	case "MHZ":
		return o.mhz(c.now())
	case "SCALMHZ%":
		if p, ok := scaling([]*cpu{c}); ok {
			return fmt.Sprintf("%.0f%%", p)
		}
	case "MAXMHZ":
		return o.mhz(c.maxMHz)
	case "MINMHZ":
		return o.mhz(c.minMHz)
	case "MODELNAME":
		if c.typ != nil {
			return c.typ.modelName
		}
	}
	return ""
}

// yes returns the word for b.
func yes(b bool, f form) string {
	switch {
	case b && f == formTable:
		return "yes"
	case f == formTable:
		return "no"
	case b:
		return "Y"
	}
	return "N"
}

// polarization returns the word s of the kernel for the form f.
func polarization(s string, f form) string {
	long, short := "", "U"
	switch s {
	case "horizontal":
		long, short = s, "H"
	case "vertical:low":
		long, short = "vert-low", "VL"
	case "vertical:medium":
		long, short = "vert-medium", "VM"
	case "vertical:high":
		long, short = "vert-high", "VH"
	}
	if f == formParse {
		return short
	}
	return long
}

// cacheValue returns the numbers of the caches of c, with sep between them,
// and leaves out a cache that c does not have.
func (m *machine) cacheValue(c *cpu, sep string) string {
	var values []string
	for _, name := range m.cacheNames() {
		for n, k := range m.cachesOf(name) {
			if !k.shared.has(c.id) {
				continue
			}
			if k.id != unknown {
				n = k.id
			}
			values = append(values, strconv.Itoa(n))
			break
		}
	}
	return strings.Join(values, sep)
}

// defaultCacheColumns holds the columns of -C.
var defaultCacheColumns = columnIDs(cacheColumns, "NAME", "ONE-SIZE", "ALL-SIZE", "WAYS", "TYPE", "LEVEL", "SETS", "PHY-LINE", "COHERENCY-SIZE")

// sum returns the size of the caches list together.
func sum(list []*cache) uint64 {
	var n uint64
	for _, c := range list {
		n += c.size * c.instances()
	}
	return n
}

// cacheColumnValue returns the value of the column id for the caches list,
// which have one name.
func (o *options) cacheColumnValue(list []*cache, id int) string {
	size := func(n uint64) string {
		switch {
		case n == 0:
			return ""
		case o.bytes:
			return strconv.FormatUint(n, 10)
		}
		return o.numbers.Swap(smartcols.Size(n))
	}
	count := func(n uint64) string {
		if n == 0 {
			return ""
		}
		return strconv.FormatUint(n, 10)
	}
	c := list[0]
	switch cacheColumns[id].name {
	case "NAME":
		return c.name
	case "ONE-SIZE":
		return size(c.size)
	case "ALL-SIZE":
		return size(sum(list))
	case "WAYS":
		return count(c.ways)
	case "TYPE":
		return c.kind
	case "LEVEL":
		return count(uint64(max(c.level, 0)))
	case "ALLOC-POLICY":
		return c.alloc
	case "WRITE-POLICY":
		return c.write
	case "PHY-LINE":
		return count(c.lines)
	case "SETS":
		return count(c.sets)
	case "COHERENCY-SIZE":
		return count(c.line)
	}
	return ""
}
