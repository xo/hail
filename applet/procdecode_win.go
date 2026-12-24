package applet

import (
	"encoding/binary"
	"fmt"
	"time"
	"unicode/utf16"
)

// The structures of Windows of 64 bits, from <winternl.h> and <psapi.h>.
// NtQuerySystemInformation gives the times and the sizes of every process
// in one call, also of the processes that the user cannot open.

// The offsets of SYSTEM_PROCESS_INFORMATION, which its threads follow.
const (
	winProcNext      = 0
	winProcThreads   = 4
	winProcPrivate   = 8
	winProcCreate    = 32
	winProcUser      = 40
	winProcKernel    = 48
	winProcPriority  = 72
	winProcPID       = 80
	winProcSession   = 100
	winProcVSize     = 120
	winProcFaults    = 128
	winProcRSS       = 144
	winProcCommitted = 200
	winProcSize      = 256

	// The offsets of SYSTEM_THREAD_INFORMATION.
	winThreadSize  = 80
	winThreadState = 68
	winThreadWait  = 72
	// The state of a thread that runs, and the reason of the wait of one
	// that is suspended.
	winRunning   = 2
	winSuspended = 5
)

// winEpoch is the time of 1970 in the units of a FILETIME: 100 ns since
// 1601.
const winEpoch = 116444736000000000

// fileTime returns the time of the FILETIME n, or the zero time for 0 and
// for a time before 1970.
func fileTime(n uint64) time.Time {
	if n <= winEpoch || n-winEpoch > 1<<63/100 {
		return time.Time{}
	}
	return time.Unix(0, int64((n-winEpoch)*100))
}

// winTime returns the time of n units of 100 ns.
func winTime(n uint64) time.Duration {
	if n > 1<<62/100 {
		return 0
	}
	return time.Duration(n * 100)
}

// decodeWindowsProcs returns the processes in b, the answer of
// NtQuerySystemInformation for SystemProcessInformation, by their IDs. It
// leaves out the name, which is a pointer, the parent and the user.
func decodeWindowsProcs(b []byte) (map[int]procInfo, error) {
	infos := make(map[int]procInfo)
	for len(b) > 0 {
		if len(b) < winProcSize {
			return nil, fmt.Errorf("SYSTEM_PROCESS_INFORMATION in %d bytes: %w", len(b), errLayout)
		}
		r := record(b)
		next := int(r.u32(winProcNext))
		if next != 0 && next < winProcSize || next > len(b) {
			return nil, fmt.Errorf("SYSTEM_PROCESS_INFORMATION of %d bytes: %w", next, errLayout)
		}
		rec := r
		if next != 0 {
			rec = r[:next]
		}
		rss := rec.u64(winProcRSS)
		p := procInfo{
			pid: rec.i32(winProcPID), session: rec.i32(winProcSession), threads: rec.i32(winProcThreads),
			nice:  niceOf(rec.i32(winProcPriority)),
			utime: winTime(rec.u64(winProcUser)), stime: winTime(rec.u64(winProcKernel)),
			start: fileTime(rec.u64(winProcCreate)), minflt: uint64(rec.u32(winProcFaults)),
			vsize: rec.u64(winProcVSize), rss: rss, shared: rss - min(rec.u64(winProcPrivate), rss),
			data: rec.u64(winProcCommitted), state: threadState(rec),
		}
		infos[p.pid] = p
		if next == 0 {
			break
		}
		b = b[next:]
	}
	return infos, nil
}

// threadState returns the state of the process r from its threads: R when
// one runs, T when every one is suspended, and S otherwise.
func threadState(r record) byte {
	n := min(int(r.u32(winProcThreads)), (len(r)-winProcSize)/winThreadSize)
	suspended := n > 0
	for i := range n {
		off := winProcSize + i*winThreadSize
		if r.u32(off+winThreadState) == winRunning {
			return 'R'
		}
		if r.u32(off+winThreadWait) != winSuspended {
			suspended = false
		}
	}
	if suspended {
		return 'T'
	}
	return 'S'
}

// winClass is a priority class of Windows: its number, its base priority,
// and the nice value that hail gives it.
type winClass struct {
	class    uint32
	priority int
	nice     int
}

// winClasses holds the priority classes, from the highest to the lowest.
func winClasses() []winClass {
	return []winClass{
		{0x100, 24, -20}, // REALTIME_PRIORITY_CLASS
		{0x80, 13, -15},  // HIGH_PRIORITY_CLASS
		{0x8000, 10, -5}, // ABOVE_NORMAL_PRIORITY_CLASS
		{0x20, 8, 0},     // NORMAL_PRIORITY_CLASS
		{0x4000, 6, 10},  // BELOW_NORMAL_PRIORITY_CLASS
		{0x40, 4, 19},    // IDLE_PRIORITY_CLASS
	}
}

// niceOf returns the nice value for the base priority of a process.
func niceOf(priority int) int {
	for _, c := range winClasses() {
		if priority >= c.priority {
			return c.nice
		}
	}
	return 19
}

// niceOfClass returns the nice value of the priority class class.
func niceOfClass(class uint32) int {
	for _, c := range winClasses() {
		if c.class == class {
			return c.nice
		}
	}
	return 0
}

