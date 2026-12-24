package applet

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the part Procs of NetBSD, which reads kern.proc2,
// kern.proc_args and vm.proc through sysctl. NetBSD can mount procfs on
// /proc, and its files are not those of Linux without the option linux, so
// hail does not read it.

// systemProcs returns the part Procs of the system.
func systemProcs() Procs {
	return newHostProcs(netbsdSource{}, bsdMaxComLen)
}

// netbsdSource is the procSource of NetBSD.
type netbsdSource struct{}

// The numbers of the tables, from <sys/sysctl.h>.
const (
	nbsdProcAll  = 0 // KERN_PROC_ALL
	nbsdByPID    = 1 // KERN_PROC_PID
	nbsdArgv     = 1 // KERN_PROC_ARGV
	nbsdEnv      = 3 // KERN_PROC_ENV
	nbsdPathname = 5 // KERN_PROC_PATHNAME
	nbsdCwd      = 6 // KERN_PROC_CWD
	nbsdVMMap    = 1 // VM_PROC_MAP
	nbsdVM       = 2 // CTL_VM
	nbsdUvmexp2  = 5 // VM_UVMEXP2
	// nbsdNoLimit asks for as many elements as the buffer holds.
	nbsdNoLimit = 1<<31 - 1
)

// procs returns the processes that op and arg choose.
func (netbsdSource) procs(op, arg int) ([]procInfo, error) {
	b, err := sysctlTable("kern.proc2", op, arg, nbsdProcSize, nbsdNoLimit)
	if err != nil {
		return nil, err
	}
	return decodeNetBSDProcs(b, uint64(unix.Getpagesize()))
}

func (n netbsdSource) list() ([]procInfo, error) {
	return n.procs(nbsdProcAll, 0)
}

func (n netbsdSource) one(pid int) (procInfo, error) {
	return onePID(n.procs(nbsdByPID, pid))
}

func (netbsdSource) args(pid int) ([]string, error) {
	b, err := sysctlTable("kern.proc_args", pid, nbsdArgv)
	return splitNUL(b), err
}

func (netbsdSource) environ(pid int) ([]string, error) {
	b, err := sysctlTable("kern.proc_args", pid, nbsdEnv)
	return splitNUL(b), err
}

func (netbsdSource) link(pid int, name string) (string, error) {
	switch name {
	case "exe":
		return sysctlPath("kern.proc_args", pid, nbsdPathname)
	case "cwd":
		return sysctlPath("kern.proc_args", pid, nbsdCwd)
	}
	return "", fmt.Errorf("root folder of a process: %w", unsupported)
}

// files fails. kern.file2 lists the open files with the addresses of their
// vnodes, and without a path or an inode.
func (netbsdSource) files(int) ([]procFile, error) {
	return nil, fmt.Errorf("open files of a process: %w", unsupported)
}

func (netbsdSource) maps(pid int) ([]procMap, error) {
	b, err := sysctlTable("vm.proc", nbsdVMMap, pid, nbsdMapSize)
	if err != nil {
		return nil, err
	}
	return decodeNetBSDMaps(b)
}

func (netbsdSource) boot() (time.Time, error) {
	return sysctlBoot()
}

func (netbsdSource) system() (procSystem, error) {
	s, err := sysctlSystem()
	if err != nil {
		return s, err
	}
	// The kernel gives this table the size 0 when a call asks for the size,
	// so the call needs a buffer that is large enough. NetBSD 11 gives 712
	// bytes.
	b := make([]byte, 4096)
	n, err := paramCall([]int32{nbsdVM, nbsdUvmexp2}, b, nil)
	if err != nil {
		return s, fmt.Errorf("sysctl vm.uvmexp2: %w", err)
	}
	if err := decodeUvmexp(b[:n], &s); err != nil {
		return s, err
	}
	if n := sysctlNumber("hw.physmem64"); n != 0 {
		// The pages of uvmexp leave out what the kernel took at the start.
		s.mem.total = n
	}
	s.mem.buffers = sysctlNumber("vm.bufmem")
	hz := statHz()
	for i := range int(min(sysctlNumber("hw.ncpu"), 1<<12)) {
		b, err := unix.SysctlRaw("kern.cp_time", i)
		if err != nil {
			break
		}
		if c := cpTimes(b, hz); len(c) == 1 {
			s.cpus = append(s.cpus, c[0])
		}
	}
	return s, nil
}

func (netbsdSource) mounts() ([]string, error) {
	const noWait = 2 // ST_NOWAIT
	n, err := unix.Getvfsstat(nil, noWait)
	if err != nil {
		return nil, fmt.Errorf("getvfsstat: %w", err)
	}
	// Some room for file systems that are mounted between the two calls.
	stats := make([]unix.Statvfs_t, n+8)
	if n, err = unix.Getvfsstat(stats, noWait); err != nil {
		return nil, fmt.Errorf("getvfsstat: %w", err)
	}
	points := make([]string, n)
	for i := range points {
		points[i] = cText(stats[i].Mntonname[:])
	}
	return points, nil
}

func (netbsdSource) ttyName(uint64) (string, bool) {
	return "", false
}
