package lsfd

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/proc"
)

// anonCell returns the value of the column id for a file without a type.
func (g *gatherer) anonCell(f *file, id int) string {
	value := func(name string) string {
		s, _ := f.info.Value(name)
		return s
	}
	switch f.anon() {
	case "eventfd":
		if id == colEventfdID {
			return value("eventfd-id")
		}
	case "eventpoll":
		if id == colEventpollTargets {
			return strings.Join(f.targets(), "\n")
		}
	case "inotify":
		switch id {
		case colInotifyInodes:
			return strings.Join(f.watches(g.devices.fileSource), "\n")
		case colInotifyInodesRaw:
			return strings.Join(f.watches(device.String), "\n")
		}
	case "signalfd":
		if id == colSignalfdMask {
			return signals(value("sigmask"))
		}
	case "timerfd":
		switch id {
		case colTimerfdClock:
			n, err := strconv.Atoi(value("clockid"))
			if err != nil {
				return ""
			}
			return nameOf(clocks[:], n, unknown(n))
		case colTimerfdInterval:
			return seconds(value("it_interval"))
		case colTimerfdRemaining:
			return seconds(value("it_value"))
		}
	case "pidfd":
		switch id {
		case colPIDFDComm:
			if pid, err := strconv.Atoi(value("Pid")); err == nil && pid > 0 {
				if p, err := proc.Read(g.procs, pid); err == nil {
					return p.Comm
				}
			}
		case colPIDFDNSPID:
			return strings.Join(strings.Fields(value("NSpid")), " ")
		case colPIDFDPID:
			return value("Pid")
		}
	case "bpf-map":
		switch id {
		case colBPFMapID:
			return value("map_id")
		case colBPFMapTypeRaw:
			return value("map_type")
		case colBPFMapType:
			return bpfType(mapTypes, value("map_type"))
		}
	case "bpf-prog":
		switch id {
		case colBPFProgID:
			return value("prog_id")
		case colBPFProgTag:
			return value("prog_tag")
		case colBPFProgTypeRaw:
			return value("prog_type")
		case colBPFProgType:
			return bpfType(programTypes, value("prog_type"))
		}
	}
	return ""
}

// anonName returns what the column NAME shows for a file without a type, or ""
// where that is its own name.
func (g *gatherer) anonName(f *file) string {
	cell := func(id int) string { return g.anonCell(f, id) }
	switch f.anon() {
	case "eventfd":
		return "id=" + cell(colEventfdID)
	case "eventpoll":
		return "tfds=" + strings.Join(f.targets(), ",")
	case "inotify":
		if list := f.watches(g.devices.fileSource); len(list) > 0 {
			return "inodes=" + strings.Join(list, ",")
		}
	case "signalfd":
		if mask := cell(colSignalfdMask); mask != "" {
			return "mask=" + mask
		}
	case "timerfd":
		s := "clockid=" + cell(colTimerfdClock)
		if left := cell(colTimerfdRemaining); left != noTime {
			s += " remaining=" + left
			if every := cell(colTimerfdInterval); every != noTime {
				s += " interval=" + every
			}
		}
		return s
	case "pidfd":
		return "pid=" + cell(colPIDFDPID) + " comm=" + cell(colPIDFDComm) + " nspid=" + cell(colPIDFDNSPID)
	case "bpf-map":
		return "id=" + cell(colBPFMapID) + " type=" + cell(colBPFMapType)
	case "bpf-prog":
		return "id=" + cell(colBPFProgID) + " type=" + cell(colBPFProgType) + " tag=" + cell(colBPFProgTag)
	}
	return ""
}

// targets returns the descriptors that the eventpoll file f waits for, in
// their order.
func (f *file) targets() []string {
	var fds []int
	for _, s := range f.info.Values("tfd") {
		if fd, err := strconv.Atoi(s); err == nil {
			fds = append(fds, fd)
		}
	}
	slices.Sort(fds)
	list := make([]string, len(fds))
	for i, fd := range fds {
		list[i] = strconv.Itoa(fd)
	}
	return list
}

// watches returns the inodes that the inotify file f watches. source gives the
// text for a device.
func (f *file) watches(source func(device) string) []string {
	var list []string
	for _, l := range f.info.Lines("inotify ") {
		var inode uint64
		var dev uint64
		for _, w := range strings.Fields(l) {
			if s, ok := strings.CutPrefix(w, "ino:"); ok {
				inode, _ = strconv.ParseUint(s, 16, 64)
			}
			if s, ok := strings.CutPrefix(w, "sdev:"); ok {
				dev, _ = strconv.ParseUint(s, 16, 32)
			}
		}
		// The kernel packs a device in its own way, with 20 bits for the minor
		// number.
		list = append(list, strconv.FormatUint(inode, 10)+"@"+source(device{uint32(dev >> 20), uint32(dev & 0xfffff)}))
	}
	return list
}

