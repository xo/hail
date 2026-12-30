package applet

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// SystemHost returns the parts of Host that the system gives.
func SystemHost() Host {
	return Host{
		Clock:  systemClock{},
		System: systemInfo{fs: vfs.OS()},
		Users:  systemUsers(),
		Procs:  systemProcs(),
		// The acts on the system.
		Locks:    systemLocks{},
		Signals:  systemSignals{},
		Priority: systemPriority{},
		Net:      systemNetwork{},
		Terms:    systemTerminals{},
		Sched:    systemSched{},
		Kernel:   systemKernel{},
		Params:   hostParams(),
		Mounts:   hostMounts(),
		Mounter:  hostMounter(),
		Loops:    hostLoops(),
		Blocks:   hostBlocks(),
		PCI:      hostPCI(),
		USB:      hostUSB(),
		SCSI:     hostSCSI(),
		Counters: hostCounters(),
		CPUs:     hostCPUs{},
		DiskIO:   hostDiskIO{},
		Watcher:  hostWatcher(),
		Limits:   systemLimits{},
		// ProcLimits reads the limits that hail starts a program with.
		ProcLimits: systemProcLimits{},
		OOMScores:  hostOOMScores(),
		Exits:      systemExits{},
		Privs:      systemPrivs{},
		IPC:        systemIPC{},
		// NetConfig speaks rtnetlink on Linux, and reads the routing
		// socket on macOS and the BSD systems.
		NetConfig:   systemNetConfig{},
		NameServers: systemNameServers(),
		Zone:        systemZone(),
		Resolver:    systemSockets{},
		Sockets:     systemSockets{},
		SocketTable: systemSocketTable(),
		Pinger:      systemPinger{},
		Fetch:       systemFetcher(),
		Logins:      systemLogins(),
		Namespaces:  hostNamespaces(),
		// nil on the systems without namespaces.
		NamespaceFiles: hostNamespaceFiles(),
		// nil outside Linux.
		FileProbe: hostFileProbe(),
	}
}

// systemInfo is the part System of the system. It reads /proc, /sys and
// /etc through fs.
type systemInfo struct {
	fs vfs.Namespace
}

func (systemInfo) Uname() (Uname, error) {
	return uname()
}

// FileUsers reads the users from /etc/passwd and the groups from
// /etc/group of the file system FS, and the IDs of the process from the
// process. hail reads no module of NSS (D47).
type FileUsers struct {
	// FS holds /etc/passwd and /etc/group.
	FS vfs.Namespace
	// Process holds the IDs. When it is nil, the IDs are those of the
	// process.
	Process *IDs
}

// IDs returns the IDs of the process.
func (u *FileUsers) IDs() (IDs, error) {
	if u.Process != nil {
		return *u.Process, nil
	}
	return processIDs()
}

// LookupUser finds a user in /etc/passwd.
func (u *FileUsers) LookupUser(name string, uid int, byID bool) (User, error) {
	var found User
	err := u.scan("/etc/passwd", 7, func(f []string) bool {
		id, err := strconv.Atoi(f[2])
		if err != nil || (byID && id != uid) || (!byID && f[0] != name) {
			return false
		}
		gid, _ := strconv.Atoi(f[3])
		found = User{Name: f[0], UID: id, GID: gid, Gecos: f[4], Home: f[5], Shell: f[6]}
		return true
	})
	return found, err
}

// LookupGroup finds a group in /etc/group.
func (u *FileUsers) LookupGroup(name string, gid int, byID bool) (Group, error) {
	var found Group
	err := u.scan("/etc/group", 4, func(f []string) bool {
		id, err := strconv.Atoi(f[2])
		if err != nil || (byID && id != gid) || (!byID && f[0] != name) {
			return false
		}
		found = Group{Name: f[0], GID: id}
		if f[3] != "" {
			found.Members = strings.Split(f[3], ",")
		}
		return true
	})
	return found, err
}

// scan reads the file p, a table of fields split by ":", and calls match on
// each line with n fields until it returns true. It fails with ErrNotFound
// when no line matches, and when the file does not exist, as on Windows,
// where getpwnam of glibc finds no entry and sets no error.
func (u *FileUsers) scan(p string, n int, match func([]string) bool) error {
	fsys, name, err := u.FS.Resolve(p)
	if err != nil {
		return err
	}
	buf, err := fs.ReadFile(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", p, ErrNotFound)
	}
	if err != nil {
		return err
	}
	s := bufio.NewScanner(bytes.NewReader(buf))
	for s.Scan() {
		f := strings.Split(s.Text(), ":")
		if len(f) == n && match(f) {
			return nil
		}
	}
	return fmt.Errorf("%s: %w", p, ErrNotFound)
}
