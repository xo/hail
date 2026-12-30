package lscpu

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/smartcols"
)

// summary builds the lines of the default output.
type summary struct {
	o    *options
	rows []*smartcols.Row
	// open holds the last row of each level.
	open []*smartcols.Row
}

// add adds the line name with the value value at the level level. Without
// --hierarchic, every line is at the level 0.
func (s *summary) add(level int, name, value string) {
	r := &smartcols.Row{Cells: []string{name, value}}
	if !s.o.tree {
		level = 0
	}
	level = min(level, len(s.open))
	if level == 0 {
		s.rows = append(s.rows, r)
	} else {
		up := s.open[level-1]
		up.Kids = append(up.Kids, r)
	}
	s.open = append(s.open[:level], r)
}

// text adds a line as add does, but only when the value is not empty.
func (s *summary) text(level int, name, value string) {
	if value != "" {
		s.add(level, name, value)
	}
}

// number adds a line with a number.
func (s *summary) number(level int, name string, n int) {
	s.add(level, name, strconv.Itoa(n))
}

// section starts a section that only --hierarchic shows, and returns the
// level of its lines.
func (s *summary) section(name string) int {
	if s.o.tree {
		s.add(0, name, "")
		return 1
	}
	return 0
}

// cpus adds a line with a set of processors.
func (s *summary) cpus(level int, name string, set cpuSet) {
	if s.o.hex {
		s.add(level, name, set.mask())
	} else {
		s.add(level, name, set.list())
	}
}

// summary returns the lines of the default output.
func (m *machine) summary(o *options) []*smartcols.Row {
	s := &summary{o: o}
	s.text(0, "Architecture:", m.arch)
	s.text(1, "CPU op-mode(s):", m.modes)
	s.text(1, "Address sizes:", m.addrSizes)
	if m.bigEndian {
		s.add(1, "Byte Order:", "Big Endian")
	} else {
		s.add(1, "Byte Order:", "Little Endian")
	}
	s.number(0, "CPU(s):", m.present.count())
	form := "list"
	if o.hex {
		form = "mask"
	}
	if m.hasOnline {
		s.cpus(1, "On-line CPU(s) "+form+":", m.online)
		var off cpuSet
		for _, c := range m.cpus {
			if c.present && !m.online.has(c.id) {
				off.add(c.id)
			}
		}
		if m.online.count() != m.present.count() {
			s.cpus(1, "Off-line CPU(s) "+form+":", off)
		}
	}
	level := 0
	if len(m.types) > 0 && m.types[0].vendor != "" {
		s.add(0, "Vendor ID:", m.types[0].vendor)
		level = 1
	}
	s.text(level, "BIOS Vendor ID:", m.biosVendor)
	for _, t := range m.types {
		m.typeLines(s, level, t)
	}
	if m.virtFeature != "" || m.hypervisorVendor != "" {
		level := s.section("Virtualization features:")
		s.text(level, "Virtualization:", m.virtFeature)
		s.text(level, "Hypervisor vendor:", m.hypervisorVendor)
		s.text(level, "Virtualization type:", m.virtType)
	}
	m.cacheLines(s)
	if len(m.nodes) > 0 {
		level := s.section("NUMA:")
		s.number(level, "NUMA node(s):", len(m.nodes))
		for _, n := range m.nodes {
			s.cpus(level, "NUMA node"+strconv.Itoa(n.id)+" CPU(s):", n.cpus)
		}
	}
	if len(m.vulns) > 0 {
		level := s.section("Vulnerabilities:")
		for _, v := range m.vulns {
			if o.tree {
				s.add(level, v[0]+":", v[1])
			} else {
				s.add(level, "Vulnerability "+v[0]+":", v[1])
			}
		}
	}
	return s.rows
}

// typeLines adds the lines of the type t at the level level.
func (m *machine) typeLines(s *summary, level int, t *cpuType) {
	name := t.modelName
	if name == "" {
		name = "-"
	}
	s.add(level, "Model name:", name)
	level++
	s.text(level, "BIOS Model name:", m.biosModel)
	s.text(level, "BIOS CPU family:", m.biosFamily)
	s.text(level, "CPU family:", t.family)
	s.text(level, "Model:", t.model)
	if t.topo.known {
		s.number(level, "Thread(s) per core:", t.topo.threads)
		if m.cluster {
			s.number(level, "Core(s) per cluster:", t.topo.cores)
		} else {
			s.number(level, "Core(s) per socket:", t.topo.cores)
		}
		switch {
		case t.topo.books > 0:
			s.number(level, "Socket(s) per book:", t.topo.sockets)
			if t.topo.drawers > 0 {
				s.number(level, "Book(s) per drawer:", t.topo.books)
				s.number(level, "Drawer(s):", t.topo.drawers)
			} else {
				s.number(level, "Book(s):", t.topo.books)
			}
		case m.cluster:
			s.add(level, "Socket(s):", "-")
			s.number(level, "Cluster(s):", t.topo.sockets)
		default:
			s.number(level, "Socket(s):", t.topo.sockets)
		}
	}
	s.text(level, "Stepping:", t.stepping)
	s.text(level, "Microcode version:", t.microcode)
	s.text(level, "Frequency boost:", m.boost)
	s.text(level, "CPU dynamic MHz:", t.dynamicMHz)
	s.text(level, "CPU static MHz:", t.staticMHz)
	if p, ok := scaling(t.cpus); ok {
		s.add(level, "CPU(s) scaling MHz:", fmt.Sprintf("%.0f%%", p))
	}
	if top, low := frequencies(t.cpus); top > 0 || low > 0 {
		s.add(level, "CPU max MHz:", s.o.numbers.Fixed(float64(top), 4))
		s.add(level, "CPU min MHz:", s.o.numbers.Fixed(float64(low), 4))
	}
	if t.bogomips != "" {
		s.add(level, "BogoMIPS:", s.o.numbers.Fixed(number(t.bogomips), 2))
	}
	s.text(level, "Dispatching mode:", m.dispatching)
	s.text(level, "Flags:", t.flags)
	s.text(level, "ISA:", isaText(t.isa))
}

// isaText returns the ISA of RISC-V with blanks between its parts, whose names
// after the first are in order, or "" for the text of another architecture.
func isaText(isa string) string {
	if len(isa) < 2 || (isa[0] != 'r' && isa[0] != 'R') || (isa[1] != 'v' && isa[1] != 'V') {
		return ""
	}
	parts := strings.Split(isa, "_")
	slices.Sort(parts[1:])
	return strings.Join(parts, " ")
}

// cacheLines adds the lines of the caches.
func (m *machine) cacheLines(s *summary) {
	level, started := 0, false
	for _, name := range m.cacheNames() {
		list := m.cachesOf(name)
		size := sum(list)
		if size == 0 {
			continue
		}
		if !started {
			level, started = s.section("Caches (sum of all):"), true
		}
		var count uint64
		for _, c := range list {
			count += c.instances()
		}
		text := strconv.FormatUint(size, 10)
		if !s.o.bytes {
			// smartcols.Size gives one letter, and the summary has a longer
			// unit after a blank.
			text = s.o.numbers.Swap(smartcols.Size(size))
			unit := text[len(text)-1:]
			if unit != "B" {
				unit += "iB"
			}
			text = text[:len(text)-1] + " " + unit
		}
		what := "instances"
		if count == 1 {
			what = "instance"
		}
		text += fmt.Sprintf(" (%d %s)", count, what)
		if s.o.tree {
			s.add(level, name+":", text)
		} else {
			s.add(level, name+" cache:", text)
		}
	}
}
