package applet

import (
	"encoding/binary"
	"fmt"
)

// The structures of OpenBSD, from <sys/sysctl.h>, <uvm/uvmexp.h>,
// <sys/mount.h>, <sys/sched.h> and <sys/msgbuf.h> of OpenBSD 8.0. The
// offsets come from a program of C that ran there.

// The size of struct kinfo_proc and the offsets of its fields.
const (
	// obsdProcSize is the part of the structure that hail reads, up to the
	// field p_pledge. The caller of the sysctl gives this size, and the
	// kernel cuts each element to it. The whole structure has 648 bytes, and
	// a kernel refuses a size above that of its own structure.
	obsdProcSize = 616

	obsdProcFlag      = 104
	obsdProcPID       = 108
	obsdProcPPID      = 112
	obsdProcSID       = 116
	obsdProcPGID      = 120
	obsdProcTPGID     = 124
	obsdProcUID       = 128
	obsdProcRUID      = 132
	obsdProcGID       = 136
	obsdProcRGID      = 140
	obsdProcGroups    = 144
	obsdProcNgroups   = 208
	obsdProcTdev      = 212
	obsdProcSiglist   = 288
	obsdProcSigmask   = 292
	obsdProcSigignore = 296
	obsdProcSigcatch  = 300
	obsdProcStat      = 304
	obsdProcNice      = 307
	obsdProcComm      = 312
	obsdProcWmesg     = 336
	obsdProcRSS       = 384
	obsdProcText      = 388
	obsdProcData      = 392
	obsdProcStack     = 396
	obsdProcStartSec  = 408
	obsdProcStartUsec = 416
	obsdProcUtime     = 420
	obsdProcStime     = 428
	obsdProcMinflt    = 472
	obsdProcMajflt    = 480
	obsdProcKidsTime  = 552
	obsdProcPSFlags   = 560
	obsdProcAcflag    = 564
	obsdProcSVUID     = 568
	obsdProcSVGID     = 572
	obsdProcCPU       = 592
	obsdProcTID       = 608

	obsdMaxGroups = 16
	obsdWmesgLen  = 8
	// obsdCommLen is MAXCOMLEN, the most bytes of the name of a command,
	// without the NUL.
	obsdCommLen = 23
	// obsdNzero is NZERO, which the nice value counts from.
	obsdNzero = 20
	// obsdSleepIntr is P_SINTR, a sleep that a signal can end.
	obsdSleepIntr = 0x80
	// obsdZombie is PS_ZOMBIE, a process that ended.
	obsdZombie = 0x40000
	// obsdNoDev is NODEV.
	obsdNoDev = 1<<32 - 1
	// obsdWholeProc is the p_tid of the element of a process. The elements
	// of its threads have their ID there.
	obsdWholeProc = -1
)

// decodeOpenBSDProcs returns the processes in b, an array of struct
// kinfo_proc of obsdProcSize bytes each. An element for each thread follows
// the element of its process, and only counts. page is the size of a page.
func decodeOpenBSDProcs(b []byte, page uint64) ([]procInfo, error) {
	if len(b)%obsdProcSize != 0 {
		return nil, fmt.Errorf("kinfo_proc in %d bytes: %w", len(b), errLayout)
	}
	var infos []procInfo
	for ; len(b) > 0; b = b[obsdProcSize:] {
		r := record(b[:obsdProcSize])
		if r.i32(obsdProcTID) == obsdWholeProc {
			infos = append(infos, openBSDProc(r, page))
			continue
		}
		if n := len(infos); n > 0 && infos[n-1].pid == r.i32(obsdProcPID) {
			infos[n-1].threads++
		}
	}
	return infos, nil
}