// signalNames holds the names of the signals of Linux by their numbers. The
// numbers from 32 on have no names.
var signalNames = strings.Fields("0 HUP INT QUIT ILL TRAP ABRT BUS FPE KILL USR1 SEGV USR2 PIPE ALRM TERM STKFLT CHLD CONT STOP TSTP TTIN TTOU " +
	"URG XCPU XFSZ VTALRM PROF WINCH IO PWR SYS")

// signals returns the names of the signals in mask, a number in base 16.
func signals(mask string) string {
	bits, err := strconv.ParseUint(mask, 16, 64)
	if err != nil {
		return ""
	}
	var names []string
	for n := 1; bits != 0; n, bits = n+1, bits>>1 {
		if bits&1 != 0 {
			names = append(names, nameOf(signalNames, n, strconv.Itoa(n)))
		}
	}
	return strings.Join(names, ",")
}

// clocks holds the names of the clocks of a timer.
var clocks = [...]string{0: "realtime", 1: "monotonic", 7: "boottime", 8: "realtime-alarm", 9: "boottime-alarm"}

// noTime is a time of 0 seconds.
const noTime = "0.000000000"

// seconds reads a time such as "(99, 5)", in seconds and nanoseconds.
func seconds(s string) string {
	var sec, nsec uint64
	if _, err := fmt.Sscanf(s, "(%d, %d)", &sec, &nsec); err != nil {
		return noTime
	}
	return fmt.Sprintf("%d.%09d", sec, nsec)
}

// bpfType returns the name of the type of a BPF object, whose number is the
// text number.
func bpfType(names []string, number string) string {
	n, err := strconv.Atoi(number)
	if err != nil {
		return ""
	}
	return nameOf(names, n, unknown(n))
}

// The names of the types of BPF objects by their numbers, from the header
// bpf.h of the kernel, which is under the Linux-syscall-note.
var (
	mapTypes = strings.Fields("unspec hash array prog-array perf-event-array percpu-hash percpu-array stack-trace cgroup-array lru-hash " +
		"lru-percpu-hash lpm-trie array-of-maps hash-of-maps devmap sockmap cpumap xskmap sockhash cgroup-storage reuseport-sockarray " +
		"percpu-cgroup-storage queue stack sk-storage devmap-hash struct-ops ringbuf inode-storage task-storage bloom-filter user-ringbuf " +
		"cgrp-storage arena")
	programTypes = strings.Fields("unspec socket_filter kprobe sched_cls sched_act tracepoint xdp perf_event cgroup_skb cgroup_sock lwt_in " +
		"lwt_out lwt_xmit sock_ops sk_skb cgroup_device sk_msg raw_tracepoint cgroup_sock_addr lwt_seg6local lirc_mode2 sk_reuseport " +
		"flow_dissector cgroup_sysctl raw_tracepoint_writable cgroup_sockopt tracing struct_ops ext lsm sk_lookup syscall netfilter")
)

// The numbers of the devices of terminals and of /dev/net/tun.
const (
	ttyAuxMajor = 5
	ptmxMinor   = 2
	tunMinor    = 200
)

// isPtmx reports whether f is the side of a terminal that a terminal emulator
// opens.
func (f *file) isPtmx() bool {
	return f.class == classChar && newDevice(f.stat.Rdev) == device{ttyAuxMajor, ptmxMinor}
}

// isTun reports whether f is an open /dev/net/tun.
func (f *file) isTun() bool {
	return f.class == classChar && newDevice(f.stat.Rdev) == device{miscMajor, tunMinor}
}

// terminalCell returns the value of the column id for a device of terminals.
func (f *file) terminalCell(id int) string {
	if id != colPtmxTTYIndex || !f.isPtmx() {
		return ""
	}
	s, _ := f.info.Value("tty-index")
	return s
}

// tunCell returns the value of the column id for a TUN device.
func (g *gatherer) tunCell(f *file, id int) string {
	if !f.isTun() {
		return ""
	}
	switch id {
	case colTunIface:
		s, _ := f.info.Value("iff")
		return s
	case colTunDevNetNS:
		if g.probe != nil {
			if id, err := g.probe.TunNamespace(f.pid, f.fd); err == nil {
				return formatID(id)
			}
		}
	case colSockNetNS:
		return formatID(g.socketNamespace(f))
	}
	return ""
}

// tunName returns what the column NAME shows for a TUN device.
func (g *gatherer) tunName(f *file) string {
	s := "iface=" + g.tunCell(f, colTunIface)
	if id := g.tunCell(f, colTunDevNetNS); id != "" {
		s += " devnetns=" + id
	}
	if id := g.tunCell(f, colSockNetNS); id != "" {
		s += " socknetns=" + id
	}
	return s
}
