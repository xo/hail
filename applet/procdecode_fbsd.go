package applet

import (
	"errors"
	"fmt"
	"time"
)

// The structures of FreeBSD 13 and later, from <sys/user.h> and
// <vm/vm_param.h>.

// The size of struct kinfo_proc and the offsets of its fields.
const (
	fbsdProcSize = 1088

	fbsdProcPID        = 72
	fbsdProcPPID       = 76
	fbsdProcPGID       = 80
	fbsdProcTPGID      = 84
	fbsdProcSID        = 88
	fbsdProcSiglist    = 104
	fbsdProcSigmask    = 120
	fbsdProcSigignore  = 136
	fbsdProcSigcatch   = 152
	fbsdProcUID        = 168
	fbsdProcRUID       = 172
	fbsdProcSVUID      = 176
	fbsdProcRGID       = 180
	fbsdProcSVGID      = 184
	fbsdProcNgroups    = 188
	fbsdProcGroups     = 192
	fbsdProcVSize      = 256
	fbsdProcRSS        = 264
	fbsdProcText       = 280
	fbsdProcData       = 288
	fbsdProcStack      = 296
	fbsdProcAcflag     = 306
	fbsdProcStart      = 336
	fbsdProcStat       = 388
	fbsdProcNice       = 389
	fbsdProcWmesg      = 411
	fbsdProcComm       = 447
	fbsdProcTdev       = 560
	fbsdProcLastCPU    = 572
	fbsdProcThreads    = 596
	fbsdProcRusage     = 608
	fbsdProcRusageKids = 752
	fbsdProcTdflags    = 1080

	// The offsets in struct rusage.
	rusageUtime  = 0
	rusageStime  = 16
	rusageMinflt = 64
	rusageMajflt = 72

	fbsdMaxGroups = 16
	fbsdWmesgLen  = 8
	fbsdCommLen   = 19
	// fbsdSleepIntr is TDF_SINTR, a sleep that a signal can end.
	fbsdSleepIntr = 0x8
)

// The bits of the accounting flags of the BSD systems and macOS: a fork
// without an exec, and the use of the rights of the superuser.
const (
	acctFork = 0x1
	acctSU   = 0x2
)

// errLayout is the error of a structure whose size is not the one that this
// code knows.
var errLayout = errors.New("unknown layout of a structure of the kernel")

// decodeFreeBSDProcs returns the processes in b, an array of struct
// kinfo_proc. page is the size of a page.
func decodeFreeBSDProcs(b []byte, page uint64) ([]procInfo, error) {
	var infos []procInfo
	for len(b) >= 4 {
		// The first field holds the size of the structure.
		if n := record(b).i32(0); n != fbsdProcSize || n > len(b) {
			return nil, fmt.Errorf("kinfo_proc of %d bytes: %w", n, errLayout)
		}
		infos = append(infos, freeBSDProc(b[:fbsdProcSize], page))
		b = b[fbsdProcSize:]
	}
	return infos, nil
}

// freeBSDProc returns the process of the struct kinfo_proc r.
func freeBSDProc(r record, page uint64) procInfo {
	acct := r.u16(fbsdProcAcflag)
	p := procInfo{
		pid: r.i32(fbsdProcPID), ppid: r.i32(fbsdProcPPID),
		pgrp: r.i32(fbsdProcPGID), session: r.i32(fbsdProcSID),
		tty: r.u64(fbsdProcTdev), tpgid: r.i32(fbsdProcTPGID),
		uids:   [3]int{r.id(fbsdProcRUID), r.id(fbsdProcUID), r.id(fbsdProcSVUID)},
		gids:   [3]int{r.id(fbsdProcRGID), r.id(fbsdProcGroups), r.id(fbsdProcSVGID)},
		comm:   r.text(fbsdProcComm, fbsdCommLen+1),
		forked: acct&acctFork != 0, super: acct&acctSU != 0,
		minflt: r.u64(fbsdProcRusage + rusageMinflt), majflt: r.u64(fbsdProcRusage + rusageMajflt),
		utime: r.timeval(fbsdProcRusage + rusageUtime), stime: r.timeval(fbsdProcRusage + rusageStime),
		cutime: r.timeval(fbsdProcRusageKids + rusageUtime), cstime: r.timeval(fbsdProcRusageKids + rusageStime),
		nice: int(int8(r.u8(fbsdProcNice))), threads: r.i32(fbsdProcThreads), cpu: r.i32(fbsdProcLastCPU),
		start: epoch(r.timeval(fbsdProcStart)),
		vsize: r.u64(fbsdProcVSize), rss: pages(r.u64(fbsdProcRSS), page),
		text: pages(r.u64(fbsdProcText), page), data: pages(r.u64(fbsdProcData), page), stack: pages(r.u64(fbsdProcStack), page),
		// The masks hold 128 signals. Linux shows the first 64.
		pending: r.u64(fbsdProcSiglist), blocked: r.u64(fbsdProcSigmask),
		ignored: r.u64(fbsdProcSigignore), caught: r.u64(fbsdProcSigcatch),
	}
	if p.tty == 1<<64-1 {
		// NODEV says that the process has no terminal.
		p.tty = 0
	}
	if p.tty == 0 {
		p.tpgid = noID
	}
	for i := range min(int(int16(r.u16(fbsdProcNgroups))), fbsdMaxGroups) {
		p.groups = append(p.groups, r.id(fbsdProcGroups+4*i))
	}
	p.state = 'S'
	switch r.u8(fbsdProcStat) {
	case 1, 2: // SIDL, a process that fork makes, and SRUN.
		p.state = 'R'
	case 3: // SSLEEP
		p.wchan = r.text(fbsdProcWmesg, fbsdWmesgLen+1)
		if r.u64(fbsdProcTdflags)&fbsdSleepIntr == 0 {
			p.state = 'D'
		}
	case 4: // SSTOP
		p.state = 'T'
	case 5: // SZOMB
		p.state = 'Z'
	case 6: // SWAIT, a thread of interrupts that waits for one.
		p.state = 'I'
	case 7: // SLOCK
		p.state = 'D'
	}
	return p
}