// openBSDProc returns the process of the struct kinfo_proc r, without the
// number of its threads.
func openBSDProc(r record, page uint64) procInfo {
	size := func(off int) uint64 { return pages(uint64(max(r.i32(off), 0)), page) }
	p := procInfo{
		pid: r.i32(obsdProcPID), ppid: r.i32(obsdProcPPID),
		pgrp: r.i32(obsdProcPGID), session: r.i32(obsdProcSID),
		tty: uint64(r.u32(obsdProcTdev)), tpgid: r.i32(obsdProcTPGID),
		uids:   [3]int{r.id(obsdProcRUID), r.id(obsdProcUID), r.id(obsdProcSVUID)},
		gids:   [3]int{r.id(obsdProcRGID), r.id(obsdProcGID), r.id(obsdProcSVGID)},
		comm:   r.text(obsdProcComm, obsdCommLen),
		forked: r.u32(obsdProcAcflag)&acctFork != 0,
		minflt: r.u64(obsdProcMinflt), majflt: r.u64(obsdProcMajflt),
		utime: r.timeval32(obsdProcUtime), stime: r.timeval32(obsdProcStime),
		// The kernel gives one time for the children, user and system.
		cutime: r.timeval32(obsdProcKidsTime),
		nice:   int(r.u8(obsdProcNice)) - obsdNzero,
		start:  epoch(seconds(r.u64(obsdProcStartSec), uint64(r.u32(obsdProcStartUsec)))),
		rss:    size(obsdProcRSS), text: size(obsdProcText), data: size(obsdProcData), stack: size(obsdProcStack),
		pending: uint64(r.u32(obsdProcSiglist)), blocked: uint64(r.u32(obsdProcSigmask)),
		ignored: uint64(r.u32(obsdProcSigignore)), caught: uint64(r.u32(obsdProcSigcatch)),
	}
	// The kernel gives the size of the map as 0. ps of OpenBSD shows this
	// sum.
	p.vsize = p.text + p.data + p.stack
	// A process that runs on no processor has the number KI_NOCPU.
	if n := r.u64(obsdProcCPU); n < 1<<16 {
		p.cpu = int(n)
	}
	if p.tty == obsdNoDev {
		p.tty = 0
	}
	if p.tty == 0 {
		p.tpgid = noID
	}
	for i := range min(int(int16(r.u16(obsdProcNgroups))), obsdMaxGroups) {
		p.groups = append(p.groups, r.id(obsdProcGroups+4*i))
	}
	p.state = 'S'
	switch r.u8(obsdProcStat) {
	case 1, 2, 7: // SIDL, SRUN and SONPROC, on a processor.
		p.state = 'R'
	case 3: // SSLEEP
		p.wchan = r.text(obsdProcWmesg, obsdWmesgLen)
		if r.u32(obsdProcFlag)&obsdSleepIntr == 0 {
			p.state = 'D'
		}
	case 4: // SSTOP
		p.state = 'T'
	case 5, 6: // SZOMB and SDEAD
		p.state = 'Z'
	}
	if r.u32(obsdProcPSFlags)&obsdZombie != 0 {
		p.state = 'Z'
	}
	return p
}

// decodeOpenBSDArgs returns the strings in b, which kern.procargs gives: an
// array of pointers of size bytes that a null pointer ends, and then the
// strings. The pointers are addresses in the buffer of the call. The first
// one points past the null pointer, which gives the address of the buffer.
func decodeOpenBSDArgs(b []byte, size int) []string {
	r := record(b)
	ptr := func(i int) uint64 {
		if size == 4 {
			return uint64(r.u32(4 * i))
		}
		return r.u64(8 * i)
	}
	var list []string
	base := ptr(0) - uint64(size)
	for i := 0; ptr(i) != 0; i++ {
		base -= uint64(size)
	}
	for i := 0; ptr(i) != 0; i++ {
		off := ptr(i) - base
		if off >= uint64(len(b)) {
			break
		}
		list = append(list, cText(b[off:]))
	}
	return list
}

// The size of struct kinfo_vmentry and the offsets of its fields, on a
// system with a long of 64 bits.
const (
	obsdMapSize = 80

	obsdMapStart   = 0
	obsdMapEnd     = 8
	obsdMapOffset  = 40
	obsdMapType    = 52
	obsdMapProt    = 56
	obsdMapInherit = 68

	// obsdMapStack is KVE_ET_STACK, the memory of a stack.
	obsdMapStack = 0x40
	// obsdMapShare is UVM_INH_SHARE, the inheritance of a shared map.
	obsdMapShare = 0
)

// openBSDMapEnd returns the end of the last map in b, where the next call
// goes on.
func openBSDMapEnd(b []byte) uint64 {
	return record(b).u64(len(b) - obsdMapSize + obsdMapEnd)
}

// decodeOpenBSDMaps returns the maps in b, an array of struct
// kinfo_vmentry. The kernel gives neither the files nor the resident pages.
func decodeOpenBSDMaps(b []byte) ([]procMap, error) {
	if len(b)%obsdMapSize != 0 {
		return nil, fmt.Errorf("kinfo_vmentry in %d bytes: %w", len(b), errLayout)
	}
	maps := make([]procMap, 0, len(b)/obsdMapSize)
	// stack is the index of the first map of the last stack. The threads
	// have stacks too, and the stack of the process is above them.
	stack, last := -1, -1
	for ; len(b) > 0; b = b[obsdMapSize:] {
		r := record(b[:obsdMapSize])
		m := procMap{start: r.u64(obsdMapStart), end: r.u64(obsdMapEnd), offset: r.u64(obsdMapOffset)}
		if m.start >= m.end {
			// The kernel keeps entries that map nothing.
			continue
		}
		m.perms = protection(r.u32(obsdMapProt), r.u32(obsdMapInherit) == obsdMapShare)
		if n := len(maps); r.u32(obsdMapType)&obsdMapStack != 0 {
			if last < 0 || last != n-1 || maps[last].end != m.start {
				stack = n
			}
			last = n
		}
		maps = append(maps, m)
	}
	for i := max(stack, 0); i <= last; i++ {
		maps[i].path = stackName
	}
	return maps, nil
}

