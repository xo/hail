package applet

import (
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
	"unicode/utf16"
)

// sample builds the bytes of a structure of C. The offsets in the tests are
// written as numbers, as the headers of each system give them for amd64 and
// arm64, so that a wrong constant in the decoder fails.
type sample []byte

func (s sample) u16(off int, v uint16) sample {
	binary.NativeEndian.PutUint16(s[off:], v)
	return s
}

func (s sample) u32(off int, v uint32) sample {
	binary.NativeEndian.PutUint32(s[off:], v)
	return s
}

func (s sample) u64(off int, v uint64) sample {
	binary.NativeEndian.PutUint64(s[off:], v)
	return s
}

func (s sample) text(off int, v string) sample {
	copy(s[off:], v+"\x00")
	return s
}

func equal(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
	}
}

// freebsdSample is a kinfo_proc of FreeBSD 14.
func freebsdSample(pid uint32) sample {
	s := make(sample, 1088)
	s.u32(0, 1088).u32(72, pid).u32(76, 1).u32(80, 40).u32(84, 41).u32(88, 42)
	s.u64(104, 1).u64(120, 2).u64(136, 4).u64(152, 8)
	s.u32(168, 1001).u32(172, 1000).u32(176, 1002).u32(180, 100).u32(184, 102)
	s.u16(188, 2).u32(192, 101).u32(196, 5)
	s.u64(256, 1<<20).u64(264, 10).u64(280, 3).u64(288, 4).u64(296, 5)
	s.u16(306, 3).u64(336, 1700000000).u64(344, 500000)
	s[388], s[389] = 3, 0xfb
	s.text(411, "select").text(447, "a long name of nine").u64(560, 0x95)
	s.u32(568, 0xffffffff).u32(572, 3).u32(596, 7)
	s.u64(608, 1).u64(616, 20000).u64(624, 2).u64(632, 30000).u64(672, 11).u64(680, 12)
	s.u64(752, 3).u64(760, 0).u64(768, 4).u64(776, 0).u64(1080, 8)
	return s
}

func TestDecodeFreeBSDProcs(t *testing.T) {
	b := append(freebsdSample(50), freebsdSample(51).u64(560, 1<<64-1)...)
	got, err := decodeFreeBSDProcs(b, 4096)
	if err != nil {
		t.Fatal(err)
	}
	want := procInfo{
		pid: 50, ppid: 1, pgrp: 40, session: 42, tty: 0x95, tpgid: 41,
		uids: [3]int{1000, 1001, 1002}, gids: [3]int{100, 101, 102}, groups: []int{101, 5},
		state: 'S', comm: "a long name of nine", forked: true, super: true, minflt: 11, majflt: 12,
		utime: 1020 * time.Millisecond, stime: 2030 * time.Millisecond, cutime: 3 * time.Second, cstime: 4 * time.Second,
		nice: -5, threads: 7, cpu: 3, start: time.Unix(1700000000, 5e8),
		vsize: 1 << 20, rss: 40960, text: 3 * 4096, data: 4 * 4096, stack: 5 * 4096, wchan: "select",
		pending: 1, blocked: 2, ignored: 4, caught: 8,
	}
	equal(t, "process", got[0], want)
	if got[1].pid != 51 || got[1].tty != 0 || got[1].tpgid != noID {
		t.Errorf("a process without a terminal: %+v", got[1])
	}
	for state, want := range map[byte]byte{1: 'R', 2: 'R', 3: 'S', 4: 'T', 5: 'Z', 6: 'I', 7: 'D'} {
		s := freebsdSample(1)
		s[388] = state
		if p := freeBSDProc(record(s), 4096); p.state != want {
			t.Errorf("state %d: got %c, want %c", state, p.state, want)
		}
	}
	if p := freeBSDProc(record(freebsdSample(1).u64(1080, 0)), 4096); p.state != 'D' {
		t.Errorf("a sleep that no signal ends: got %c, want D", p.state)
	}
	if _, err := decodeFreeBSDProcs(make(sample, 768).u32(0, 768), 4096); !errors.Is(err, errLayout) {
		t.Errorf("the structure of 32 bits: got %v", err)
	}
}

