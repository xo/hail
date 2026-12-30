package applet

import (
	"errors"
	"fmt"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the part Procs of FreeBSD, which reads the tables of
// kern.proc through sysctl. FreeBSD can mount linprocfs on /proc, but does
// not by default, so hail does not read it.

// systemProcs returns the part Procs of the system.
func systemProcs() Procs {
	return newHostProcs(freebsdSource{}, fbsdCommLen)
}

// freebsdSource is the procSource of FreeBSD.
type freebsdSource struct{}

// pageSize returns the size of a page.
func (freebsdSource) pageSize() uint64 {
	return uint64(unix.Getpagesize())
}

func (f freebsdSource) list() ([]procInfo, error) {
	// kern.proc.proc gives one entry for each process, and kern.proc.all
	// one for each thread.
	b, err := sysctlTable("kern.proc.proc")
	if err != nil {
		return nil, err
	}
	return decodeFreeBSDProcs(b, f.pageSize())
}

func (f freebsdSource) one(pid int) (procInfo, error) {
	b, err := sysctlTable("kern.proc.pid", pid)
	if err != nil {
		return procInfo{}, err
	}
	return onePID(decodeFreeBSDProcs(b, f.pageSize()))
}

func (freebsdSource) args(pid int) ([]string, error) {
	b, err := sysctlTable("kern.proc.args", pid)
	return splitNUL(b), err
}

func (freebsdSource) environ(pid int) ([]string, error) {
	b, err := sysctlTable("kern.proc.env", pid)
	return splitNUL(b), err
}

func (f freebsdSource) link(pid int, name string) (string, error) {
	if name == "exe" {
		return sysctlPath("kern.proc.pathname", pid)
	}
	table, fd := "kern.proc.cwd", fbsdFDCwd
	if name == "root" {
		table, fd = "kern.proc.filedesc", fbsdFDRoot
	}
	b, err := sysctlTable(table, pid)
	if err != nil {
		return "", err
	}
	files, err := decodeFreeBSDFiles(b)
	if err != nil {
		return "", err
	}
	for _, file := range files {
		if file.fd == fd {
			return file.path, nil
		}
	}
	return "", syscall.EACCES
}

func (freebsdSource) files(pid int) ([]procFile, error) {
	b, err := sysctlTable("kern.proc.filedesc", pid)
	if err != nil {
		return nil, err
	}
	all, err := decodeFreeBSDFiles(b)
	if err != nil {
		return nil, err
	}
	files := all[:0]
	for _, f := range all {
		if f.fd >= 0 {
			files = append(files, f)
		}
	}
	return files, nil
}

func (f freebsdSource) maps(pid int) ([]procMap, error) {
	b, err := sysctlTable("kern.proc.vmmap", pid)
	if err != nil {
		return nil, err
	}
	return decodeFreeBSDMaps(b, f.pageSize())
}

func (freebsdSource) boot() (time.Time, error) {
	return sysctlBoot()
}

func (f freebsdSource) system() (procSystem, error) {
	s, err := sysctlSystem()
	if err != nil {
		return s, err
	}
	page := f.pageSize()
	size := func(name string) uint64 { return pages(sysctlNumber(name), page) }
	m := &s.mem
	m.total = sysctlNumber("hw.physmem")
	m.free = size("vm.stats.vm.v_free_count")
	m.active, m.inactive = size("vm.stats.vm.v_active_count"), size("vm.stats.vm.v_inactive_count")
	m.buffers = sysctlNumber("vfs.bufspace")
	// The inactive pages and the pages that wait for the disk can go back
	// to the system.
	m.cached = m.inactive + size("vm.stats.vm.v_laundry_count")
	m.available = m.free + m.cached
	f.swap(m, page)
	if b, err := sysctlTable("kern.cp_times"); err == nil {
		s.cpus = cpTimes(b, statHz())
		if n := int(min(sysctlNumber("hw.ncpu"), 1<<16)); n > 0 && n < len(s.cpus) {
			// The table can hold empty places after the processors.
			s.cpus = s.cpus[:n]
		}
	}
	s.lastPID = int(min(sysctlNumber("kern.lastpid"), 1<<30))
	s.switches, s.interrupts = sysctlNumber("vm.stats.sys.v_swtch"), sysctlNumber("vm.stats.sys.v_intr")
	for _, name := range []string{"v_forks", "v_vforks", "v_rforks", "v_kthreads"} {
		s.forks += sysctlNumber("vm.stats.vm." + name)
	}
	s.faults, s.majorFaults = sysctlNumber("vm.stats.vm.v_vm_faults"), sysctlNumber("vm.stats.vm.v_io_faults")
	s.pageIn, s.pageOut = size("vm.stats.vm.v_vnodepgsin"), size("vm.stats.vm.v_vnodepgsout")
	s.swapIn, s.swapOut = size("vm.stats.vm.v_swappgsin"), size("vm.stats.vm.v_swappgsout")
	return s, nil
}

// maxSwapDevices is the most devices of swap that swap reads.
const maxSwapDevices = 64

// swap adds the devices of swap to m.
func (freebsdSource) swap(m *memSizes, page uint64) {
	for i := range maxSwapDevices {
		b, err := unix.SysctlRaw("vm.swap_info", i)
		if err != nil {
			return
		}
		blocks, used := decodeFreeBSDSwap(b)
		m.swapTotal += pages(blocks, page)
		m.swapFree += pages(blocks-min(used, blocks), page)
	}
}

func (freebsdSource) mounts() ([]string, error) {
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

func (freebsdSource) ttyName(uint64) (string, bool) {
	return "", false
}

// FileLocks returns the locks on files, from the parameter kern.lockf.
// FreeBSD has it since 13.2.
func (freebsdSource) FileLocks() ([]FileLock, error) {
	mib, err := nameMIB("kern.lockf")
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, unsupported
		}
		return nil, err
	}
	b, err := getParam(mib, nil)
	if err != nil {
		return nil, fmt.Errorf("kern.lockf: %w", err)
	}
	return decodeFreeBSDLocks(b)
}
