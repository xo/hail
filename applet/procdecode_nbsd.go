package applet

import "fmt"

// The structures of NetBSD 9 and later, from <sys/sysctl.h> and
// <uvm/uvm_extern.h>. Their fields have the same sizes on every machine.
// The caller of the sysctl gives the size of an element, and a kernel with a
// shorter structure leaves the end of each element 0.

// The size of struct kinfo_proc2 and the offsets of its fields.
const (
	nbsdProcSize = 680

	nbsdProcFlag      = 112
	nbsdProcPID       = 116
	nbsdProcPPID      = 120
	nbsdProcSID       = 124
	nbsdProcPGID      = 128
	nbsdProcTPGID     = 132
	nbsdProcUID       = 136
	nbsdProcRUID      = 140
	nbsdProcGID       = 144
	nbsdProcRGID      = 148
	nbsdProcGroups    = 152
	nbsdProcNgroups   = 216
	nbsdProcTdev      = 220
	nbsdProcSiglist   = 296
	nbsdProcSigmask   = 312
	nbsdProcSigignore = 328
	nbsdProcSigcatch  = 344
	nbsdProcStat      = 360
	nbsdProcNice      = 363
	nbsdProcAcflag    = 366
	nbsdProcComm      = 368
	nbsdProcWmesg     = 392
	nbsdProcRSS       = 432
	nbsdProcText      = 436
	nbsdProcData      = 440
	nbsdProcStack     = 444
	nbsdProcStart     = 456
	nbsdProcUtime     = 464
	nbsdProcStime     = 472
	nbsdProcMinflt    = 512
	nbsdProcMajflt    = 520
	nbsdProcKidsTime  = 592
	nbsdProcCPU       = 600
	nbsdProcThreads   = 616
	nbsdProcRealStat  = 632
	nbsdProcSVUID     = 640
	nbsdProcSVGID     = 644
	nbsdProcVSize     = 672

	nbsdMaxGroups = 16
	nbsdCommLen   = 24
	nbsdWmesgLen  = 8
	// nbsdNzero is NZERO, which the nice value counts from.
	nbsdNzero = 20
	// nbsdSleepIntr is L_SINTR, a sleep that a signal can end.
	nbsdSleepIntr = 0x80
	// nbsdNoDev is NODEV in 32 bits.
	nbsdNoDev = 1<<32 - 1
	// nbsdZombie is SZOMB, the state of a process that ended.
	nbsdZombie = 5
)

// decodeNetBSDProcs returns the processes in b, an array of struct
// kinfo_proc2 of nbsdProcSize bytes each. page is the size of a page.
func decodeNetBSDProcs(b []byte, page uint64) ([]procInfo, error) {
	if len(b)%nbsdProcSize != 0 {
		return nil, fmt.Errorf("kinfo_proc2 in %d bytes: %w", len(b), errLayout)
	}
	infos := make([]procInfo, 0, len(b)/nbsdProcSize)
	for ; len(b) > 0; b = b[nbsdProcSize:] {
		infos = append(infos, netBSDProc(b[:nbsdProcSize], page))
	}
	return infos, nil
}

// netBSDProc returns the process of the struct kinfo_proc2 r.
func netBSDProc(r record, page uint64) procInfo {
	size := func(off int) uint64 { return pages(uint64(max(r.i32(off), 0)), page) }
	acct := r.u16(nbsdProcAcflag)
	p := procInfo{
		pid: r.i32(nbsdProcPID), ppid: r.i32(nbsdProcPPID),
		pgrp: r.i32(nbsdProcPGID), session: r.i32(nbsdProcSID),
		tty: uint64(r.u32(nbsdProcTdev)), tpgid: r.i32(nbsdProcTPGID),
		uids:   [3]int{r.id(nbsdProcRUID), r.id(nbsdProcUID), r.id(nbsdProcSVUID)},
		gids:   [3]int{r.id(nbsdProcRGID), r.id(nbsdProcGID), r.id(nbsdProcSVGID)},
		comm:   r.text(nbsdProcComm, nbsdCommLen),
		forked: acct&acctFork != 0, super: acct&acctSU != 0,
		minflt: r.u64(nbsdProcMinflt), majflt: r.u64(nbsdProcMajflt),
		utime: r.timeval32(nbsdProcUtime), stime: r.timeval32(nbsdProcStime),
		// The kernel gives one time for the children, user and system.
		cutime: r.timeval32(nbsdProcKidsTime),
		nice:   int(r.u8(nbsdProcNice)) - nbsdNzero, threads: int(min(r.u64(nbsdProcThreads), 1<<30)),
		start: epoch(r.timeval32(nbsdProcStart)),
		vsize: pages(r.u64(nbsdProcVSize), page), rss: size(nbsdProcRSS),
		text: size(nbsdProcText), data: size(nbsdProcData), stack: size(nbsdProcStack),
		pending: r.u64(nbsdProcSiglist), blocked: r.u64(nbsdProcSigmask),
		ignored: r.u64(nbsdProcSigignore), caught: r.u64(nbsdProcSigcatch),
	}
	// A thread that runs on no processor has the number -1.
	if n := r.u64(nbsdProcCPU); n < 1<<16 {
		p.cpu = int(n)
	}
	if p.tty == nbsdNoDev {
		p.tty = 0
	}
	if p.tty == 0 {
		p.tpgid = noID
	}
	for i := range min(int(int16(r.u16(nbsdProcNgroups))), nbsdMaxGroups) {
		p.groups = append(p.groups, r.id(nbsdProcGroups+4*i))
	}
	p.state = 'S'
	switch r.u8(nbsdProcStat) {
	case 1, 2, 7: // LSIDL, LSRUN and LSONPROC, on a processor.
		p.state = 'R'
	case 3: // LSSLEEP
		p.wchan = r.text(nbsdProcWmesg, nbsdWmesgLen)
		if r.u32(nbsdProcFlag)&nbsdSleepIntr == 0 {
			p.state = 'D'
		}
	case 4: // LSSTOP
		p.state = 'T'
	case nbsdZombie:
		p.state = 'Z'
	}
	if r.u64(nbsdProcRealStat) == nbsdZombie {
		p.state = 'Z'
	}
	return p
}

