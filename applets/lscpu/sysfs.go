package lscpu

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// This file reads the files of /proc and /sys of Linux.

// The folders of sysfs that hold the processors and the NUMA nodes.
const (
	cpuDir  = "/sys/devices/system/cpu"
	nodeDir = "/sys/devices/system/node"
)

// maxFile bounds the size of a file of /proc or /sys. A line of
// /proc/cpuinfo holds the flags, so a system with 8192 processors has some
// ten megabytes there. maxIndex bounds the caches of one processor.
const (
	maxFile  = 64 << 20
	maxIndex = 32
)

// sysfs reads the files of a system below root.
type sysfs struct {
	inv  *applet.Invocation
	root string
}

// at returns the path of the file p, which starts with a slash, below root.
// Two slashes at the start would name another computer on Windows.
func (s *sysfs) at(p string) string {
	return strings.TrimRight(s.root, "/") + p
}

// read returns the file p.
func (s *sysfs) read(p string) ([]byte, error) {
	f, err := s.inv.Open(s.at(p))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFile))
}

// text returns the file p without its last newline, and false when lscpu
// cannot read it or it is empty.
func (s *sysfs) text(p string) (string, bool) {
	b, err := s.read(p)
	t := strings.TrimSuffix(string(b), "\n")
	return t, err == nil && t != ""
}

// number returns the number in the file p, or unknown.
func (s *sysfs) number(p string) int {
	t, _ := s.text(p)
	n, err := strconv.Atoi(strings.TrimSpace(t))
	if err != nil {
		return unknown
	}
	return n
}

// count returns the number in the file p, or 0.
func (s *sysfs) count(p string) uint64 {
	return uint64(max(s.number(p), 0))
}

// exists reports whether the file p is there.
func (s *sysfs) exists(p string) bool {
	_, err := s.inv.Stat(s.at(p))
	return err == nil
}