// The offsets of struct kinfo_file, whose records have their own size.
const (
	fbsdFileFD    = 8
	fbsdFileFlags = 16
	fbsdFilePath  = 368

	fbsdFileRead  = 1
	fbsdFileWrite = 2

	// The numbers of the folders and the program in place of a
	// descriptor.
	fbsdFDCwd  = -1
	fbsdFDRoot = -2
)

// maxPath is PATH_MAX of the BSD systems and MAXPATHLEN of macOS.
const maxPath = 1024

// fbsdRecords returns the records of b, each of which starts with its own
// size, and holds at least least bytes. The kernel can end the array with a
// record of the size 0.
func fbsdRecords(b []byte, least int) ([]record, error) {
	var recs []record
	for len(b) >= 4 {
		n := record(b).i32(0)
		if n == 0 {
			break
		}
		if n < least || n > len(b) {
			return nil, fmt.Errorf("record of %d bytes: %w", n, errLayout)
		}
		recs = append(recs, record(b[:n]))
		b = b[n:]
	}
	return recs, nil
}

// decodeFreeBSDFiles returns the files with a path in b, the records of
// struct kinfo_file. The folders of the process have a descriptor below 0.
func decodeFreeBSDFiles(b []byte) ([]procFile, error) {
	recs, err := fbsdRecords(b, fbsdFilePath)
	if err != nil {
		return nil, fmt.Errorf("kinfo_file: %w", err)
	}
	var files []procFile
	for _, r := range recs {
		f := procFile{fd: r.i32(fbsdFileFD), path: r.text(fbsdFilePath, maxPath)}
		if f.path == "" {
			continue
		}
		flags := r.u32(fbsdFileFlags)
		f.read, f.write = flags&fbsdFileRead != 0, flags&fbsdFileWrite != 0
		files = append(files, f)
	}
	return files, nil
}

// The offsets of struct kinfo_vmentry, whose records have their own size.
const (
	fbsdMapStart   = 8
	fbsdMapEnd     = 16
	fbsdMapOffset  = 24
	fbsdMapInode   = 32
	fbsdMapFlags   = 44
	fbsdMapRSS     = 48
	fbsdMapPrivate = 52
	fbsdMapProt    = 56
	fbsdMapPath    = 136

	fbsdMapCOW       = 0x1
	fbsdMapNeedsCopy = 0x2
	fbsdMapGrowsDown = 0x20
)

// decodeFreeBSDMaps returns the maps in b, the records of struct
// kinfo_vmentry. page is the size of a page.
func decodeFreeBSDMaps(b []byte, page uint64) ([]procMap, error) {
	recs, err := fbsdRecords(b, fbsdMapPath)
	if err != nil {
		return nil, fmt.Errorf("kinfo_vmentry: %w", err)
	}
	var maps []procMap
	for _, r := range recs {
		flags := r.u32(fbsdMapFlags)
		m := procMap{
			start: r.u64(fbsdMapStart), end: r.u64(fbsdMapEnd), offset: r.u64(fbsdMapOffset), inode: r.u64(fbsdMapInode),
			path: r.text(fbsdMapPath, maxPath), rss: pages(uint64(r.u32(fbsdMapRSS)), page),
		}
		// A map of a file that does not copy on a write is shared. The
		// kernel does not say so for memory without a file.
		m.perms = protection(r.u32(fbsdMapProt), m.path != "" && flags&(fbsdMapCOW|fbsdMapNeedsCopy) == 0)
		if m.path == "" && flags&fbsdMapGrowsDown != 0 {
			m.path = stackName
		}
		maps = append(maps, m)
	}
	return maps, nil
}

// stackName is the name that Linux gives the map of the stack.
const stackName = "[stack]"

// decodeFreeBSDSwap returns the blocks and the used blocks of the device of
// swap in b, a struct xswdev.
func decodeFreeBSDSwap(b []byte) (blocks, used uint64) {
	const size, blockCount, usedCount = 32, 20, 24
	if r := record(b); len(b) >= size {
		return uint64(max(r.i32(blockCount), 0)), uint64(max(r.i32(usedCount), 0))
	}
	return 0, 0
}

// decodeTimeval returns the time of the struct timeval b, such as
// kern.boottime.
func decodeTimeval(b []byte) (time.Time, error) {
	if len(b) < 12 {
		return time.Time{}, fmt.Errorf("timeval of %d bytes: %w", len(b), errLayout)
	}
	return epoch(record(b).timeval(0)), nil
}

// decodeTimespec returns the time of the struct timespec b, which NetBSD
// gives for kern.boottime. The seconds have 64 bits on every machine.
func decodeTimespec(b []byte) (time.Time, error) {
	if len(b) < 12 {
		return time.Time{}, fmt.Errorf("timespec of %d bytes: %w", len(b), errLayout)
	}
	r := record(b)
	return time.Unix(int64(r.u64(0)), int64(r.u32(8))), nil
}