func TestDecodeFreeBSDFiles(t *testing.T) {
	rec := func(size int, fd int32, flags uint32, path string) sample {
		return make(sample, size).u32(0, uint32(size)).u32(4, 1).u32(8, uint32(fd)).u32(16, flags).text(368, path)
	}
	b := slices.Concat(rec(376, -1, 1, "/tmp"), rec(376, -2, 1, "/"), rec(1392, 3, 3, "/a b"), rec(376, 4, 1, ""), make(sample, 4))
	got, err := decodeFreeBSDFiles(b)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "files", got, []procFile{{-1, "/tmp", true, false}, {-2, "/", true, false}, {3, "/a b", true, true}})
	if _, err := decodeFreeBSDFiles(b[:380]); !errors.Is(err, errLayout) {
		t.Errorf("a record past the end: got %v", err)
	}
}

func TestDecodeFreeBSDMaps(t *testing.T) {
	rec := func(start, end uint64, flags, prot uint32, path string) sample {
		return make(sample, 160).u32(0, 160).u64(8, start).u64(16, end).u64(24, 0x1000).u64(32, 7).
			u32(44, flags).u32(48, 2).u32(56, prot).text(136, path)
	}
	got, err := decodeFreeBSDMaps(slices.Concat(rec(0x1000, 0x3000, 1, 5, "/bin/sh"), rec(0x3000, 0x4000, 0, 3, "/shm"), rec(0x5000, 0x6000, 0x20, 3, "")), 4096)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "maps", got, []procMap{
		{start: 0x1000, end: 0x3000, offset: 0x1000, perms: "r-xp", inode: 7, path: "/bin/sh", rss: 8192},
		{start: 0x3000, end: 0x4000, offset: 0x1000, perms: "rw-s", inode: 7, path: "/shm", rss: 8192},
		{start: 0x5000, end: 0x6000, offset: 0x1000, perms: "rw-p", inode: 7, path: "[stack]", rss: 8192},
	})
}

func TestDecodeNetBSDProcs(t *testing.T) {
	s := make(sample, 680)
	s.u32(112, 0x80).u32(116, 50).u32(120, 1).u32(124, 42).u32(128, 40).u32(132, 41)
	s.u32(136, 1001).u32(140, 1000).u32(144, 101).u32(148, 100).u32(152, 5).u32(156, 6).u16(216, 2).u32(220, 0x500)
	s.u64(296, 1).u64(312, 2).u64(328, 4).u64(344, 8)
	s[360], s[363] = 3, 15
	s.u16(366, 1).text(368, "sixteen-letters").text(392, "select")
	s.u32(432, 10).u32(436, 3).u32(440, 4).u32(444, 5)
	s.u32(456, 1700000000).u32(460, 500000).u32(464, 1).u32(468, 20000).u32(472, 2).u32(476, 30000)
	s.u64(512, 11).u64(520, 12).u32(592, 3).u64(600, 2).u64(616, 7).u64(632, 2).u32(640, 1002).u32(644, 102)
	// p_vm_vsize at 664 counts the whole space of the stack. ps of NetBSD
	// shows p_vm_msize at 672, which counts the part in use.
	s.u64(664, 999).u64(672, 256)
	got, err := decodeNetBSDProcs(s, 4096)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "process", got, []procInfo{{
		pid: 50, ppid: 1, pgrp: 40, session: 42, tty: 0x500, tpgid: 41,
		uids: [3]int{1000, 1001, 1002}, gids: [3]int{100, 101, 102}, groups: []int{5, 6},
		state: 'S', comm: "sixteen-letters", forked: true, minflt: 11, majflt: 12,
		utime: 1020 * time.Millisecond, stime: 2030 * time.Millisecond, cutime: 3 * time.Second,
		nice: -5, threads: 7, cpu: 2, start: time.Unix(1700000000, 5e8),
		vsize: 1 << 20, rss: 40960, text: 3 * 4096, data: 4 * 4096, stack: 5 * 4096, wchan: "select",
		pending: 1, blocked: 2, ignored: 4, caught: 8,
	}})
	p := netBSDProc(record(s.u32(220, 1<<32-1).u32(112, 0).u64(600, 1<<64-1)), 4096)
	if p.tty != 0 || p.tpgid != noID || p.state != 'D' || p.cpu != 0 {
		t.Errorf("no terminal, no signal and no processor: %+v", p)
	}
	if p := netBSDProc(record(s.u64(632, 5)), 4096); p.state != 'Z' {
		t.Errorf("a process that ended: got %c, want Z", p.state)
	}
	if _, err := decodeNetBSDProcs(s[:600], 4096); !errors.Is(err, errLayout) {
		t.Errorf("a short structure: got %v", err)
	}
}

