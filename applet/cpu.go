package applet

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// NumCPU returns the number of processors that the process can use: the
// processors of its affinity, less what the cpu.max of its control group
// of version 2 allows. installed is the count in
// /sys/devices/system/cpu/possible. Where a file is missing, the count is
// the one that Go gives.
func (s systemInfo) NumCPU() (usable, installed int, err error) {
	usable = affinityCPUs()
	if q := s.cpuQuota(); q > 0 && q < usable {
		usable = q
	}
	installed = numCPU()
	if buf, err := s.read("/sys/devices/system/cpu/possible", 4096); err == nil {
		if n, ok := cpuList(strings.TrimSpace(string(buf))); ok {
			installed = n
		}
	}
	return usable, installed, nil
}

// read reads at most limit bytes of the file p.
func (s systemInfo) read(p string, limit int64) ([]byte, error) {
	return readLimit(s.fs, p, limit)
}

// readLimit reads at most limit bytes of the file p of ns.
func readLimit(ns vfs.Namespace, p string, limit int64) ([]byte, error) {
	fsys, name, err := ns.Resolve(p)
	if err != nil {
		return nil, err
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// cpuList counts the processors of a list such as "0-3,8,10-11".
func cpuList(s string) (int, bool) {
	n := 0
	for _, part := range strings.Split(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		a, err := strconv.Atoi(lo)
		if err != nil {
			return 0, false
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(hi); err != nil || b < a {
				return 0, false
			}
		}
		n += b - a + 1
	}
	return n, n > 0
}

// cpuQuota returns the processors that the files cpu.max of the control
// group of the process allow, rounded up, or 0 when they set no quota.
func (s systemInfo) cpuQuota() int {
	buf, err := s.read("/proc/self/cgroup", 64*1024)
	if err != nil {
		return 0
	}
	group := ""
	for _, line := range strings.Split(string(buf), "\n") {
		if p, ok := strings.CutPrefix(line, "0::"); ok {
			group = p
		}
	}
	if !strings.HasPrefix(group, "/") {
		return 0
	}
	quota := 0
	for dir := group; ; {
		if buf, err := s.read("/sys/fs/cgroup"+strings.TrimSuffix(dir, "/")+"/cpu.max", 4096); err == nil {
			f := strings.Fields(string(buf))
			if len(f) == 2 && f[0] != "max" {
				q, err1 := strconv.ParseUint(f[0], 10, 63)
				p, err2 := strconv.ParseUint(f[1], 10, 63)
				if err1 == nil && err2 == nil && p > 0 {
					n := int((q + p - 1) / p)
					if n < 1 {
						n = 1
					}
					if quota == 0 || n < quota {
						quota = n
					}
				}
			}
		}
		if dir == "/" || dir == "" {
			return quota
		}
		dir = dir[:strings.LastIndexByte(dir, '/')]
		if dir == "" {
			dir = "/"
		}
	}
}

// HostID returns the identifier of the host. On Linux it is the one that
// gethostid of glibc gives, from the files that [hostID] reads. macOS and the
// BSD systems keep it in the kernel, as kern.hostid. On Windows it is the
// first 32 bits of the identifier of the machine, MachineGuid.
func (s systemInfo) HostID() (uint32, error) {
	return systemHostID(s.fs)
}

// guidHostID returns the first 32 bits of the identifier guid, as in
// 2f9a51c0-....
func guidHostID(guid string) (uint32, bool) {
	first, _, _ := strings.Cut(strings.TrimPrefix(guid, "{"), "-")
	if len(first) != 8 {
		return 0, false
	}
	v, err := strconv.ParseUint(first, 16, 32)
	return uint32(v), err == nil
}

// hostID returns the identifier of the host whose files ns holds, as
// gethostid of glibc gives it: the first four bytes of /etc/hostid, in the
// order of the machine, or the first IPv4 address of the host name in
// /etc/hosts, with its halves swapped. uname gives the name of the host. hail
// reads no module of NSS (D47), so it fails with an error that wraps
// ErrNotFound when neither file gives an identifier.
func hostID(ns vfs.Namespace, uname func() (Uname, error)) (uint32, error) {
	if buf, err := readLimit(ns, "/etc/hostid", 4); err == nil && len(buf) == 4 {
		return binary.NativeEndian.Uint32(buf), nil
	}
	u, err := uname()
	if err != nil {
		return 0, err
	}
	buf, err := readLimit(ns, "/etc/hosts", 1<<20)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	if a, ok := hostsAddr(buf, u.Nodename); ok {
		return HostIDOf(a), nil
	}
	return 0, ErrNotFound
}

// hostsAddr returns the first IPv4 address of the name name in the text
// of /etc/hosts.
func hostsAddr(buf []byte, name string) (netip.Addr, bool) {
	sc := bufio.NewScanner(bytes.NewReader(buf))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		a, err := netip.ParseAddr(f[0])
		if err != nil || !a.Is4() {
			continue
		}
		for _, n := range f[1:] {
			if strings.EqualFold(n, name) {
				return a, true
			}
		}
	}
	return netip.Addr{}, false
}

// HostIDOf returns the identifier of a host with the IPv4 address a, as
// gethostid of glibc makes it: the address as it lies in memory, with its
// halves of 16 bits swapped.
func HostIDOf(a netip.Addr) uint32 {
	b := a.As4()
	v := binary.NativeEndian.Uint32(b[:])
	return v<<16 | v>>16
}

// FixedSystem is a part System with fixed answers, for a test.
type FixedSystem struct {
	// Info holds the fields of uname(2).
	Info Uname
	// Usable and Installed are the counts of processors.
	Usable, Installed int
	// ID is the identifier of the host.
	ID uint32
	// Err, when it is not nil, is the error of each method.
	Err error
}

func (f *FixedSystem) Uname() (Uname, error) {
	return f.Info, f.Err
}

func (f *FixedSystem) NumCPU() (int, int, error) {
	return f.Usable, f.Installed, f.Err
}

func (f *FixedSystem) HostID() (uint32, error) {
	return f.ID, f.Err
}

// NamedSystem is a part System whose fields of uname(2) the caller gives,
// such as the system that a host page makes up for the browser build
// (W140). Every processor that Go counts is usable and installed. HostID
// reads /etc/hostid and /etc/hosts of FS, as [systemInfo.HostID] reads
// those of a Linux system.
type NamedSystem struct {
	// FS holds /etc/hostid and /etc/hosts.
	FS vfs.Namespace
	// Info holds the fields of uname(2).
	Info Uname
}

func (s *NamedSystem) Uname() (Uname, error) {
	return s.Info, nil
}

func (s *NamedSystem) NumCPU() (int, int, error) {
	n := numCPU()
	return n, n, nil
}

func (s *NamedSystem) HostID() (uint32, error) {
	return hostID(s.FS, s.Uname)
}
