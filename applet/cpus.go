package applet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strconv"
	"strings"
)

// CPUs tells an applet about the processors, for lscpu.
type CPUs interface {
	// CPUInfo returns what the system says about its processors. On Linux
	// it fails with ErrCPUFiles.
	CPUInfo() (CPUInfo, error)
	// Hypervisor returns the signature of the hypervisor that CPUID gives,
	// such as KVMKVMKVM, or "" where there is none or where the build
	// cannot ask.
	Hypervisor() string
}

// ErrCPUFiles is the error of a system that describes its processors in the
// files of /proc and /sys.
var ErrCPUFiles = errors.New("the files of /proc and /sys describe the processors")

// CPUInfo describes the processors of a system. A text that is empty and a
// number that is 0 are not known.
type CPUInfo struct {
	Vendor, Family, Model, Stepping, Microcode string
	// Modes holds the sizes of the programs that the processor runs, such
	// as "32-bit, 64-bit", and AddressSizes the bits of an address.
	Modes, AddressSizes string
	// Virtualization is VT-x or AMD-V.
	Virtualization string
	// Count is the number of logical processors. Online holds those that
	// run, or is nil when the system does not say which ones do.
	Count  int
	Online []int
	// Kinds holds the models, which is more than one in a system with fast
	// and slow cores.
	Kinds []CPUKind
	// CPUs holds the place of each logical processor, or is nil when the
	// system does not give the places.
	CPUs   []LogicalCPU
	Caches []CPUCache
}

// CPUKind is a model of processor.
type CPUKind struct {
	Name string
	// Threads is the number of threads of a core, Cores of cores in a
	// socket, and Sockets of sockets.
	Threads, Cores, Sockets int
	MHz, MaxMHz, MinMHz     float64
}

// LogicalCPU is the place of a logical processor.
type LogicalCPU struct {
	ID int
	// Kind is an index into Kinds.
	Kind                int
	Core, Package, Node int
}

// CPUCache is a cache, or Count caches of one shape.
type CPUCache struct {
	Level int
	// Type is Data, Instruction or Unified, as sysfs of Linux names it.
	Type                   string
	Size, Ways, Sets, Line uint64
	// CPUs holds the logical processors of the cache, or is nil when the
	// system gives only the count.
	CPUs  []int
	Count int
}

// The types of a cache.
const (
	cacheData        = "Data"
	cacheInstruction = "Instruction"
	cacheUnified     = "Unified"
)

// cpuidFunc runs CPUID, and returns EAX, EBX, ECX and EDX.
type cpuidFunc func(leaf, sub uint32) [4]uint32

// The registers in the answer of a cpuidFunc.
const (
	regA = iota
	regB
	regC
	regD
)

// maxCacheLeaf bounds the caches that CPUID describes.
const maxCacheLeaf = 16