func TestDecodeNetBSDMaps(t *testing.T) {
	s := make(sample, 1128).u64(0, 0x1000).u64(8, 0x3000).u64(16, 0x2000).u32(28, 1).u32(48, 5).u64(64, 7).text(104, "/bin/sh")
	got, err := decodeNetBSDMaps(s)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "maps", got, []procMap{{start: 0x1000, end: 0x3000, offset: 0x2000, perms: "r-xp", inode: 7, path: "/bin/sh"}})
}

func TestDecodeUvmexp(t *testing.T) {
	s := make(sample, 600)
	for off, v := range map[int]uint64{0: 4096, 24: 1000, 32: 100, 40: 200, 48: 50, 136: 500, 144: 100, 192: 9, 208: 8, 216: 7,
		240: 6, 264: 5, 272: 4, 280: 3, 544: 2, 576: 60, 584: 40} {
		s.u64(off, v)
	}
	var got procSystem
	if err := decodeUvmexp(s, &got); err != nil {
		t.Fatal(err)
	}
	const p = 4096
	equal(t, "system", got, procSystem{
		mem: memSizes{total: 1000 * p, free: 100 * p, available: 200 * p, cached: 100 * p, active: 200 * p, inactive: 50 * p,
			swapTotal: 500 * p, swapFree: 400 * p},
		faults: 9, interrupts: 8, switches: 7, majorFaults: 6, swapIn: 5 * p, swapOut: 4 * p, forks: 3, pageOut: 2 * p,
	})
	if err := decodeUvmexp(s[:500], &got); !errors.Is(err, errLayout) {
		t.Errorf("a short structure: got %v", err)
	}
}

// darwinSample is a kinfo_proc of macOS.
func darwinSample() sample {
	s := make(sample, 648)
	s.u64(0, 1700000000).u32(8, 500000)
	s[36] = 2
	s.u32(40, 50).u32(208, 1).u32(228, 2).u32(232, 4).u32(236, 8)
	s[242] = 0xfb
	s.text(243, "sixteen-letters.").u16(282, 2)
	s.u32(392, 1000).u32(396, 1002).u32(400, 100).u32(404, 102).u32(420, 1001).u16(424, 2).u32(428, 101).u32(432, 5)
	return s.u32(560, 1).u32(564, 40).u32(572, 0x10000003).u32(576, 41).text(592, "select")
}

func TestDecodeDarwinProcs(t *testing.T) {
	got, err := decodeDarwinProcs(darwinSample())
	if err != nil {
		t.Fatal(err)
	}
	want := procInfo{
		pid: 50, ppid: 1, pgrp: 40, tty: 0x10000003, tpgid: 41,
		uids: [3]int{1000, 1001, 1002}, gids: [3]int{100, 101, 102}, groups: []int{101, 5},
		state: 'S', comm: "sixteen-letters.", super: true, nice: -5, start: time.Unix(1700000000, 5e8), wchan: "select",
		pending: 1, blocked: 2, ignored: 4, caught: 8,
	}
	equal(t, "processes", got, []procInfo{want})
	task := make(sample, 96).u64(0, 1<<30).u64(8, 1<<20).u64(16, 24e6).u64(24, 12e6).u32(52, 100).u32(56, 7).u32(84, 4).u32(88, 1)
	decodeTaskInfo(task, 24e6, &got[0])
	want.vsize, want.rss, want.utime, want.stime = 1<<30, 1<<20, time.Second, 500*time.Millisecond
	want.minflt, want.majflt, want.threads, want.state = 93, 7, 4, 'R'
	equal(t, "process with its task", got[0], want)
	if _, err := decodeDarwinProcs(darwinSample()[:640]); !errors.Is(err, errLayout) {
		t.Errorf("a short structure: got %v", err)
	}
}

