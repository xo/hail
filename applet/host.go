package applet

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/xo/hail/vfs"
)

// Host groups the parts of the system that an applet can ask about. Each
// part is a small interface. A part that a platform lacks fails with an
// error that wraps errors.ErrUnsupported. A test replaces one part and keeps
// the others. A part that is nil acts as a part that the platform lacks.
type Host struct {
	// Clock gives the time and sleeps.
	Clock Clock
	// System gives what uname, hostname and nproc print.
	System System
	// Users gives the IDs of the process and the database of users and
	// groups.
	Users Users
	// Procs reads the processes.
	Procs Procs
	// Locks takes and drops the advisory locks of open files, for flock.
	Locks Locker
	// Signals sends signals to processes, for kill, pkill and killall.
	Signals Signaler
	// Priority reads and changes the priorities of processes, for
	// renice.
	Priority Prioritizer
	// Net opens connections that only write, for logger.
	Net Network
	// Terms reads and changes terminals, for mesg, stty, clear and
	// reset.
	Terms Terminals
	// Sched reads and changes the affinity, the scheduling policy and
	// the I/O priority of processes, for taskset, chrt and ionice.
	Sched Scheduler
	// Kernel reads and controls the ring buffer of the messages of the
	// kernel, for dmesg.
	Kernel KernelLog
	// Params reads and sets the parameters of the kernel by name, for
	// sysctl. It is nil on Linux, which has /proc/sys.
	Params Params
	// Mounts reads the table of mounts, for df, lsblk, mount, umount and
	// mountpoint. It is nil on Linux, which has /proc/self/mountinfo.
	Mounts Mounts
	// Mounter mounts and unmounts file systems, for mount and umount.
	Mounter Mounter
	// Loops sets up loop devices, for losetup and mount.
	Loops Loops
	// Blocks lists the block devices, for lsblk, blkid and findfs. It is nil on Linux, which
	// has /sys/block.
	Blocks Blocks
	// PCI reads the devices of PCI, for lspci. It is nil on Linux, which has
	// /sys/bus/pci.
	PCI PCIBus
	// USB reads the devices of USB, for lsusb. It is nil on Linux, which has
	// /sys/bus/usb.
	USB USBBus
	// SCSI reads the devices of SCSI, for lsscsi. It is nil on Linux, which
	// has /sys/bus/scsi, and on the BSD systems and macOS.
	SCSI SCSIBus
	// Counters reads the counters of the disks and of the network
	// interfaces, and what the machine says about its processors, for
	// btop.
	Counters Counters
	// CPUs describes the processors, for lscpu.
	CPUs CPUs
	// DiskIO counts what the disks do, for iostat.
	DiskIO DiskIO
	// Watcher tells the changes of files, for entr and inotifywait. It is
	// nil on a system that tells none.
	Watcher Watcher
	// Limits reads the limits of the process, for getconf.
	Limits Limits
	// ProcLimits reads and sets the limits of a process, for prlimit.
	ProcLimits ProcLimits
	// OOMScores reads and sets how soon the system ends a process when it
	// has no memory left, for choom. It is nil outside Linux.
	OOMScores OOMScores
	// Exits tells when processes end that are no children of the caller, for
	// waitpid and pidwait.
	Exits Exits
	// Privs reads the privileges of the process, for setpriv.
	Privs Privileges
	// IPC makes and removes the objects of System V IPC and of POSIX IPC,
	// and reads the counts of semaphores, for ipcs, ipcrm, ipcmk and lsipc.
	IPC IPC
	// NetConfig reads and changes the links, the addresses, the routes,
	// the neighbors and the rules of routing, for ip.
	NetConfig NetConfig
	// Resolver looks up the addresses of names, for nc and wget.
	Resolver Resolver
	// Sockets opens connections, listeners and sockets of datagrams, for
	// nc and wget.
	Sockets Sockets
	// SocketTable lists the sockets of the system, for ss and netstat.
	SocketTable SocketTable
	// Pinger sends echo requests of ICMP, for ping, mtr and tracepath.
	Pinger Pinger
	// NameServers gives the servers of DNS of the system. It is nil where
	// /etc/resolv.conf names them.
	NameServers NameServers
	// Zone gives the time zone of the system. It is nil where the file
	// /etc/localtime holds it.
	Zone SystemZone
	// Fetch sends requests of HTTP through the browser, for curl and wget.
	// It is nil outside the browser build (D80).
	Fetch Fetcher
	// Logins reads the log of logins of macOS, for last. The other systems
	// keep it in a file.
	Logins Logins
	// Namespaces describes the namespaces of Linux, for lsns. It is nil on
	// the other systems.
	Namespaces Namespaces
	// NamespaceFiles opens namespaces that have no path, for nsenter. It is
	// nil on the systems without namespaces.
	NamespaceFiles NamespaceFiles
	// FileProbe asks for what /proc does not say about open files, for lsfd.
	// It is nil on the systems other than Linux.
	FileProbe FileProber
}

