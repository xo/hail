package applet

import (
	"encoding/binary"
	"errors"
	"reflect"
	"runtime"
	"testing"
)

// leaves are the answers of CPUID of a test, by the leaf and the subleaf.
type leaves map[[2]uint32][4]uint32

func (l leaves) cpuid(leaf, sub uint32) [4]uint32 {
	return l[[2]uint32{leaf, sub}]
}

// text returns the registers that hold s.
func text(s string) [4]uint32 {
	b := make([]byte, 16)
	copy(b, s)
	var r [4]uint32
	for i := range r {
		r[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return r
}

// cacheLeaf returns the registers of a cache for CPUID, as the manuals of
// Intel and AMD describe them.
func cacheLeaf(kind, level, share, line, ways, sets uint32) [4]uint32 {
	return [4]uint32{kind | level<<5 | (share-1)<<14, (line - 1) | (ways-1)<<22, sets - 1, 0}
}

// intelLeaves is a processor of Intel with 4 cores of 2 threads in a socket.
func intelLeaves() leaves {
	l := leaves{
		{0, 0}:          {0xb, 0x756e6547, 0x6c65746e, 0x49656e69},
		{1, 0}:          {0x000506e3, 0, 1<<5 | 1<<31, 0},
		{4, 0}:          cacheLeaf(1, 1, 2, 64, 8, 64),
		{4, 1}:          cacheLeaf(2, 1, 2, 64, 8, 64),
		{4, 2}:          cacheLeaf(3, 2, 2, 64, 4, 1024),
		{4, 3}:          cacheLeaf(3, 3, 16, 64, 16, 8192),
		{0xb, 0}:        {1, 2, 0x100, 0},
		{0xb, 1}:        {4, 8, 0x201, 0},
		{0x80000000, 0}: {0x80000008, 0, 0, 0},
		{0x80000001, 0}: {0, 0, 0, 1 << 29},
		{0x80000008, 0}: {39 | 48<<8, 0, 0, 0},
		{0x40000000, 0}: {0, 0x4b4d564b, 0x564b4d56, 0x4d},
	}
	l[[2]uint32{0x80000002, 0}] = text("Intel(R) Core(TM")
	l[[2]uint32{0x80000003, 0}] = text(") i7-6700 CPU @ ")
	l[[2]uint32{0x80000004, 0}] = text("3.40GHz")
	return l
}

// TestDecodeCPUID checks what CPUID says about processors.
func TestDecodeCPUID(t *testing.T) {
	l := intelLeaves()
	c := decodeCPUID(l.cpuid, 8)
	want := CPUInfo{
		Vendor: "GenuineIntel", Family: "6", Model: "94", Stepping: "3",
		Modes: "32-bit, 64-bit", AddressSizes: "39 bits physical, 48 bits virtual", Virtualization: "VT-x",
		Count: 8,
		Kinds: []CPUKind{{Name: "Intel(R) Core(TM) i7-6700 CPU @ 3.40GHz", Threads: 2, Cores: 4, Sockets: 1}},
		Caches: []CPUCache{
			{Level: 1, Type: "Data", Size: 32 << 10, Ways: 8, Sets: 64, Line: 64, Count: 4},
			{Level: 1, Type: "Instruction", Size: 32 << 10, Ways: 8, Sets: 64, Line: 64, Count: 4},
			{Level: 2, Type: "Unified", Size: 256 << 10, Ways: 4, Sets: 1024, Line: 64, Count: 4},
			{Level: 3, Type: "Unified", Size: 8 << 20, Ways: 16, Sets: 8192, Line: 64, Count: 1},
		},
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got  %+v\nwant %+v", c, want)
	}
	// Two sockets, and a virtual machine with fewer processors than its
	// socket has room for.
	if c := decodeCPUID(l.cpuid, 16); c.Kinds[0].Sockets != 2 || c.Kinds[0].Cores != 4 || c.Caches[3].Count != 2 || c.Caches[0].Count != 8 {
		t.Errorf("two sockets: got %+v", c)
	}
	if c := decodeCPUID(l.cpuid, 4); c.Kinds[0].Sockets != 1 || c.Kinds[0].Cores != 2 || c.Caches[0].Count != 2 {
		t.Errorf("a small machine: got %+v", c)
	}
	// Fast and slow cores have no counts.
	l[[2]uint32{7, 0}] = [4]uint32{0, 0, 0, 1 << 15}
	if c := decodeCPUID(l.cpuid, 8); c.Kinds[0].Threads != 0 || c.Caches != nil || c.Kinds[0].Name == "" {
		t.Errorf("a hybrid: got %+v", c)
	}
	if s := decodeHypervisor(l.cpuid); s != "KVMKVMKVM" {
		t.Errorf("hypervisor: got %q", s)
	}
	if s := decodeHypervisor(leaves{}.cpuid); s != "" {
		t.Errorf("no hypervisor: got %q", s)
	}
	if c := decodeCPUID(leaves{}.cpuid, 1); c.Vendor != "" || c.Kinds[0].Threads != 0 {
		t.Errorf("nothing: got %+v", c)
	}
}

// TestDecodeCPUIDAMD checks the leaves of AMD.
func TestDecodeCPUIDAMD(t *testing.T) {
	l := leaves{
		{0, 0}:          {1, 0x68747541, 0x444d4163, 0x69746e65},
		{1, 0}:          {0x00830f10, 0, 0, 0},
		{0x80000000, 0}: {0x8000001e, 0, 0, 0},
		{0x80000001, 0}: {0, 0, 1<<2 | 1<<22, 1 << 29},
		{0x80000008, 0}: {48 | 48<<8, 0, 15, 0},
		{0x8000001e, 0}: {0, 1 << 8, 0, 0},
		{0x8000001d, 0}: cacheLeaf(1, 1, 2, 64, 8, 64),
		{0x8000001d, 1}: cacheLeaf(3, 3, 8, 64, 16, 16384),
	}
	c := decodeCPUID(l.cpuid, 16)
	if c.Family != "23" || c.Model != "49" || c.Stepping != "0" || c.Virtualization != "AMD-V" {
		t.Errorf("got %+v", c)
	}
	if k := c.Kinds[0]; k.Threads != 2 || k.Cores != 8 || k.Sockets != 1 {
		t.Errorf("got %+v", k)
	}
	if len(c.Caches) != 2 || c.Caches[0].Count != 8 || c.Caches[1].Count != 2 || c.Caches[1].Size != 16<<20 {
		t.Errorf("got %+v", c.Caches)
	}
}

// relation returns an entry of GetLogicalProcessorInformationEx: the fields
// after the size, up to the count of the groups at countAt, and one group.
func relation(kind uint32, countAt int, mask uint64, fields ...byte) []byte {
	b := make([]byte, countAt+2+16)
	le := binary.LittleEndian
	le.PutUint32(b, kind)
	le.PutUint32(b[4:], uint32(len(b)))
	copy(b[8:], fields)
	le.PutUint16(b[countAt:], 1)
	le.PutUint64(b[countAt+2:], mask)
	return b
}

// TestDecodeRelations checks the processors of Windows.
func TestDecodeRelations(t *testing.T) {
	var b []byte
	// A fast core of two threads and a slow core.
	b = append(b, relation(0, 30, 0b011, 1, 1)...)
	b = append(b, relation(0, 30, 0b100, 0, 0)...)
	b = append(b, relation(1, 30, 0b111, 0)...)
	b = append(b, relation(3, 30, 0b111)...)
	b = append(b, relation(2, 38, 0b011, 1, 12, 64, 0, 0, 0xc0, 0, 0, 2)...)
	b = append(b, relation(2, 38, 0b111, 3, 0xff, 64, 0, 0, 0, 0x10, 0, 0)...)
	b = append(b, relation(4, 30, 0)...)
	rel := decodeRelations(b)
	c := CPUInfo{Kinds: []CPUKind{{Name: "Test", MHz: 1000}}}
	rel.fill(&c)
	want := CPUInfo{
		Count: 3, Online: []int{0, 1, 2},
		Kinds: []CPUKind{{Name: "Test", Threads: 2, Cores: 1, Sockets: 1}, {Name: "Test", Threads: 1, Cores: 1, Sockets: 1}},
		CPUs:  []LogicalCPU{{ID: 0}, {ID: 1}, {ID: 2, Kind: 1, Core: 1}},
		Caches: []CPUCache{
			{Level: 1, Type: "Data", Size: 48 << 10, Ways: 12, Sets: 64, Line: 64, CPUs: []int{0, 1}, Count: 1},
			{Level: 3, Type: "Unified", Size: 1 << 20, Line: 64, CPUs: []int{0, 1, 2}, Count: 1},
		},
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got  %+v\nwant %+v", c, want)
	}
	for n := range b {
		r := decodeRelations(b[:n])
		r.fill(&CPUInfo{Kinds: []CPUKind{{}}})
	}
	// A size of 0 must not repeat an entry.
	if r := decodeRelations(make([]byte, 64)); len(r.cores) != 0 {
		t.Errorf("got %+v", r)
	}
}

// TestCPUTexts checks the texts of Windows, macOS and FreeBSD.
func TestCPUTexts(t *testing.T) {
	if f, m, s := windowsIdentifier("Intel64 Family 6 Model 154 Stepping 3"); f != "6" || m != "154" || s != "3" {
		t.Errorf("got %q, %q, %q", f, m, s)
	}
	if f, m, s := windowsIdentifier("ARMv8 (64-bit) Family 8 Model D4B Revision   0"); f != "8" || m != "D4B" || s != "" {
		t.Errorf("got %q, %q, %q", f, m, s)
	}
	if top, low := freqLevels("2800/35000 2700/33000 x 800/6000"); top != 2800 || low != 800 {
		t.Errorf("got %v, %v", top, low)
	}
	if s := perfName("Apple M1", "Performance"); s != "Apple M1 (Performance)" {
		t.Errorf("got %q", s)
	}
	var k CPUKind
	if k.setCounts(8, 4, 1); k.Threads != 2 || k.Cores != 4 || k.Sockets != 1 {
		t.Errorf("got %+v", k)
	}
	if k.setCounts(8, 0, 1); k.Threads != 0 || k.Sockets != 0 {
		t.Errorf("got %+v", k)
	}
}

// TestSystemCPUs asks the system for its processors.
func TestSystemCPUs(t *testing.T) {
	host := SystemHost()
	t.Logf("hypervisor %q", host.CPUs.Hypervisor())
	info, err := host.CPUs.CPUInfo()
	switch runtime.GOOS {
	case "linux":
		if !errors.Is(err, ErrCPUFiles) {
			t.Errorf("got %v, want ErrCPUFiles", err)
		}
	case "darwin", "freebsd", "netbsd", "openbsd", "windows":
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%+v", info)
		if info.Count < 1 || info.Count < runtime.NumCPU() || len(info.Kinds) == 0 || info.Kinds[0].Name == "" {
			t.Errorf("got %+v", info)
		}
		for _, k := range info.Kinds {
			if k.Threads*k.Cores*k.Sockets > info.Count {
				t.Errorf("%+v has more than %d processors", k, info.Count)
			}
		}
	default:
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("got %v, want ErrUnsupported", err)
		}
	}
	// CPUID runs on this processor when the build has it.
	if f := hostCPUID(); f != nil {
		if c := decodeCPUID(f, runtime.NumCPU()); len(c.Vendor) != 12 {
			t.Errorf("CPUID: got %+v", c)
		} else {
			t.Logf("CPUID: %+v", c)
		}
	}
}