func TestDecodeProcArgs(t *testing.T) {
	for _, test := range []struct {
		name      string
		n         uint32
		text      string
		args, env []string
	}{
		{"all", 3, "/bin/ls\x00\x00\x00\x00ls\x00\x00-l\x00A=1\x00B=2\x00\x00ptr=x\x00", []string{"ls", "", "-l"}, []string{"A=1", "B=2"}},
		{"no environment", 1, "/bin/ls\x00ls\x00", []string{"ls"}, nil},
		{"count past the end", 9, "/bin/ls\x00ls\x00", []string{"ls"}, nil},
		{"count below 0", 1 << 31, "/bin/ls\x00ls\x00", nil, nil},
		{"no path", 1, "", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			args, env := decodeProcArgs(append(make(sample, 4).u32(0, test.n), test.text...))
			equal(t, "arguments", args, test.args)
			equal(t, "environment", env, test.env)
		})
	}
}

func TestDecodeDarwinFiles(t *testing.T) {
	list := make(sample, 24).u32(0, 3).u32(4, 1).u32(8, 4).u32(12, 2).u32(16, 5).u32(20, 1)
	equal(t, "descriptors", decodeFDList(list), []int{3, 5})
	f, ok := decodeFDPath(make(sample, 1200).u32(0, 3).text(176, "/tmp/x"), 3)
	equal(t, "file", f, procFile{3, "/tmp/x", true, true})
	if !ok {
		t.Error("a file with a path is not a file")
	}
	region := make(sample, 1272).u32(0, 5).u64(16, 0x2000).u32(36, 3).u32(48, 1).u32(60, 1).u64(80, 0x4000).u64(88, 0x8000).
		u64(104, 7).text(248, "/bin/sh")
	m, ok := decodeRegion(region, 16384)
	equal(t, "map", m, procMap{start: 0x4000, end: 0xc000, offset: 0x2000, perms: "r-xp", inode: 7, path: "/bin/sh", rss: 49152, dirty: 16384})
	if !ok {
		t.Error("a region is not a map")
	}
	m, _ = decodeRegion(region.text(248, "").u32(32, 30).u32(60, 5), 16384)
	if m.path != "[stack]" || m.perms != "r-xs" {
		t.Errorf("a shared stack: %+v", m)
	}
	if _, ok := decodeRegion(region.u64(80, 1<<64-16), 16384); ok {
		t.Error("a region past the last address is a map")
	}
}

func TestDecodeDarwinSystem(t *testing.T) {
	const p = 16384
	b := make(sample, 144).u32(0, 10).u32(4, 20).u32(8, 30).u64(32, 5).u64(40, 6).u64(48, 7).u32(88, 1).u64(112, 8).u64(120, 9).u32(136, 40)
	var got procSystem
	decodeVMStatistics(b, p, &got)
	equal(t, "system", got, procSystem{
		mem:    memSizes{free: 10 * p, active: 20 * p, inactive: 30 * p, cached: 41 * p, available: 51 * p},
		faults: 7, majorFaults: 5, pageIn: 5 * p, pageOut: 6 * p, swapIn: 8 * p, swapOut: 9 * p,
	})
	equal(t, "processors", decodeCPULoad(make(sample, 16).u32(0, 1).u32(4, 2).u32(8, 3).u32(12, 4)), cpuTimes{user: 1, nice: 4, system: 2, idle: 3})
	total, free := decodeSwapUsage(make(sample, 32).u64(0, 100).u64(8, 60).u64(16, 40))
	if total != 100 || free != 60 {
		t.Errorf("swap: got %d and %d", total, free)
	}
}

// windowsSample is a SYSTEM_PROCESS_INFORMATION with the threads in the
// given states and reasons of a wait.
func windowsSample(pid uint32, last bool, threads ...[2]uint32) sample {
	size := 256 + 80*len(threads)
	s := make(sample, size)
	if !last {
		s.u32(0, uint32(size))
	}
	s.u32(4, uint32(len(threads))).u64(8, 1<<20).u64(32, 133444736000000000).u64(40, 1e7).u64(48, 5e6)
	s.u32(72, 6).u64(80, uint64(pid)).u32(100, 2).u64(120, 1<<30).u32(128, 9).u64(144, 3<<20).u64(200, 2<<20)
	for i, th := range threads {
		s.u32(256+80*i+68, th[0]).u32(256+80*i+72, th[1])
	}
	return s
}