// names returns the names in the folder p, in order.
func (s *sysfs) names(p string) []string {
	fsys, name, err := s.inv.Resolve(s.at(p))
	if err != nil {
		return nil
	}
	list, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

// readMachine reads the system below root. live says that it is the system
// that hail runs on.
func readMachine(ctx context.Context, inv *applet.Invocation, root string, live bool) (*machine, error) {
	s := &sysfs{inv: inv, root: root}
	m := &machine{}
	if inv.Host.System != nil {
		if u, err := inv.Host.System.Uname(); err == nil {
			m.arch = u.Machine
		}
	}
	possible, err := s.read(cpuDir + "/possible")
	if err != nil {
		return nil, fmt.Errorf("failed to determine number of CPUs: %s: %w", cpuDir+"/possible", applet.Unwrap(err))
	}
	if t, ok := s.text(cpuDir + "/present"); ok {
		m.present = parseList(t)
	}
	if t, ok := s.text(cpuDir + "/online"); ok {
		m.online, m.hasOnline = parseList(t), true
	}
	info, err := s.read("/proc/cpuinfo")
	if err != nil {
		return nil, fmt.Errorf("cannot open /proc/cpuinfo: %w", applet.Unwrap(err))
	}
	for _, id := range parseList(string(possible)).members() {
		m.cpus = append(m.cpus, &cpu{
			id: id, present: m.present == nil || m.present.has(id),
			core: unknown, socket: unknown, book: unknown, drawer: unknown,
			rawCore: unknown, rawSocket: unknown, rawBook: unknown, rawDrawer: unknown,
		})
	}
	m.readInfo(string(info), !live || isARM(m.arch))
	for _, c := range m.cpus {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		s.readCPU(m, c)
	}
	s.numberAll(m)
	m.boost = map[int]string{0: "disabled", 1: "enabled"}[min(s.number(cpuDir+"/cpufreq/boost"), 1)]
	m.dispatching = map[int]string{0: "horizontal", 1: "vertical"}[s.number(cpuDir+"/dispatching")]
	for _, n := range s.names(cpuDir + "/vulnerabilities") {
		if t, ok := s.text(cpuDir + "/vulnerabilities/" + n); ok {
			// util-linux writes a state such as "Mitigation: PTI" with a
			// semicolon, and without the other colons.
			if rest, ok := strings.CutPrefix(t, "Mitigation:"); ok {
				t = "Mitigation;" + strings.ReplaceAll(rest, ":", "")
			}
			m.vulns = append(m.vulns, [2]string{vulnName(n), t})
		}
	}
	s.readNodes(m)
	if t, ok := s.text("/sys/kernel/cpu_byteorder"); ok && t == "big" {
		m.bigEndian = true
	}
	signature := ""
	if live && inv.Host.CPUs != nil {
		signature = inv.Host.CPUs.Hypervisor()
	}
	s.readHypervisor(m, signature)
	if live {
		s.readBIOS(m)
	}
	return m, nil
}

// vulnName returns the name of the file name of a vulnerability in words.
func vulnName(name string) string {
	name = strings.ReplaceAll(name, "_", " ")
	if name == "" {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// readNodes reads the NUMA nodes.
func (s *sysfs) readNodes(m *machine) {
	for _, name := range s.names(nodeDir) {
		id, err := strconv.Atoi(strings.TrimPrefix(name, "node"))
		if err != nil || id < 0 || !strings.HasPrefix(name, "node") {
			continue
		}
		t, _ := s.text(nodeDir + "/" + name + "/cpumap")
		m.nodes = append(m.nodes, node{id: id, cpus: parseMask(t)})
	}
	slices.SortFunc(m.nodes, func(a, b node) int { return a.id - b.id })
}

// siblings holds the sets of processors that share a core, a socket, a book
// or a drawer.
type siblings struct {
	core, socket, book, drawer []cpuSet
	// threads is the most processors that a file names as those of one core.
	threads int
}

// place adds the set of processors that the file p of the processor id holds
// to *sets, when no set there has id.
func (s *sysfs) place(sets *[]cpuSet, id int, p string) {
	t, ok := s.text(p)
	if !ok || indexOf(*sets, id) >= 0 {
		return
	}
	set := parseMask(t)
	if set.count() > 0 {
		*sets = append(*sets, set)
	}
}

// indexOf returns the index of the first set of sets that holds id, or
// unknown.
func indexOf(sets []cpuSet, id int) int {
	return slices.IndexFunc(sets, func(s cpuSet) bool { return s.has(id) })
}

// readCPU reads the files of the processor c.
func (s *sysfs) readCPU(m *machine, c *cpu) {
	dir := cpuDir + "/cpu" + strconv.Itoa(c.id)
	c.rawCore = s.number(dir + "/topology/core_id")
	c.rawSocket = s.number(dir + "/topology/physical_package_id")
	c.rawBook = s.number(dir + "/topology/book_id")
	c.rawDrawer = s.number(dir + "/topology/drawer_id")
	mhz := func(name string) float32 {
		return float32(s.count(dir+"/cpufreq/"+name)) / 1000
	}
	c.maxMHz, c.minMHz, c.curMHz = mhz("cpuinfo_max_freq"), mhz("cpuinfo_min_freq"), mhz("scaling_cur_freq")
	c.polarization, _ = s.text(dir + "/polarization")
	c.address, _ = s.text(dir + "/address")
	c.configured, _ = s.text(dir + "/configure")
	for i := range maxIndex {
		p := dir + "/cache/index" + strconv.Itoa(i)
		if !s.exists(p) {
			break
		}
		s.readCache(m, c.id, p)
	}
}

// readCache reads the cache of the processor id in the folder dir, and adds it
// when it is new.
func (s *sysfs) readCache(m *machine, id int, dir string) {
	c := &cache{id: s.number(dir + "/id"), level: s.number(dir + "/level")}
	c.kind, _ = s.text(dir + "/type")
	if c.kind == "" || c.level == unknown {
		return
	}
	shared, _ := s.text(dir + "/shared_cpu_map")
	c.shared = parseMask(shared)
	c.name = cacheName(c.level, c.kind)
	for _, o := range m.caches {
		if o.level != c.level || o.kind != c.kind {
			continue
		}
		if o.id == c.id && c.id != unknown || (o.id == unknown || c.id == unknown) && o.shared.has(id) {
			return
		}
	}
	c.ways = s.count(dir + "/ways_of_associativity")
	c.sets = s.count(dir + "/number_of_sets")
	c.line = s.count(dir + "/coherency_line_size")
	c.lines = s.count(dir + "/physical_line_partition")
	c.alloc, _ = s.text(dir + "/allocation_policy")
	c.write, _ = s.text(dir + "/write_policy")
	size, _ := s.text(dir + "/size")
	c.size = parseSize(size)
	m.caches = append(m.caches, c)
}

// cacheName returns the name of a cache, such as L1d.
func cacheName(level int, kind string) string {
	name := "L" + strconv.Itoa(level)
	switch kind {
	case "Data":
		return name + "d"
	case "Instruction":
		return name + "i"
	}
	return name
}

// parseSize reads the size of a cache, such as 32K, or gives 0.
func parseSize(s string) uint64 {
	shift := 0
	if s != "" {
		if i := strings.IndexByte("KMG", s[len(s)-1]); i >= 0 {
			shift = 10 * (i + 1)
			s = s[:len(s)-1]
		}
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0
	}
	return n << shift
}

// numberAll numbers the cores, the sockets, the books and the drawers, and
// counts those of each type.
func (s *sysfs) numberAll(m *machine) {
	for _, t := range m.types {
		var sib siblings
		for _, c := range t.cpus {
			dir := cpuDir + "/cpu" + strconv.Itoa(c.id) + "/topology/"
			if t, ok := s.text(dir + "thread_siblings"); ok {
				sib.threads = max(sib.threads, parseMask(t).count())
			}
			s.place(&sib.core, c.id, dir+"thread_siblings")
			s.place(&sib.socket, c.id, dir+"core_siblings")
			s.place(&sib.book, c.id, dir+"book_siblings")
			s.place(&sib.drawer, c.id, dir+"drawer_siblings")
		}
		for _, c := range t.cpus {
			c.core, c.socket = indexOf(sib.core, c.id), indexOf(sib.socket, c.id)
			c.book, c.drawer = indexOf(sib.book, c.id), indexOf(sib.drawer, c.id)
		}
		t.topo = sib.counts()
	}
}

// counts returns the counts of the sets of s.
func (s *siblings) counts() topology {
	t := topology{known: true, threads: s.threads, cores: len(s.core), sockets: len(s.socket), books: len(s.book), drawers: len(s.drawer)}
	if t.sockets > 0 {
		t.cores /= t.sockets
	}
	if t.books > 0 {
		t.sockets /= t.books
	}
	if t.drawers > 0 {
		t.books /= t.drawers
	}
	return t
}
