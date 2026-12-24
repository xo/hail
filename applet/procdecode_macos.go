package applet

import (
	"fmt"
	"strings"
	"time"
)

// The structures of macOS, from <sys/sysctl.h>, <sys/proc_info.h> and
// <mach/vm_statistics.h>.

// The size of struct kinfo_proc and the offsets of its fields. The process
// comes first, as struct extern_proc, and then struct eproc.
const (
	macProcSize = 648

	macProcStart     = 0
	macProcStat      = 36
	macProcPID       = 40
	macProcSigignore = 232
	macProcSigcatch  = 236
	macProcSigmask   = 228
	macProcSiglist   = 208
	macProcNice      = 242
	macProcComm      = 243
	macProcAcflag    = 282

	macProcRUID    = 392
	macProcSVUID   = 396
	macProcRGID    = 400
	macProcSVGID   = 404
	macProcUID     = 420
	macProcNgroups = 424
	macProcGroups  = 428
	macProcPPID    = 560
	macProcPGID    = 564
	macProcTdev    = 572
	macProcTPGID   = 576
	macProcWmesg   = 592

	macMaxGroups = 16
	macCommLen   = 17
	macWmesgLen  = 8
	// macNoDev is NODEV.
	macNoDev = 1<<32 - 1
)

// decodeDarwinProcs returns the processes in b, an array of struct
// kinfo_proc. The structure has no times and no sizes: decodeTaskInfo adds
// them.
func decodeDarwinProcs(b []byte) ([]procInfo, error) {
	if len(b)%macProcSize != 0 {
		return nil, fmt.Errorf("kinfo_proc in %d bytes: %w", len(b), errLayout)
	}
	infos := make([]procInfo, 0, len(b)/macProcSize)
	for ; len(b) > 0; b = b[macProcSize:] {
		infos = append(infos, darwinProc(b[:macProcSize]))
	}
	return infos, nil
}

// darwinProc returns the process of the struct kinfo_proc r.
func darwinProc(r record) procInfo {
	acct := r.u16(macProcAcflag)
	p := procInfo{
		pid: r.i32(macProcPID), ppid: r.i32(macProcPPID), pgrp: r.i32(macProcPGID),
		tty: uint64(r.u32(macProcTdev)), tpgid: r.i32(macProcTPGID),
		uids:   [3]int{r.id(macProcRUID), r.id(macProcUID), r.id(macProcSVUID)},
		gids:   [3]int{r.id(macProcRGID), r.id(macProcGroups), r.id(macProcSVGID)},
		comm:   r.text(macProcComm, macCommLen),
		forked: acct&acctFork != 0, super: acct&acctSU != 0,
		nice:    int(int8(r.u8(macProcNice))),
		start:   epoch(r.timeval(macProcStart)),
		wchan:   r.text(macProcWmesg, macWmesgLen),
		pending: uint64(r.u32(macProcSiglist)), blocked: uint64(r.u32(macProcSigmask)),
		ignored: uint64(r.u32(macProcSigignore)), caught: uint64(r.u32(macProcSigcatch)),
	}
	if p.tty == macNoDev {
		p.tty = 0
	}
	if p.tty == 0 {
		p.tpgid = noID
	}
	for i := range min(int(int16(r.u16(macProcNgroups))), macMaxGroups) {
		p.groups = append(p.groups, r.id(macProcGroups+4*i))
	}
	// The kernel gives SRUN for a process that sleeps too. decodeTaskInfo
	// finds the processes that run.
	p.state = 'S'
	switch r.u8(macProcStat) {
	case 4: // SSTOP
		p.state = 'T'
	case 5: // SZOMB
		p.state = 'Z'
	}
	return p
}

// The size of struct proc_taskinfo and the offsets of its fields.
const (
	macTaskSize = 96

	macTaskVSize   = 0
	macTaskRSS     = 8
	macTaskUser    = 16
	macTaskSystem  = 24
	macTaskFaults  = 52
	macTaskPageins = 56
	macTaskThreads = 84
	macTaskRunning = 88
)