func TestDecodeWindowsProcs(t *testing.T) {
	b := slices.Concat(windowsSample(4, false, [2]uint32{5, 6}, [2]uint32{2, 0}), windowsSample(8, false, [2]uint32{5, 5}),
		windowsSample(12, true, [2]uint32{5, 5}, [2]uint32{5, 6}))
	got, err := decodeWindowsProcs(b)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "process", got[4], procInfo{
		pid: 4, session: 2, threads: 2, nice: 10, utime: time.Second, stime: 500 * time.Millisecond,
		start: time.Unix(1700000000, 0), minflt: 9, vsize: 1 << 30, rss: 3 << 20, shared: 2 << 20, data: 2 << 20, state: 'R',
	})
	if len(got) != 3 || got[8].state != 'T' || got[12].state != 'S' {
		t.Errorf("states: %+v", got)
	}
	for _, next := range []uint32{8, 1 << 30} {
		if _, err := decodeWindowsProcs(windowsSample(4, true).u32(0, next)); !errors.Is(err, errLayout) {
			t.Errorf("next entry at %d: got %v", next, err)
		}
	}
}

func TestDecodeWindowsSystem(t *testing.T) {
	cpus, intr := decodeWindowsCPUs(make(sample, 48).u64(0, 7e6).u64(8, 1e7).u64(16, 4e6).u64(24, 1e5).u64(32, 2e5).u32(40, 77))
	equal(t, "processors", cpus, []cpuTimes{{user: 40, system: 27, idle: 70, irq: 3}})
	equal(t, "interrupts", intr, uint64(77))
	var got procSystem
	decodeWindowsCounters(make(sample, 376).u32(48, 10).u32(52, 20).u32(60, 5).u32(80, 6).u32(96, 1).u32(104, 2).u32(164, 3).u32(296, 8), 4096, &got)
	equal(t, "counters", got, procSystem{
		mem:    memSizes{commitCharged: 40960, commitLimit: 81920, cached: 12288},
		faults: 5, majorFaults: 6, pageIn: 24576, pageOut: 12288, switches: 8,
	})
	var m memSizes
	decodeMemoryStatus(make(sample, 64).u32(0, 64).u64(8, 100).u64(16, 40).u64(24, 150).u64(32, 80), &m)
	equal(t, "memory", m, memSizes{total: 100, free: 40, available: 40, swapTotal: 50, swapFree: 40})
	equal(t, "users of a file", decodeUsers(make(sample, 24).u32(0, 2).u64(8, 4).u64(16, 8)), []int{4, 8})
	equal(t, "a count past the end", decodeUsers(make(sample, 16).u32(0, 9).u64(8, 4)), []int{4})
}

func TestWinEnviron(t *testing.T) {
	var b []byte
	for _, c := range utf16.Encode([]rune("=C:=C:\\x\x00A=1\x00B=\u00e9\U0001f600\x00\x00junk\x00")) {
		b = binary.NativeEndian.AppendUint16(b, c)
	}
	equal(t, "environment", winEnviron(b), []string{"A=1", "B=\u00e9\U0001f600"})
}

func TestNiceOfClass(t *testing.T) {
	for nice, want := range map[int]int{-20: -20, -19: -15, -11: -15, -10: -5, -1: -5, 0: 0, 1: 10, 14: 10, 15: 19, 19: 19} {
		if got := niceOfClass(classOfNice(nice)); got != want {
			t.Errorf("nice %d: got %d, want %d", nice, got, want)
		}
	}
	for priority, want := range map[int]int{24: -20, 13: -15, 11: -5, 8: 0, 9: 0, 6: 10, 4: 19, 0: 19} {
		if got := niceOf(priority); got != want {
			t.Errorf("base priority %d: got %d, want %d", priority, got, want)
		}
	}
}

func TestWinProtection(t *testing.T) {
	for protect, want := range map[uint32]string{1: "---p", 2: "r--p", 4: "rw-p", 8: "rw-p", 0x10: "--xp", 0x20: "r-xp", 0x40: "rwxp", 0x104: "rw-p"} {
		if got := winProtection(protect, false); got != want {
			t.Errorf("protection %#x: got %s, want %s", protect, got, want)
		}
	}
}

func TestFixParents(t *testing.T) {
	at := func(n int64) time.Time { return time.Unix(n, 0) }
	infos := []procInfo{{pid: 4, start: at(1)}, {pid: 8, ppid: 4, start: at(2)}, {pid: 12, ppid: 99, start: at(3)}, {pid: 16, ppid: 20, start: at(4)}, {pid: 20, ppid: 8, start: at(5)}}
	fixParents(infos)
	var got []int
	for _, p := range infos {
		got = append(got, p.ppid)
	}
	equal(t, "parents", got, []int{0, 4, 0, 0, 8})
}

