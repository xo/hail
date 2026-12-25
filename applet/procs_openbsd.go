package applet

import (
	"fmt"
	"math/bits"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the part Procs of OpenBSD, which reads the tables of
// kern.proc and its neighbors through sysctl. golang.org/x/sys has no names
// for most of them, so the calls give their numbers.

// systemProcs returns the part Procs of the system.
func systemProcs() Procs {
	return newHostProcs(openbsdSource{}, obsdCommLen)
}

// openbsdSource is the procSource of OpenBSD.
type openbsdSource struct{}

// The numbers of the tables, from <sys/sysctl.h> and <sys/mount.h>.
const (
	obsdKern       = 1  // CTL_KERN
	obsdVFS        = 10 // CTL_VFS
	obsdArgs       = 55 // KERN_PROC_ARGS
	obsdProc       = 66 // KERN_PROC
	obsdCwd        = 78 // KERN_PROC_CWD
	obsdVMMap      = 80 // KERN_PROC_VMMAP
	obsdProcAll    = 0  // KERN_PROC_ALL, without the threads of the kernel
	obsdByPID      = 1  // KERN_PROC_PID
	obsdArgv       = 1  // KERN_PROC_ARGV
	obsdEnv        = 3  // KERN_PROC_ENV
	obsdVFSGeneric = 0  // VFS_GENERIC
	obsdBcachestat = 3  // VFS_BCACHESTAT
	// obsdThreads is KERN_PROC_SHOW_THREADS, which adds the threads of each
	// process.
	obsdThreads = 0x40000000
)

// procs returns the processes that op and arg choose.
func (openbsdSource) procs(op, arg int32) ([]procInfo, error) {
	b, err := readGrowing(func(buf []byte) (int, error) {
		mib := []int32{obsdKern, obsdProc, op | obsdThreads, arg, obsdProcSize, int32(len(buf) / obsdProcSize)}
		return paramCall(mib, buf[:len(buf)/obsdProcSize*obsdProcSize], nil)
	}, isNoMemory)
	if err != nil {
		return nil, fmt.Errorf("sysctl kern.proc: %w", err)
	}
	return decodeOpenBSDProcs(b, uint64(unix.Getpagesize()))
}

// isNoMemory reports whether the kernel says that a buffer is too small.
func isNoMemory(err error) bool {
	return err == unix.ENOMEM
}

func (o openbsdSource) list() ([]procInfo, error) {
	return o.procs(obsdProcAll, 0)
}

func (o openbsdSource) one(pid int) (procInfo, error) {
	return onePID(o.procs(obsdByPID, int32(pid)))
}

// The sizes of the buffers of strings. maxArgs is ARG_MAX of OpenBSD.
const (
	firstArgs = 1 << 13
	maxArgs   = 1 << 19
)

// strings returns the arguments or the environment of the process pid.
//
// The kernel gives ARG_MAX when a call asks for the size, so strings starts
// with a small buffer. It fails with ESRCH for a process that ended and that
// its parent did not wait for, and with EINVAL for a thread of the kernel.
// Neither has arguments, and /proc of Linux gives an empty file for them.
func (o openbsdSource) strings(pid int, kind int32) ([]string, error) {
	mib := []int32{obsdKern, obsdArgs, int32(pid), kind}
	for size := firstArgs; ; size *= 4 {
		b := make([]byte, size)
		n, err := paramCall(mib, b, nil)
		switch {
		case err == nil:
			return decodeOpenBSDArgs(b[:n], bits.UintSize/8), nil
		case err == unix.ENOMEM && size < maxArgs:
			continue
		case err == unix.ESRCH || err == unix.EINVAL:
			if _, gone := o.one(pid); gone == nil {
				return nil, nil
			}
		}
		return nil, fmt.Errorf("sysctl kern.procargs: %w", err)
	}
}

func (o openbsdSource) args(pid int) ([]string, error) {
	return o.strings(pid, obsdArgv)
}

func (o openbsdSource) environ(pid int) ([]string, error) {
	return o.strings(pid, obsdEnv)
}

// link returns the working folder. The kernel tells the inode of the
// program and of the root folder, and no path of them.
func (openbsdSource) link(pid int, name string) (string, error) {
	switch name {
	case "cwd":
	case "exe":
		return "", fmt.Errorf("program of a process: %w", unsupported)
	default:
		return "", fmt.Errorf("root folder of a process: %w", unsupported)
	}
	b := make([]byte, 4*maxPath)
	n, err := paramCall([]int32{obsdKern, obsdCwd, int32(pid)}, b, nil)
	if err != nil {
		return "", fmt.Errorf("sysctl kern.proc_cwd: %w", err)
	}
	s := cText(b[:n])
	if s == "" {
		return "", syscall.ENOENT
	}
	return s, nil
}

// files fails. kern.file lists the open files with their inodes, and
// without a path.
func (openbsdSource) files(int) ([]procFile, error) {
	return nil, fmt.Errorf("open files of a process: %w", unsupported)
}

const (
	// obsdMapsOnce is how many maps a call reads. The kernel refuses a
	// buffer above 64 KiB.
	obsdMapsOnce = 1 << 16 / obsdMapSize
	// obsdMapsCalls bounds the calls that read the maps of one process.
	obsdMapsCalls = 1 << 10
)

// maps reads the maps in parts. The address at the start of the buffer says
// where a part starts.
func (openbsdSource) maps(pid int) ([]procMap, error) {
	if bits.UintSize != 64 {
		return nil, fmt.Errorf("maps of a process: %w", unsupported)
	}
	var all []byte
	start := uint64(0)
	b := make([]byte, obsdMapsOnce*obsdMapSize)
	for range obsdMapsCalls {
		putMapStart(b, start)
		n, err := paramCall([]int32{obsdKern, obsdVMMap, int32(pid)}, b, nil)
		if err != nil {
			return nil, fmt.Errorf("sysctl kern.proc_vmmap: %w", err)
		}
		if n < obsdMapSize {
			break
		}
		all = append(all, b[:n]...)
		end := openBSDMapEnd(b[:n])
		if n < len(b) || end <= start {
			break
		}
		start = end
	}
	return decodeOpenBSDMaps(all)
}

func (openbsdSource) boot() (time.Time, error) {
	return sysctlBoot()
}

// maxCPUs bounds the processors that system reads.
const maxCPUs = 1 << 12

func (openbsdSource) system() (procSystem, error) {
	s, err := sysctlSystem()
	if err != nil {
		return s, err
	}
	b, err := sysctlTable("vm.uvmexp")
	if err != nil {
		return s, err
	}
	if err := decodeOpenBSDUvmexp(b, &s); err != nil {
		return s, err
	}
	if n := sysctlNumber("hw.physmem"); n != 0 {
		// The pages of uvmexp leave out what the kernel took at the start.
		s.mem.total = n
	}
	b = make([]byte, 1<<10)
	if n, err := paramCall([]int32{obsdVFS, obsdVFSGeneric, obsdBcachestat}, b, nil); err == nil {
		decodeOpenBSDCache(b[:n], uint64(unix.Getpagesize()), &s.mem)
	}
	hz := statHz()
	for i := range maxCPUs {
		b, err := unix.SysctlRaw("kern.cpustats", i)
		if err != nil {
			break
		}
		if c, ok := decodeOpenBSDCPU(b, hz); ok {
			s.cpus = append(s.cpus, c)
		}
	}
	return s, nil
}

func (openbsdSource) mounts() ([]string, error) {
	stats, err := readMounts()
	if err != nil {
		return nil, fmt.Errorf("getfsstat: %w", err)
	}
	points := make([]string, len(stats))
	for i := range points {
		points[i] = cText(stats[i].F_mntonname[:])
	}
	return points, nil
}

func (openbsdSource) ttyName(uint64) (string, bool) {
	return "", false
}
