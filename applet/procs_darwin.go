package applet

import (
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// This file holds the part Procs of macOS. The list of the processes and
// their arguments come from sysctl. The times, the sizes, the open files
// and the maps come from proc_pidinfo of libSystem, and the counters of the
// system from host_statistics64. golang.org/x/sys does not wrap these
// functions, so this file calls them as that module calls the rest of
// libSystem, without cgo.
//
// The system gives the times, the files and the maps of the processes of
// the user alone, and of every process to root.

//go:cgo_import_dynamic libc_proc_pidinfo proc_pidinfo "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_proc_pidfdinfo proc_pidfdinfo "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"

// The addresses of the trampolines in procs_darwin.s.
var (
	libc_proc_pidinfo_trampoline_addr      uintptr
	libc_proc_pidfdinfo_trampoline_addr    uintptr
	libc_mach_host_self_trampoline_addr    uintptr
	libc_host_statistics64_trampoline_addr uintptr
)

// syscall_syscall6 calls the C function fn, which returns an int, as
// golang.org/x/sys/unix does. The runtime allows this link.
//
//go:linkname syscall_syscall6 syscall.syscall6
func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

// systemProcs returns the part Procs of the system.
func systemProcs() Procs {
	return newHostProcs(darwinSource{}, bsdMaxComLen)
}

// darwinSource is the procSource of macOS.
type darwinSource struct{}

// The flavors of proc_pidinfo and of proc_pidfdinfo, from <sys/proc_info.h>.
const (
	pidListFDs   = 1  // PROC_PIDLISTFDS
	pidTaskInfo  = 4  // PROC_PIDTASKINFO
	pidRegion    = 8  // PROC_PIDREGIONPATHINFO
	pidVnodePath = 9  // PROC_PIDVNODEPATHINFO
	pidPath      = 11 // PROC_PIDPATHINFO
	// pidFileRegion is PROC_PIDREGIONPATHINFO2, which skips the regions
	// without a file. The header of the SDK leaves it out.
	pidFileRegion = 22
	fdVnodePath   = 2 // PROC_PIDFDVNODEPATHINFO

	// pidPathSize is PROC_PIDPATHINFO_MAXSIZE.
	pidPathSize = 4 * maxPath
)

// pidInfo calls proc_pidinfo with the buffer b, and returns the bytes that
// it wrote.
func pidInfo(pid, flavor int, arg uint64, b []byte) (int, error) {
	r, _, _ := syscall_syscall6(libc_proc_pidinfo_trampoline_addr, uintptr(pid), uintptr(flavor), uintptr(arg),
		uintptr(unsafe.Pointer(unsafe.SliceData(b))), uintptr(len(b)), 0)
	return darwinSize(pid, int(int32(r)))
}

// fdInfo calls proc_pidfdinfo with the buffer b, and returns the bytes that
// it wrote.
func fdInfo(pid, fd, flavor int, b []byte) (int, error) {
	r, _, _ := syscall_syscall6(libc_proc_pidfdinfo_trampoline_addr, uintptr(pid), uintptr(fd), uintptr(flavor),
		uintptr(unsafe.Pointer(unsafe.SliceData(b))), uintptr(len(b)), 0)
	return darwinSize(pid, int(int32(r)))
}

// darwinSize returns n, the answer of a function for the process pid, or an
// error when n is 0. The functions return 0 and not -1 when they fail, so
// syscall6 does not read errno. darwinSize then looks whether the process is
// there: one that is there does not belong to the user.
func darwinSize(pid, n int) (int, error) {
	if n > 0 {
		return n, nil
	}
	if _, err := unix.Getsid(pid); errors.Is(err, unix.ESRCH) {
		return 0, syscall.ESRCH
	}
	return 0, syscall.EPERM
}

// The flavors of host_statistics64, from <mach/host_info.h>.
const (
	hostCPULoad = 3 // HOST_CPU_LOAD_INFO
	hostVM      = 4 // HOST_VM_INFO64
)

// hostPort returns the port of the machine. Each call of mach_host_self
// takes a new right to it, so the process keeps one.
var hostPort = sync.OnceValue(func() uintptr {
	r, _, _ := syscall_syscall6(libc_mach_host_self_trampoline_addr, 0, 0, 0, 0, 0, 0)
	return uintptr(uint32(r))
})

// hostStatistics returns the n bytes of the structure of flavor.
func hostStatistics(flavor, n int) ([]byte, error) {
	// The function writes numbers of 32 bits, and counts them.
	b := make([]uint64, (n+7)/8)
	count := uint32(n / 4)
	r, _, _ := syscall_syscall6(libc_host_statistics64_trampoline_addr, hostPort(), uintptr(flavor),
		uintptr(unsafe.Pointer(unsafe.SliceData(b))), uintptr(unsafe.Pointer(&count)), 0, 0)
	if code := int32(r); code != 0 {
		return nil, fmt.Errorf("host_statistics64: error %d of Mach: %w", code, unsupported)
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), n), nil
}

// tickRate returns the ticks in a second of the clock that counts the times
// of a process: 1e9 on amd64, and 24e6 on arm64.
var tickRate = sync.OnceValue(func() uint64 {
	return sysctlNumber("hw.tbfrequency")
})

// addTask adds the times and the sizes of the process to p. They stay 0
// for a process of another user.
func addTask(p *procInfo) {
	var b [macTaskSize]byte
	if n, err := pidInfo(p.pid, pidTaskInfo, 0, b[:]); err == nil {
		decodeTaskInfo(b[:n], tickRate(), p)
	}
	// kinfo_proc holds the address of the session and not its ID.
	if s, err := unix.Getsid(p.pid); err == nil {
		p.session = s
	}
}