// decodeOpenBSDUvmexp fills the memory and the counts of s from b, the
// struct uvmexp of vm.uvmexp, whose fields are numbers of 32 bits.
func decodeOpenBSDUvmexp(b []byte, s *procSystem) error {
	const (
		pageSize, npages, free, active, inactive = 0, 12, 16, 20, 24
		swpages, swpginuse                       = 104, 108
		faults, intrs, swtch                     = 132, 140, 144
		pageins, pgswapin, pgswapout, forks      = 156, 168, 172, 176
		pdpageouts                               = 320
	)
	if len(b) < pdpageouts+4 {
		return fmt.Errorf("uvmexp of %d bytes: %w", len(b), errLayout)
	}
	r := record(b)
	size := func(off int) uint64 { return pages(uint64(max(r.i32(off), 0)), uint64(r.u32(pageSize))) }
	// The kernel counts in an int, which goes below 0 after 2^31.
	n := func(off int) uint64 { return uint64(r.u32(off)) }
	m := &s.mem
	m.total, m.free = size(npages), size(free)
	m.active, m.inactive = size(active), size(inactive)
	m.available = m.free
	m.swapTotal = size(swpages)
	m.swapFree = m.swapTotal - min(size(swpginuse), m.swapTotal)
	s.interrupts, s.switches, s.forks = n(intrs), n(swtch), n(forks)
	s.faults, s.majorFaults = n(faults), n(pageins)
	s.swapIn, s.swapOut = size(pgswapin), size(pgswapout)
	s.pageOut = size(pdpageouts)
	return nil
}

// decodeOpenBSDCache adds the cache of the files to the memory m, from b,
// the struct bcachestats of vfs.generic.bcachestat. page is the size of a
// page.
func decodeOpenBSDCache(b []byte, page uint64, m *memSizes) {
	const numbufpages = 8
	// The kernel gives the pages of the cache back when memory is short.
	m.cached = pages(record(b).u64(numbufpages), page)
	m.available = m.free + m.cached
}

// decodeOpenBSDCPU returns the times of the processor in b, the struct
// cpustats of kern.cpustats. hz is the number of its ticks in a second. It
// reports false for a processor that is off.
func decodeOpenBSDCPU(b []byte, hz int) (cpuTimes, bool) {
	const (
		user, nice, sys, spin, intr, idle, flags = 0, 8, 16, 24, 32, 40, 48
		online                                   = 1
	)
	r := record(b)
	if r.u64(flags)&online == 0 {
		return cpuTimes{}, false
	}
	if hz <= 0 {
		hz = 100
	}
	t := func(off int) uint64 {
		n, h := r.u64(off), uint64(hz)
		return n/h*100 + n%h*100/h
	}
	// The kernel counts the time that it waits for a lock apart.
	return cpuTimes{user: t(user), nice: t(nice), system: t(sys) + t(spin), idle: t(idle), irq: t(intr)}, true
}

// decodeOpenBSDMessages returns the messages in b, a struct msgbuf, from the
// oldest to the newest. The structure holds five longs of size bytes, and
// then a ring of characters.
func decodeOpenBSDMessages(b []byte, size int) ([]byte, error) {
	const magic = 0x063061 // MSG_MAGIC
	r := record(b)
	long := func(i int) uint64 {
		if size == 4 {
			return uint64(r.u32(4 * i))
		}
		return r.u64(8 * i)
	}
	if len(b) < 5*size || long(0) != magic {
		return nil, fmt.Errorf("msgbuf of %d bytes: %w", len(b), errLayout)
	}
	next, length := long(1), long(3)
	ring := b[5*size:]
	if length > uint64(len(ring)) || next > length {
		return nil, fmt.Errorf("msgbuf of %d bytes: %w", len(b), errLayout)
	}
	ring = ring[:length]
	// The next character goes over the oldest one.
	return append(append(make([]byte, 0, length), ring[next:]...), ring[:next]...), nil
}

// putMapStart sets the first address that the kernel looks at, in the
// buffer b of a call that reads the maps.
func putMapStart(b []byte, start uint64) {
	binary.NativeEndian.PutUint64(b[obsdMapStart:], start)
}