// The size of struct kinfo_vmentry and the offsets of its fields.
const (
	nbsdMapSize = 1128

	nbsdMapStart  = 0
	nbsdMapEnd    = 8
	nbsdMapOffset = 16
	nbsdMapFlags  = 28
	nbsdMapProt   = 48
	nbsdMapInode  = 64
	nbsdMapPath   = 104

	nbsdMapCOW       = 0x1
	nbsdMapNeedsCopy = 0x2
)

// decodeNetBSDMaps returns the maps in b, an array of struct kinfo_vmentry
// of nbsdMapSize bytes each. The kernel does not give the resident pages.
func decodeNetBSDMaps(b []byte) ([]procMap, error) {
	if len(b)%nbsdMapSize != 0 {
		return nil, fmt.Errorf("kinfo_vmentry in %d bytes: %w", len(b), errLayout)
	}
	maps := make([]procMap, 0, len(b)/nbsdMapSize)
	for ; len(b) > 0; b = b[nbsdMapSize:] {
		r := record(b[:nbsdMapSize])
		m := procMap{
			start: r.u64(nbsdMapStart), end: r.u64(nbsdMapEnd), offset: r.u64(nbsdMapOffset),
			inode: r.u64(nbsdMapInode), path: r.text(nbsdMapPath, maxPath),
		}
		m.perms = protection(r.u32(nbsdMapProt), m.path != "" && r.u32(nbsdMapFlags)&(nbsdMapCOW|nbsdMapNeedsCopy) == 0)
		maps = append(maps, m)
	}
	return maps, nil
}

// decodeUvmexp fills the memory and the counts of s from b, the struct
// uvmexp_sysctl of vm.uvmexp2, whose fields are numbers of 64 bits.
func decodeUvmexp(b []byte, s *procSystem) error {
	const (
		pageSize, npages, free, active, inactive = 0, 24, 32, 40, 48
		swpages, swpginuse                       = 136, 144
		faults, intrs, swtch                     = 192, 208, 216
		pageins, pgswapin, pgswapout, forks      = 240, 264, 272, 280
		pdpageouts, filepages, execpages         = 544, 576, 584
	)
	if len(b) < execpages+8 {
		return fmt.Errorf("uvmexp_sysctl of %d bytes: %w", len(b), errLayout)
	}
	r := record(b)
	size := func(off int) uint64 { return pages(r.u64(off), r.u64(pageSize)) }
	m := &s.mem
	m.total, m.free = size(npages), size(free)
	m.active, m.inactive = size(active), size(inactive)
	// The pages of files and of programs can go back to the disk.
	m.cached = size(filepages) + size(execpages)
	m.available = m.free + m.cached
	m.swapTotal = size(swpages)
	m.swapFree = m.swapTotal - min(size(swpginuse), m.swapTotal)
	s.interrupts, s.switches, s.forks = r.u64(intrs), r.u64(swtch), r.u64(forks)
	s.faults, s.majorFaults = r.u64(faults), r.u64(pageins)
	s.swapIn, s.swapOut = size(pgswapin), size(pgswapout)
	s.pageOut = size(pdpageouts)
	return nil
}