// decodeTaskInfo adds to p the times, the sizes and the threads of the
// struct proc_taskinfo b. freq is the number of ticks of the clock of the
// kernel in a second, hw.tbfrequency.
func decodeTaskInfo(b []byte, freq uint64, p *procInfo) {
	if len(b) < macTaskSize {
		return
	}
	r := record(b)
	p.vsize, p.rss = r.u64(macTaskVSize), r.u64(macTaskRSS)
	p.utime, p.stime = machTime(r.u64(macTaskUser), freq), machTime(r.u64(macTaskSystem), freq)
	p.majflt = uint64(r.u32(macTaskPageins))
	p.minflt = uint64(r.u32(macTaskFaults)) - min(uint64(r.u32(macTaskFaults)), p.majflt)
	p.threads = r.i32(macTaskThreads)
	if p.state == 'S' && r.i32(macTaskRunning) > 0 {
		p.state = 'R'
	}
}

// machTime returns n ticks of a clock with freq ticks in a second.
func machTime(n, freq uint64) time.Duration {
	if freq == 0 {
		freq = uint64(time.Second)
	}
	if n/freq > maxSeconds {
		return 0
	}
	// The rest is below freq, which is at most some GHz, so the product
	// fits.
	return time.Duration(n/freq)*time.Second + time.Duration(float64(n%freq)/float64(freq)*float64(time.Second))
}

// decodeProcArgs returns the arguments and the environment in b, the answer
// of kern.procargs2: the count of the arguments, the path of the program,
// NULs up to a boundary, the arguments and the environment.
func decodeProcArgs(b []byte) (args, env []string) {
	n := record(b).i32(0)
	if len(b) < 4 || n < 0 {
		return nil, nil
	}
	_, rest, ok := strings.Cut(string(b[4:]), "\x00")
	if !ok {
		return nil, nil
	}
	rest = strings.TrimLeft(rest, "\x00")
	next := func() (string, bool) {
		s, after, ok := strings.Cut(rest, "\x00")
		rest = after
		return s, ok
	}
	for range n {
		s, ok := next()
		if !ok {
			return args, nil
		}
		args = append(args, s)
	}
	for {
		s, ok := next()
		if !ok || s == "" {
			// An empty string ends the environment. The strings of the
			// kernel for the loader follow it.
			return args, env
		}
		env = append(env, s)
	}
}

// The offsets in struct vnode_info_path, which holds the path of a file
// after the description of the file, and the sizes and the offsets of the
// structures that hold it.
const (
	// macVnodePathsSize is the size of struct proc_vnodepathinfo, with the
	// working folder and the root.
	macVnodePathsSize = 2352
	macVnodeCwd       = 152
	macVnodeRoot      = 1328

	// macFDSize is the size of struct proc_fdinfo.
	macFDSize  = 8
	macFDType  = 4
	macFDVnode = 1

	// macFDPathSize is the size of struct vnode_fdinfowithpath.
	macFDPathSize = 1200
	macFDFlags    = 0
	macFDPath     = 176
	macFDRead     = 1
	macFDWrite    = 2

	// macRegionSize is the size of struct proc_regionwithpathinfo.
	macRegionSize    = 1272
	macRegionProt    = 0
	macRegionOffset  = 16
	macRegionTag     = 32
	macRegionRSS     = 36
	macRegionDirty   = 48
	macRegionShare   = 60
	macRegionAddress = 80
	macRegionLength  = 88
	macRegionInode   = 104
	macRegionPath    = 248
	// macTagStack is VM_MEMORY_STACK, the tag of a stack.
	macTagStack = 30
	// The modes SM_SHARED and SM_TRUESHARED of a region.
	macShared     = 4
	macTrueShared = 5
)

