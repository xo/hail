package applet

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// openbsdSample is an element of kern.proc of OpenBSD 8.0, for the process
// pid when tid is -1, and for its thread tid otherwise.
func openbsdSample(pid uint32, tid int32) sample {
	s := make(sample, 616)
	s.u32(104, 0x80).u32(108, pid).u32(112, 1).u32(116, 42).u32(120, 40).u32(124, 41)
	s.u32(128, 1001).u32(132, 1000).u32(136, 101).u32(140, 100).u32(144, 5).u32(148, 6).u16(208, 2).u32(212, 0x500)
	s.u32(288, 1).u32(292, 2).u32(296, 4).u32(300, 8)
	s[304], s[307] = 3, 15
	s.text(312, "a-name-with-23-letters-").text(336, "kqread")
	s.u32(384, 10).u32(388, 3).u32(392, 4).u32(396, 5)
	s.u64(400, 1).u64(408, 1700000000).u32(416, 500000).u32(420, 1).u32(424, 20000).u32(428, 2).u32(432, 30000)
	s.u64(472, 11).u64(480, 12).u32(552, 3).u32(560, 2).u32(564, 1).u32(568, 1002).u32(572, 102)
	return s.u64(592, 1).u32(608, uint32(tid))
}

func TestDecodeOpenBSDProcs(t *testing.T) {
	b := slices.Concat(openbsdSample(50, -1), openbsdSample(50, 300001), openbsdSample(50, 300002), openbsdSample(51, -1), openbsdSample(51, 300003))
	got, err := decodeOpenBSDProcs(b, 4096)
	if err != nil {
		t.Fatal(err)
	}
	want := procInfo{
		pid: 50, ppid: 1, pgrp: 40, session: 42, tty: 0x500, tpgid: 41,
		uids: [3]int{1000, 1001, 1002}, gids: [3]int{100, 101, 102}, groups: []int{5, 6},
		state: 'S', comm: "a-name-with-23-letters-", forked: true, minflt: 11, majflt: 12,
		utime: 1020 * time.Millisecond, stime: 2030 * time.Millisecond, cutime: 3 * time.Second,
		nice: -5, threads: 2, cpu: 1, start: time.Unix(1700000000, 5e8),
		vsize: 12 * 4096, rss: 40960, text: 3 * 4096, data: 4 * 4096, stack: 5 * 4096, wchan: "kqread",
		pending: 1, blocked: 2, ignored: 4, caught: 8,
	}
	second := want
	second.pid, second.threads = 51, 1
	equal(t, "processes", got, []procInfo{want, second})
	if _, err := decodeOpenBSDProcs(b[:600], 4096); !errors.Is(err, errLayout) {
		t.Errorf("a short structure: got %v", err)
	}
}

func TestOpenBSDProcStates(t *testing.T) {
	for _, test := range []struct {
		stat           byte
		flag, psFlags  uint32
		tty            uint32
		cpu            uint64
		want           byte
		wantTTY        uint64
		wantCPU, tpgid int
	}{
		{1, 0, 0, 0x500, 1, 'R', 0x500, 1, 41},
		{2, 0, 0, 0x500, 1, 'R', 0x500, 1, 41},
		{3, 0x80, 0, 0x500, 1, 'S', 0x500, 1, 41},
		{3, 0, 0, 0x500, 1, 'D', 0x500, 1, 41},
		{4, 0, 0x40000000, 0x500, 1, 'T', 0x500, 1, 41},
		{7, 0, 0, 1<<32 - 1, 1, 'R', 0, 1, noID},
		// A process that ended has the state SDEAD, no terminal and no
		// processor.
		{6, 0x2000, 0x40008, 1<<32 - 1, 1<<64 - 1, 'Z', 0, 0, noID},
		{3, 0x80, 0x40000, 1<<32 - 1, 1<<64 - 1, 'Z', 0, 0, noID},
	} {
		s := openbsdSample(50, -1).u32(104, test.flag).u32(560, test.psFlags).u32(212, test.tty).u64(592, test.cpu)
		s[304] = test.stat
		p := openBSDProc(record(s), 4096)
		if p.state != test.want || p.tty != test.wantTTY || p.cpu != test.wantCPU || p.tpgid != test.tpgid {
			t.Errorf("state %d, flags %#x: got %c, terminal %#x, group %d, processor %d", test.stat, test.psFlags, p.state, p.tty, p.tpgid, p.cpu)
		}
	}
}

func TestDecodeOpenBSDArgs(t *testing.T) {
	// The pointers are addresses in the buffer of the call.
	const at = 0x21138aef000
	wide := make(sample, 40).u64(0, at+32).u64(8, at+35).u64(16, at+36)
	narrow := make(sample, 16).u32(0, 0x1010).u32(4, 0x1013).u32(8, 0x1014)
	text := "ls\x00\x00-l\x00"
	for _, test := range []struct {
		name string
		b    []byte
		size int
		want []string
	}{
		{"64 bits", append(wide[:32:32], text...), 8, []string{"ls", "", "-l"}},
		{"32 bits", append(narrow, text...), 4, []string{"ls", "", "-l"}},
		{"none", make(sample, 8), 8, nil},
		{"empty", nil, 8, nil},
		{"a pointer past the end", make(sample, 32).u64(0, at+24).u64(8, at+99), 8, []string{""}},
		{"no null pointer", make(sample, 16).u64(0, at).u64(8, at), 8, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			equal(t, "arguments", decodeOpenBSDArgs(test.b, test.size), test.want)
		})
	}
}