// Clock gives the time and sleeps.
type Clock interface {
	// Now returns the time.
	Now() time.Time
	// Sleep waits for d, or until ctx ends. It returns the error of ctx
	// when ctx ends first.
	Sleep(ctx context.Context, d time.Duration) error
}

// Uname holds the fields of uname(2).
type Uname struct {
	Sysname, Nodename, Release, Version, Machine, Domainname string
	// Processor is the architecture that the programs of the system are
	// built for, as hw.machine_arch of macOS and the BSD systems gives it.
	// It is empty where uname(2) is all that the system says, as on Linux.
	Processor string
}

// System gives what the kernel says about the system.
type System interface {
	// Uname returns the fields of uname(2).
	Uname() (Uname, error)
	// NumCPU returns the number of processors that the process can use,
	// after its affinity and the quota of its control group, and the
	// number that the system has installed.
	NumCPU() (usable, installed int, err error)
	// HostID returns the identifier of the host, as gethostid(3) of the
	// system gives it. glibc takes the four bytes of /etc/hostid, or the
	// IPv4 address of the host name with its halves swapped.
	HostID() (uint32, error)
}

// IDs holds the user and group IDs of the process.
type IDs struct {
	UID, EUID, GID, EGID int
	// Groups holds the supplementary groups.
	Groups []int
}

// User is an entry of the database of users, as /etc/passwd holds it.
type User struct {
	Name  string
	UID   int
	GID   int
	Gecos string
	Home  string
	Shell string
}

// Group is an entry of the database of groups, as /etc/group holds it.
type Group struct {
	Name    string
	GID     int
	Members []string
}

// Users gives the IDs of the process and the database of users and groups.
// hail reads /etc/passwd and /etc/group, and no module of NSS (D47).
type Users interface {
	// IDs returns the IDs of the process.
	IDs() (IDs, error)
	// LookupUser finds a user by name, or by number when byID is true.
	// It fails with an error that wraps ErrNotFound when no user matches.
	LookupUser(name string, uid int, byID bool) (User, error)
	// LookupGroup finds a group by name, or by number when byID is true.
	// It fails with an error that wraps ErrNotFound when no group matches.
	LookupGroup(name string, gid int, byID bool) (Group, error)
}

// ErrNotFound is the error of a lookup that finds no entry.
var ErrNotFound = errors.New("not found")

// unsupported is the error of a part of Host that the platform lacks.
var unsupported = errors.ErrUnsupported

// clock returns the clock of h, or the clock of the system when h has none.
func (h Host) clock() Clock {
	if h.Clock != nil {
		return h.Clock
	}
	return systemClock{}
}

// Now returns the time of the clock of inv.
func (inv *Invocation) Now() time.Time {
	return inv.Host.clock().Now()
}

// FileNow returns the time that sets a time of a file to now through
// [vfs.Chtimes]. It is [vfs.Now] with the clock of the system, so that a user
// who can write a file and does not own it can set its times. With another
// clock, it is the time of that clock.
func (inv *Invocation) FileNow() time.Time {
	if _, ok := inv.Host.clock().(systemClock); ok {
		return vfs.Now
	}
	return inv.Now()
}

// Sleep waits for d on the clock of inv, or until ctx ends.
func (inv *Invocation) Sleep(ctx context.Context, d time.Duration) error {
	return inv.Host.clock().Sleep(ctx, d)
}

// systemClock is the clock of the system.
type systemClock struct{}

func (systemClock) Now() time.Time {
	return time.Now()
}

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// numCPU is the part of System that Go gives on every platform.
func numCPU() int {
	return runtime.NumCPU()
}