// registers returns the bytes of the registers r.
func registers(r ...uint32) string {
	var b []byte
	for _, v := range r {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	s, _, _ := strings.Cut(string(b), "\x00")
	return s
}

// decodeHypervisor returns the signature of the hypervisor.
func decodeHypervisor(cpuid cpuidFunc) string {
	if cpuid(0, 0)[regA] < 1 || cpuid(1, 0)[regC]&(1<<31) == 0 {
		return ""
	}
	r := cpuid(0x40000000, 0)
	return registers(r[regB], r[regC], r[regD])
}

// decodeCPUID describes a system of x86 with count logical processors. The
// layout of the leaves is in the Intel 64 and IA-32 Architectures Software
// Developer's Manual, and in the AMD64 Architecture Programmer's Manual.
//
// CPUID describes the core that runs it. In a system with fast and slow
// cores the counts and the caches of one core are not those of the system,
// so they stay empty.
func decodeCPUID(cpuid cpuidFunc, count int) CPUInfo {
	c := CPUInfo{Count: count}
	r := cpuid(0, 0)
	top := r[regA]
	c.Vendor = registers(r[regB], r[regD], r[regC])
	amd := c.Vendor == "AuthenticAMD" || c.Vendor == "HygonGenuine"
	if top >= 1 {
		r = cpuid(1, 0)
		family, model := r[regA]>>8&0xf, r[regA]>>4&0xf
		if family == 6 || family == 15 {
			model |= r[regA] >> 16 & 0xf << 4
		}
		if family == 15 {
			family += r[regA] >> 20 & 0xff
		}
		c.Family, c.Model = strconv.Itoa(int(family)), strconv.Itoa(int(model))
		c.Stepping = strconv.Itoa(int(r[regA] & 0xf))
		if r[regC]&(1<<5) != 0 {
			c.Virtualization = "VT-x"
		}
	}
	kind := CPUKind{}
	c.Modes = "32-bit"
	ext := cpuid(0x80000000, 0)[regA]
	if ext < 0x80000000 || ext > 0x8000ffff {
		ext = 0
	}
	topoExt := false
	if ext >= 0x80000001 {
		r = cpuid(0x80000001, 0)
		if r[regC]&(1<<2) != 0 {
			c.Virtualization = "AMD-V"
		}
		topoExt = amd && r[regC]&(1<<22) != 0
		if r[regD]&(1<<29) != 0 {
			c.Modes = "32-bit, 64-bit"
		}
	}
	if ext >= 0x80000004 {
		var name string
		for leaf := uint32(0x80000002); leaf <= 0x80000004; leaf++ {
			r = cpuid(leaf, 0)
			part := registers(r[:]...)
			name += part
			if len(part) < 16 {
				break
			}
		}
		kind.Name = strings.TrimSpace(name)
	}
	if ext >= 0x80000008 {
		r = cpuid(0x80000008, 0)
		c.AddressSizes = fmt.Sprintf("%d bits physical, %d bits virtual", r[regA]&0xff, r[regA]>>8&0xff)
	}
	if top >= 7 && cpuid(7, 0)[regD]&(1<<15) != 0 {
		c.Kinds = []CPUKind{kind}
		return c
	}
	threads, perPackage := cpuidTopology(cpuid, top, ext, topoExt, amd)
	kind.place(count, threads, perPackage)
	c.Kinds = []CPUKind{kind}
	if kind.Threads == 0 {
		return c
	}
	leaf := uint32(4)
	if topoExt {
		leaf = 0x8000001d
	}
	if amd && !topoExt || !amd && top < 4 {
		return c
	}
	for i := range uint32(maxCacheLeaf) {
		r = cpuid(leaf, i)
		types := []string{"", cacheData, cacheInstruction, cacheUnified}
		t := r[regA] & 0x1f
		if t == 0 || int(t) >= len(types) {
			break
		}
		k := CPUCache{Level: int(r[regA] >> 5 & 7), Type: types[t]}
		k.Line = uint64(r[regB]&0xfff) + 1
		k.Ways = uint64(r[regB]>>22) + 1
		k.Sets = uint64(r[regC]) + 1
		k.Size = k.Line * k.Ways * k.Sets * (uint64(r[regB]>>12&0x3ff) + 1)
		// The number of logical processors that share the cache is a
		// limit, and not a count.
		share := min(int(r[regA]>>14&0xfff)+1, count, kind.Threads*kind.Cores)
		if share <= 2 {
			share = min(share, kind.Threads)
		}
		k.Count = (count + share - 1) / share
		c.Caches = append(c.Caches, k)
	}
	return c
}

// cpuidTopology returns the threads of a core and the logical processors of a
// socket, or 0 when CPUID does not say.
func cpuidTopology(cpuid cpuidFunc, top, ext uint32, topoExt, amd bool) (threads, perPackage int) {
	if top >= 0xb {
		smt, core := cpuid(0xb, 0), cpuid(0xb, 1)
		if smt[regC]>>8&0xff == 1 && core[regC]>>8&0xff == 2 {
			return int(smt[regB] & 0xffff), int(core[regB] & 0xffff)
		}
	}
	if amd && ext >= 0x80000008 {
		perPackage = int(cpuid(0x80000008, 0)[regC]&0xff) + 1
		threads = 1
		if topoExt && ext >= 0x8000001e {
			threads = int(cpuid(0x8000001e, 0)[regB]>>8&0xff) + 1
		}
	}
	return threads, perPackage
}

// place fills the counts of k for count logical processors, with threads of
// them in a core and perPackage in a socket. A virtual machine can have fewer
// processors than its socket has room for.
func (k *CPUKind) place(count, threads, perPackage int) {
	if count < 1 || threads < 1 || perPackage < threads {
		return
	}
	k.Threads = min(threads, count)
	k.Sockets = (count + perPackage - 1) / perPackage
	k.Cores = max(min(perPackage, count)/k.Threads, 1)
}

// windowsRelations is what the relations of the processors of Windows say.
type windowsRelations struct {
	cores, packages []windowsCores
	nodes           map[int][]int
	caches          []CPUCache
}

// windowsCores is a core or a package.
type windowsCores struct {
	cpus []int
	// class is the class of efficiency of a core. A larger one is faster.
	class int
}

// decodeRelations reads b, the answer of GetLogicalProcessorInformationEx on
// a system of 64 bits. Each entry has a relation, a size and a structure of
// winnt.h.
func decodeRelations(b []byte) windowsRelations {
	const (
		relCore = iota
		relNode
		relCache
		relPackage
	)
	rel := windowsRelations{nodes: map[int][]int{}}
	le := binary.LittleEndian
	for len(b) >= 8 {
		kind, size := le.Uint32(b), le.Uint32(b[4:])
		if size < 8 || uint64(size) > uint64(len(b)) {
			break
		}
		e := b[:size]
		b = b[size:]
		countAt := 30
		if kind == relCache {
			countAt = 38
		}
		if len(e) < countAt+2+16 {
			continue
		}
		cpus := decodeGroups(e[countAt+2:], int(le.Uint16(e[countAt:])))
		switch kind {
		case relCore:
			rel.cores = append(rel.cores, windowsCores{cpus: cpus, class: int(e[9])})
		case relPackage:
			rel.packages = append(rel.packages, windowsCores{cpus: cpus})
		case relNode:
			n := int(le.Uint32(e[8:]))
			rel.nodes[n] = append(rel.nodes[n], cpus...)
		case relCache:
			types := []string{cacheUnified, cacheInstruction, cacheData}
			t := le.Uint32(e[16:])
			if int64(t) >= int64(len(types)) {
				continue
			}
			c := CPUCache{Level: int(e[8]), Type: types[t], Line: uint64(le.Uint16(e[10:])), Size: uint64(le.Uint32(e[12:])), CPUs: cpus, Count: 1}
			// 255 is a cache that is fully associative.
			if ways := uint64(e[9]); ways > 0 && ways < 0xff && c.Line > 0 {
				c.Ways, c.Sets = ways, c.Size/ways/c.Line
			}
			rel.caches = append(rel.caches, c)
		}
	}
	return rel
}

// decodeGroups returns the logical processors of the count group affinities
// in b. Windows has at most 64 processors in a group, and the number of a
// processor is 64 times its group and its place there. A system before
// Windows 11 gives the count 0 for one affinity.
func decodeGroups(b []byte, count int) []int {
	var cpus []int
	for range max(count, 1) {
		if len(b) < 16 {
			break
		}
		mask, group := binary.LittleEndian.Uint64(b), int(binary.LittleEndian.Uint16(b[8:]))
		for ; mask != 0; mask &= mask - 1 {
			cpus = append(cpus, 64*group+bits.TrailingZeros64(mask))
		}
		b = b[16:]
	}
	return cpus
}

// fill puts the relations into c, whose first kind has the name of the
// processor.
func (rel *windowsRelations) fill(c *CPUInfo) {
	var classes []int
	for _, k := range rel.cores {
		if !slices.Contains(classes, k.class) {
			classes = append(classes, k.class)
		}
	}
	slices.SortFunc(classes, func(a, b int) int { return b - a })
	if len(rel.cores) == 0 || len(c.Kinds) == 0 {
		return
	}
	base := c.Kinds[0]
	c.Kinds, c.CPUs, c.Online = nil, nil, nil
	for _, class := range classes {
		k := base
		k.Threads, k.Cores, k.Sockets = 0, 0, 0
		if len(classes) > 1 {
			// Windows gives the speed and the name of the first
			// processor only.
			k.MHz, k.MaxMHz = 0, 0
		}
		for _, core := range rel.cores {
			if core.class == class {
				k.Threads = max(k.Threads, len(core.cpus))
				k.Cores++
			}
		}
		for _, p := range rel.packages {
			if slices.ContainsFunc(rel.cores, func(core windowsCores) bool {
				return core.class == class && len(core.cpus) > 0 && slices.Contains(p.cpus, core.cpus[0])
			}) {
				k.Sockets++
			}
		}
		if k.Sockets > 0 {
			k.Cores /= k.Sockets
		}
		c.Kinds = append(c.Kinds, k)
	}
	find := func(list []windowsCores, id int) int {
		return slices.IndexFunc(list, func(k windowsCores) bool { return slices.Contains(k.cpus, id) })
	}
	for i, core := range rel.cores {
		for _, id := range core.cpus {
			l := LogicalCPU{ID: id, Kind: slices.Index(classes, core.class), Core: i, Package: find(rel.packages, id), Node: noID}
			for n, cpus := range rel.nodes {
				if slices.Contains(cpus, id) {
					l.Node = n
				}
			}
			c.CPUs = append(c.CPUs, l)
			c.Online = append(c.Online, id)
		}
	}
	slices.SortFunc(c.CPUs, func(a, b LogicalCPU) int { return a.ID - b.ID })
	slices.Sort(c.Online)
	c.Count = len(c.CPUs)
	c.Caches = rel.caches
}

// windowsIdentifier reads the text Identifier of the registry, such as
// "Intel64 Family 6 Model 154 Stepping 3".
func windowsIdentifier(s string) (family, model, stepping string) {
	f := strings.Fields(s)
	for i := 0; i+1 < len(f); i++ {
		switch f[i] {
		case "Family":
			family = f[i+1]
		case "Model":
			model = f[i+1]
		case "Stepping":
			stepping = f[i+1]
		}
	}
	return family, model, stepping
}

// freqLevels returns the highest and the lowest frequency in MHz of s, the
// parameter dev.cpu.0.freq_levels of FreeBSD, whose words are a frequency and
// a power, such as 2800/35000.
func freqLevels(s string) (top, low float64) {
	for w := range strings.FieldsSeq(s) {
		text, _, _ := strings.Cut(w, "/")
		n, err := strconv.ParseFloat(text, 64)
		if err != nil || n <= 0 {
			continue
		}
		top = max(top, n)
		if low == 0 || n < low {
			low = n
		}
	}
	return top, low
}

// maxPerfLevels bounds the kinds of cores that macOS names.
const maxPerfLevels = 8

// setCounts fills the counts of k from those of the whole system.
func (k *CPUKind) setCounts(logical, cores, sockets int) {
	if logical < 1 || cores < 1 || sockets < 1 {
		k.Threads, k.Cores, k.Sockets = 0, 0, 0
		return
	}
	k.Threads, k.Cores, k.Sockets = logical/cores, cores/sockets, sockets
}

// perfName returns the name of the cores of a level of macOS, such as
// "Apple M1 (Performance)".
func perfName(model, level string) string {
	if level == "" {
		return model
	}
	return model + " (" + level + ")"
}