func (darwinSource) list() ([]procInfo, error) {
	b, err := sysctlTable("kern.proc.all")
	if err != nil {
		return nil, err
	}
	infos, err := decodeDarwinProcs(b)
	if err != nil {
		return nil, err
	}
	for i := range infos {
		addTask(&infos[i])
	}
	return infos, nil
}

func (darwinSource) one(pid int) (procInfo, error) {
	b, err := sysctlTable("kern.proc.pid", pid)
	if err != nil {
		return procInfo{}, err
	}
	p, err := onePID(decodeDarwinProcs(b))
	if err != nil {
		return p, err
	}
	addTask(&p)
	return p, nil
}

// procArgs returns the arguments and the environment of the process pid.
func (darwinSource) procArgs(pid int) (args, env []string, err error) {
	b, err := sysctlTable("kern.procargs2", pid)
	if errors.Is(err, unix.EINVAL) {
		// The kernel gives EINVAL for a process of another user, and for
		// one that ended.
		err = syscall.EPERM
	}
	if err != nil {
		return nil, nil, err
	}
	args, env = decodeProcArgs(b)
	return args, env, nil
}

func (d darwinSource) args(pid int) ([]string, error) {
	args, _, err := d.procArgs(pid)
	return args, err
}

func (d darwinSource) environ(pid int) ([]string, error) {
	_, env, err := d.procArgs(pid)
	return env, err
}

func (darwinSource) link(pid int, name string) (string, error) {
	if name == "exe" {
		b := make([]byte, pidPathSize)
		// This flavor returns 0 bytes also when it writes the path.
		_, err := pidInfo(pid, pidPath, 0, b)
		if s := cText(b); s != "" {
			return s, nil
		}
		return "", err
	}
	b := make([]byte, macVnodePathsSize)
	n, err := pidInfo(pid, pidVnodePath, 0, b)
	if err != nil {
		return "", err
	}
	off := macVnodeCwd
	if name == "root" {
		off = macVnodeRoot
	}
	s := record(b[:n]).text(off, maxPath)
	switch {
	case s == "" && name == "root":
		// A process without a root of its own has an empty path.
		return "/", nil
	case s == "":
		return "", syscall.ENOENT
	}
	return s, nil
}

// maxFDs is the most descriptors that files reads.
const maxFDs = 1 << 20

func (darwinSource) files(pid int) ([]procFile, error) {
	// A list that fills the buffer can be longer.
	var list []byte
	for size := 256 * macFDSize; ; size *= 2 {
		b := make([]byte, size)
		n, err := pidInfo(pid, pidListFDs, 0, b)
		if err != nil {
			return nil, err
		}
		list = b[:n]
		if n < size || size >= maxFDs*macFDSize {
			break
		}
	}
	var files []procFile
	b := make([]byte, macFDPathSize)
	for _, fd := range decodeFDList(list) {
		// The process can close a descriptor after the list.
		n, err := fdInfo(pid, fd, fdVnodePath, b)
		if err != nil {
			continue
		}
		if f, ok := decodeFDPath(b[:n], fd); ok {
			files = append(files, f)
		}
	}
	return files, nil
}

// maxRegions is the most regions of the memory that maps reads.
const maxRegions = 1 << 20

func (darwinSource) maps(pid int) ([]procMap, error) {
	return readRegions(pid, pidRegion)
}

// fileMaps returns the maps that have a file. A process has thousands of
// regions without one, and each region takes a call, so maps needs about 50
// times as long.
func (darwinSource) fileMaps(pid int) ([]procMap, error) {
	return readRegions(pid, pidFileRegion)
}

// readRegions reads the regions of the memory of the process pid with
// flavor.
func readRegions(pid, flavor int) ([]procMap, error) {
	var maps []procMap
	b := make([]byte, macRegionSize)
	page := uint64(unix.Getpagesize())
	for addr := uint64(0); len(maps) < maxRegions; {
		n, err := pidInfo(pid, flavor, addr, b)
		if err != nil {
			if len(maps) == 0 {
				return nil, err
			}
			// No region is at the address or after it.
			break
		}
		m, ok := decodeRegion(b[:n], page)
		if !ok || m.end <= addr {
			break
		}
		maps = append(maps, m)
		addr = m.end
	}
	return maps, nil
}

func (darwinSource) boot() (time.Time, error) {
	return sysctlBoot()
}

func (darwinSource) system() (procSystem, error) {
	s, err := sysctlSystem()
	if err != nil {
		return s, err
	}
	b, err := hostStatistics(hostVM, macVMSize)
	if err != nil {
		return s, err
	}
	decodeVMStatistics(b, uint64(unix.Getpagesize()), &s)
	s.mem.total = sysctlNumber("hw.memsize")
	if b, err := sysctlTable("vm.swapusage"); err == nil {
		s.mem.swapTotal, s.mem.swapFree = decodeSwapUsage(b)
	}
	if b, err = hostStatistics(hostCPULoad, macCPUSize); err != nil {
		return s, err
	}
	s.total, s.cpus = decodeCPULoad(b), darwinCores()
	return s, nil
}

func (darwinSource) mounts() ([]string, error) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, fmt.Errorf("getfsstat: %w", err)
	}
	// Some room for file systems that are mounted between the two calls.
	stats := make([]unix.Statfs_t, n+8)
	if n, err = unix.Getfsstat(stats, unix.MNT_NOWAIT); err != nil {
		return nil, fmt.Errorf("getfsstat: %w", err)
	}
	points := make([]string, n)
	for i := range points {
		points[i] = cText(stats[i].Mntonname[:])
	}
	return points, nil
}

func (darwinSource) ttyName(uint64) (string, bool) {
	return "", false
}