// classOfNice returns the priority class for the nice value nice. Only 0
// gives the normal class, and only -20 the class of real time, which can
// stop the rest of the system.
func classOfNice(nice int) uint32 {
	switch {
	case nice <= -20:
		return 0x100
	case nice < -10:
		return 0x80
	case nice < 0:
		return 0x8000
	case nice == 0:
		return 0x20
	case nice < 15:
		return 0x4000
	}
	return 0x40
}

// windowsCPUSize is the size of a
// SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION.
const windowsCPUSize = 48

// decodeWindowsCPUs returns the times of the processors in b, an array of
// SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION, and the count of interrupts.
// The time in the kernel holds the idle time and the time of interrupts.
func decodeWindowsCPUs(b []byte) (cpus []cpuTimes, interrupts uint64) {
	const idle, kernel, user, dpc, intr, count = 0, 8, 16, 24, 32, 40
	for ; len(b) >= windowsCPUSize; b = b[windowsCPUSize:] {
		r := record(b)
		t := func(off int) uint64 { return r.u64(off) / 100000 }
		c := cpuTimes{user: t(user), idle: t(idle), irq: t(dpc) + t(intr)}
		c.system = t(kernel) - min(t(kernel), c.idle+c.irq)
		cpus = append(cpus, c)
		interrupts += uint64(r.u32(count))
	}
	return cpus, interrupts
}

// decodeWindowsCounters fills the counts of s, and the memory that the
// system committed, from b, a SYSTEM_PERFORMANCE_INFORMATION. page is the
// size of a page.
func decodeWindowsCounters(b []byte, page uint64, s *procSystem) {
	const (
		committed, limit, faults           = 48, 52, 60
		reads, writes, mappedWrites, cache = 80, 96, 104, 164
		switches                           = 296
	)
	r := record(b)
	size := func(off int) uint64 { return pages(uint64(r.u32(off)), page) }
	s.mem.commitCharged, s.mem.commitLimit = size(committed), size(limit)
	s.mem.cached = size(cache)
	s.faults, s.majorFaults = uint64(r.u32(faults)), uint64(r.u32(reads))
	s.pageIn, s.pageOut = size(reads), size(writes)+size(mappedWrites)
	s.switches = uint64(r.u32(switches))
}

// decodeMemoryStatus fills the memory of m from b, a MEMORYSTATUSEX. The
// file of pages is the limit of the memory that the system can commit, less
// the memory itself.
func decodeMemoryStatus(b []byte, m *memSizes) {
	const total, avail, limit, left = 8, 16, 24, 32
	r := record(b)
	m.total, m.available = r.u64(total), r.u64(avail)
	m.free = m.available
	m.swapTotal = r.u64(limit) - min(r.u64(limit), m.total)
	m.swapFree = min(r.u64(left)-min(r.u64(left), m.available), m.swapTotal)
}

// decodeUsers returns the processes in b, a
// FILE_PROCESS_IDS_USING_FILE_INFORMATION: a count, and the IDs at the
// offset 8.
func decodeUsers(b []byte) []int {
	r := record(b)
	var pids []int
	for i := range min(int(r.u32(0)), (len(b)-min(len(b), 8))/8) {
		pids = append(pids, r.i32(8+8*i))
	}
	return pids
}

// The offsets in the block of the environment of a process of 64 bits, and
// in its parameters, that lead to its working folder and its environment.
const (
	winPEBParams  = 0x20
	winParamCwd   = 0x38
	winParamEnv   = 0x80
	winParamEnvSz = 0x3f0
	winParamSize  = winParamEnvSz + 8
)

// winString returns the length in bytes and the address of the
// UNICODE_STRING at the offset off of r.
func (r record) winString(off int) (n int, addr uint64) {
	return int(r.u16(off)), r.u64(off + 8)
}

// utf16Text returns the text of b, in UTF-16.
func utf16Text(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.NativeEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// winEnviron returns the variables of the block b, in UTF-16: strings that
// a NUL ends, and an empty string at the end. The names that start with "="
// hold the folders of the drives, and are left out.
func winEnviron(b []byte) []string {
	var env []string
	for _, s := range splitNUL([]byte(utf16Text(b))) {
		if s == "" {
			break
		}
		if s[0] != '=' {
			env = append(env, s)
		}
	}
	return env
}

// winProtection returns the permissions of a region for the constant PAGE_*
// protect. shared says that the region maps a file or shared memory.
func winProtection(protect uint32, shared bool) string {
	const read, write, exec = 1, 2, 4
	var bits uint32
	switch protect & 0xff {
	case 0x02: // PAGE_READONLY
		bits = read
	case 0x04, 0x08: // PAGE_READWRITE and PAGE_WRITECOPY
		bits = read | write
	case 0x10: // PAGE_EXECUTE
		bits = exec
	case 0x20: // PAGE_EXECUTE_READ
		bits = read | exec
	case 0x40, 0x80: // PAGE_EXECUTE_READWRITE and PAGE_EXECUTE_WRITECOPY
		bits = read | write | exec
	}
	return protection(bits, shared)
}

// fixParents sets the parent of a process to 0 when the parent ended.
// Windows keeps the ID of a parent that ended, and can give that ID to a
// new process. So a parent that started after its child is another process.
func fixParents(infos []procInfo) {
	starts := make(map[int]time.Time, len(infos))
	for _, p := range infos {
		starts[p.pid] = p.start
	}
	for i := range infos {
		p := &infos[i]
		start, ok := starts[p.ppid]
		if !ok || p.ppid == p.pid || start.After(p.start) {
			p.ppid = 0
		}
	}
}