func TestDecodeNumbers(t *testing.T) {
	equal(t, "load", loads(make(sample, 24).u32(0, 2048).u32(4, 1024).u32(8, 512).u64(16, 2048)), [3]float64{1, 0.5, 0.25})
	equal(t, "load of 32 bits", loads(make(sample, 20).u32(0, 2048).u32(16, 2048)), [3]float64{1, 0, 0})
	equal(t, "empty load", loads(nil), [3]float64{})
	b := make(sample, 80).u64(0, 128).u64(8, 256).u64(16, 384).u64(24, 512).u64(32, 640).u64(40, 1<<60)
	got := cpTimes(b, 128)
	equal(t, "processor", got[0], cpuTimes{user: 100, nice: 200, system: 300, irq: 400, idle: 500})
	if len(got) != 2 {
		t.Errorf("got %d processors, want 2", len(got))
	}
	boot, err := decodeTimeval(make(sample, 16).u64(0, 1700000000).u32(8, 250000))
	if err != nil || !boot.Equal(time.Unix(1700000000, 25e7)) {
		t.Errorf("time of the start: got %v and %v", boot, err)
	}
	if _, err := decodeTimeval(nil); !errors.Is(err, errLayout) {
		t.Errorf("no time: got %v", err)
	}
	equal(t, "numbers", []uint64{number(make(sample, 4).u32(0, 7)), number(make(sample, 8).u64(0, 8)), number(nil)}, []uint64{7, 8, 0})
	equal(t, "pages", []uint64{pages(3, 4096), pages(1<<60, 4096)}, []uint64{12288, 0})
	equal(t, "time past the end", (record(make(sample, 16).u64(0, 1<<63))).timeval(0), time.Duration(0))
}

// FuzzDecode gives random bytes to each decoder. None of them can stop the
// program or give a map that ends before it starts.
func FuzzDecode(f *testing.F) {
	f.Add([]byte(freebsdSample(50)))
	f.Add([]byte(darwinSample()))
	f.Add([]byte(windowsSample(4, true, [2]uint32{2, 0})))
	f.Add([]byte(make(sample, 680)))
	f.Add([]byte(make(sample, 1272)))
	f.Fuzz(func(t *testing.T, b []byte) {
		var infos []procInfo
		for _, decode := range []func() ([]procInfo, error){
			func() ([]procInfo, error) { return decodeFreeBSDProcs(b, 4096) },
			func() ([]procInfo, error) { return decodeNetBSDProcs(b, 4096) },
			func() ([]procInfo, error) { return decodeDarwinProcs(b) },
			func() ([]procInfo, error) {
				m, err := decodeWindowsProcs(b)
				for _, p := range m {
					infos = append(infos, p)
				}
				return nil, err
			},
		} {
			got, _ := decode()
			infos = append(infos, got...)
		}
		fixParents(infos)
		for i := range infos {
			decodeTaskInfo(b, 1e9, &infos[i])
			infos[i].stat(time.Unix(0, 0))
			infos[i].status()
		}
		var maps []procMap
		for _, decode := range []func() ([]procMap, error){
			func() ([]procMap, error) { return decodeFreeBSDMaps(b, 4096) },
			func() ([]procMap, error) { return decodeNetBSDMaps(b) },
		} {
			got, _ := decode()
			maps = append(maps, got...)
		}
		if m, ok := decodeRegion(b, 4096); ok && m.end <= m.start {
			t.Errorf("a region ends at %#x and starts at %#x", m.end, m.start)
		}
		formatMaps(maps, true)
		_, _ = decodeFreeBSDFiles(b)
		decodeFreeBSDSwap(b)
		decodeFDList(b)
		decodeFDPath(b, 0)
		decodeProcArgs(b)
		decodeUsers(b)
		winEnviron(b)
		loads(b)
		var s procSystem
		_ = decodeUvmexp(b, &s)
		decodeVMStatistics(b, 4096, &s)
		decodeWindowsCounters(b, 4096, &s)
		decodeMemoryStatus(b, &s.mem)
		s.cpus = cpTimes(b, 128)
		s.total = decodeCPULoad(b)
		s.stat(infos)
		_, _ = s.meminfo()
		s.vmstat()
		_, _ = decodeTimeval(b)
	})
}