func TestDecodeOpenBSDMaps(t *testing.T) {
	rec := func(start, end, off uint64, etype, prot, inherit uint32) sample {
		return make(sample, 80).u64(0, start).u64(8, end).u64(40, off).u32(52, etype).u32(56, prot).u32(68, inherit)
	}
	b := slices.Concat(
		rec(0x1000, 0x1000, 0, 0x8000, 0, 0),
		rec(0x2000, 0x4000, 0x6000, 0x840d, 4, 1),
		rec(0x4000, 0x5000, 0, 0x8001, 3, 0),
		// The stack of a thread, and then the stack of the process in two
		// maps after its guard.
		rec(0x6000, 0x8000, 0, 0x8044, 3, 1),
		rec(0x9000, 0xa000, 0, 0x840c, 0, 1),
		rec(0xa000, 0xb000, 0, 0x8444, 3, 1),
		rec(0xb000, 0xc000, 0, 0x8444, 3, 1),
	)
	got, err := decodeOpenBSDMaps(b)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "maps", got, []procMap{
		{start: 0x2000, end: 0x4000, offset: 0x6000, perms: "--xp"},
		{start: 0x4000, end: 0x5000, perms: "rw-s"},
		{start: 0x6000, end: 0x8000, perms: "rw-p"},
		{start: 0x9000, end: 0xa000, perms: "---p"},
		{start: 0xa000, end: 0xb000, perms: "rw-p", path: "[stack]"},
		{start: 0xb000, end: 0xc000, perms: "rw-p", path: "[stack]"},
	})
	if end := openBSDMapEnd(b); end != 0xc000 {
		t.Errorf("end %#x, want 0xc000", end)
	}
	if got, err := decodeOpenBSDMaps(nil); err != nil || len(got) != 0 {
		t.Errorf("no maps: %v, %v", got, err)
	}
	if _, err := decodeOpenBSDMaps(b[:79]); !errors.Is(err, errLayout) {
		t.Errorf("a short structure: got %v", err)
	}
}

func TestDecodeOpenBSDSystem(t *testing.T) {
	s := make(sample, 344)
	for off, v := range map[int]uint32{0: 4096, 12: 1000, 16: 100, 20: 200, 24: 50, 104: 500, 108: 100, 132: 9, 140: 1 << 31, 144: 7,
		156: 6, 168: 5, 172: 4, 176: 3, 320: 2} {
		s.u32(off, v)
	}
	var got procSystem
	if err := decodeOpenBSDUvmexp(s, &got); err != nil {
		t.Fatal(err)
	}
	const p = 4096
	decodeOpenBSDCache(make(sample, 104).u64(0, 70).u64(8, 60), p, &got.mem)
	equal(t, "system", got, procSystem{
		mem: memSizes{total: 1000 * p, free: 100 * p, available: 160 * p, cached: 60 * p, active: 200 * p, inactive: 50 * p,
			swapTotal: 500 * p, swapFree: 400 * p},
		faults: 9, interrupts: 1 << 31, switches: 7, majorFaults: 6, swapIn: 5 * p, swapOut: 4 * p, forks: 3, pageOut: 2 * p,
	})
	if err := decodeOpenBSDUvmexp(s[:300], &got); !errors.Is(err, errLayout) {
		t.Errorf("a short structure: got %v", err)
	}
	cpu := make(sample, 56).u64(0, 200).u64(8, 2).u64(16, 40).u64(24, 6).u64(32, 8).u64(40, 1000).u64(48, 1)
	c, ok := decodeOpenBSDCPU(cpu, 200)
	if want := (cpuTimes{user: 100, nice: 1, system: 23, idle: 500, irq: 4}); !ok || c != want {
		t.Errorf("processor: got %+v, %v, want %+v", c, ok, want)
	}
	if _, ok := decodeOpenBSDCPU(cpu.u64(48, 0), 200); ok {
		t.Error("a processor that is off has times")
	}
}

func TestDecodeOpenBSDMessages(t *testing.T) {
	ring := func(next uint64, text string, room int) sample {
		s := append(make(sample, 40).u64(0, 0x063061).u64(8, next).u64(24, uint64(len(text))), text...)
		return append(s, make([]byte, room)...)
	}
	for _, test := range []struct {
		name string
		b    []byte
		want string
	}{
		{"a buffer that is not full", ring(4, "abc\n\x00\x00", 3), "\x00\x00abc\n"},
		{"a buffer that began again", ring(3, "ef\ncd\n", 0), "cd\nef\n"},
		{"the next character at the end", ring(4, "abc\n", 0), "abc\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := decodeOpenBSDMessages(test.b, 8)
			if err != nil || string(got) != test.want {
				t.Errorf("got %q, %v, want %q", got, err, test.want)
			}
		})
	}
	narrow := append(make(sample, 20).u32(0, 0x063061).u32(4, 1).u32(12, 3), "c\nb"...)
	if got, err := decodeOpenBSDMessages(narrow, 4); err != nil || string(got) != "\nbc" {
		t.Errorf("32 bits: got %q, %v", got, err)
	}
	for name, b := range map[string][]byte{
		"empty": nil, "no magic": make(sample, 60), "a ring past the end": ring(1, "abc\n", 0)[:42], "a position past the ring": ring(9, "abc\n", 9),
	} {
		if _, err := decodeOpenBSDMessages(b, 8); !errors.Is(err, errLayout) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