// decodeFDList returns the descriptors of files in b, an array of struct
// proc_fdinfo.
func decodeFDList(b []byte) []int {
	var fds []int
	for ; len(b) >= macFDSize; b = b[macFDSize:] {
		if r := record(b); r.u32(macFDType) == macFDVnode {
			fds = append(fds, r.i32(0))
		}
	}
	return fds
}

// decodeFDPath returns the file fd of b, a struct vnode_fdinfowithpath. Its
// flags are FREAD and FWRITE.
func decodeFDPath(b []byte, fd int) (procFile, bool) {
	r := record(b)
	flags := r.u32(macFDFlags)
	f := procFile{fd: fd, path: r.text(macFDPath, maxPath), read: flags&macFDRead != 0, write: flags&macFDWrite != 0}
	return f, f.path != ""
}

// decodeRegion returns the map of b, a struct proc_regionwithpathinfo. page
// is the size of a page.
func decodeRegion(b []byte, page uint64) (procMap, bool) {
	if len(b) < macRegionSize {
		return procMap{}, false
	}
	r := record(b)
	start, size := r.u64(macRegionAddress), r.u64(macRegionLength)
	if size == 0 || start+size < start {
		return procMap{}, false
	}
	share := r.u32(macRegionShare)
	m := procMap{
		start: start, end: start + size, offset: r.u64(macRegionOffset), inode: r.u64(macRegionInode),
		perms: protection(r.u32(macRegionProt), share == macShared || share == macTrueShared),
		path:  r.text(macRegionPath, maxPath),
		rss:   pages(uint64(r.u32(macRegionRSS)), page), dirty: pages(uint64(r.u32(macRegionDirty)), page),
	}
	if m.path == "" && r.u32(macRegionTag) == macTagStack {
		m.path = stackName
	}
	return m, true
}

// macVMSize is the size of struct vm_statistics64 up to the count of
// uncompressed pages, which every release since OS X 10.9 gives.
const macVMSize = 144

// decodeVMStatistics fills the memory and the counts of s from b, a struct
// vm_statistics64. page is the size of a page.
func decodeVMStatistics(b []byte, page uint64, s *procSystem) {
	const (
		free, active, inactive            = 0, 4, 8
		pageins, pageouts, faults         = 32, 40, 48
		purgeable                         = 88
		swapins, swapouts, external, anon = 112, 120, 136, 140
	)
	if len(b) < macVMSize {
		return
	}
	r := record(b)
	size := func(off int) uint64 { return pages(uint64(r.u32(off)), page) }
	m := &s.mem
	m.free, m.active, m.inactive = size(free), size(active), size(inactive)
	// The pages of files, and the pages that their owner gave up, can go
	// back to the system. The free pages hold the pages of files that the
	// kernel read ahead.
	m.cached = size(external) + size(purgeable)
	m.available = m.free + m.cached
	s.faults, s.majorFaults = r.u64(faults), r.u64(pageins)
	s.pageIn, s.pageOut = pages(r.u64(pageins), page), pages(r.u64(pageouts), page)
	s.swapIn, s.swapOut = pages(r.u64(swapins), page), pages(r.u64(swapouts), page)
}

// macCPUSize is the size of struct host_cpu_load_info: four counts of
// ticks, of which a second has 100.
const macCPUSize = 16

// decodeCPULoad returns the times of the processors in b, a struct
// host_cpu_load_info: user, system, idle and nice.
func decodeCPULoad(b []byte) cpuTimes {
	r := record(b)
	return cpuTimes{user: uint64(r.u32(0)), system: uint64(r.u32(4)), idle: uint64(r.u32(8)), nice: uint64(r.u32(12))}
}

// decodeSwapUsage returns the size and the free bytes of the swap in b, a
// struct xsw_usage of vm.swapusage.
func decodeSwapUsage(b []byte) (total, free uint64) {
	const size, avail = 32, 8
	if len(b) < size {
		return 0, 0
	}
	r := record(b)
	return r.u64(0), r.u64(avail)
}
