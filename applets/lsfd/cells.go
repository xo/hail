package lsfd

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/openfiles"
)

// deletedMark is what Linux writes after the name of a file that is gone.
const deletedMark = " (deleted)"

// pick returns 1 when b is true, and 0 otherwise.
func pick(b bool) int {
	if b {
		return 1
	}
	return 0
}

// formatID returns the number id, or "" for 0, which stands for a number that
// is not known.
func formatID(id uint64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatUint(id, 10)
}

// cell returns the value of the column id for f. It is empty for a value that
// the file does not have.
func (g *gatherer) cell(ctx context.Context, f *file, id int) string {
	switch id {
	case colCommand:
		return f.Comm
	case colPID:
		return strconv.Itoa(f.pid)
	case colTID:
		return strconv.Itoa(f.tid)
	case colUID:
		return strconv.Itoa(f.uid)
	case colUser:
		return g.userName(f.uid)
	case colKThread:
		return strconv.Itoa(pick(f.kernel))
	case colAssoc:
		return f.use()
	case colFD:
		if f.fd >= 0 {
			return strconv.Itoa(f.fd)
		}
		return ""
	case colKName:
		return f.target
	case colName:
		return g.name(ctx, f)
	case colMode:
		return f.access()
	case colXmode:
		return f.extendedAccess()
	case colPos:
		if f.region != nil {
			return strconv.FormatUint(f.region.Offset, 10)
		}
		return strconv.FormatInt(f.info.Pos, 10)
	case colMapLen:
		if f.region != nil && g.probe != nil {
			return strconv.FormatUint((f.region.End-f.region.Start)/uint64(max(1, g.probe.PageSize())), 10)
		}
		return ""
	case colFlags:
		if g.probe == nil {
			return ""
		}
		return openFlags(g.probe.Arch(), f.info.Flags)
	case colDevType:
		switch f.class {
		case classChar:
			return "char"
		case classBlock:
			return "blk"
		}
		return "nodev"
	case colType, colSource:
		if f.failed != nil {
			if id == colType {
				return "ERROR"
			}
			return f.failed.String()
		}
	}
	if f.failed != nil {
		return ""
	}
	return g.fileCell(ctx, f, id)
}

// fileCell returns the value of a column that needs the details of f.
func (g *gatherer) fileCell(ctx context.Context, f *file, id int) string {
	dev, rdev := newDevice(f.stat.Dev), newDevice(f.stat.Rdev)
	switch id {
	case colType:
		return g.kind(f)
	case colStatType:
		return statTypes[f.class]
	case colSource:
		return g.source(f)
	case colDeleted:
		return strconv.Itoa(pick(f.deleted()))
	case colDev:
		return dev.String()
	case colRdev:
		return rdev.String()
	case colMajMin:
		if f.isDevice() {
			return rdev.String()
		}
		return dev.String()
	case colPartition:
		if f.class == classBlock {
			return g.devices.partition(rdev)
		}
		return g.devices.partition(dev)
	case colCharDriver:
		if f.class == classChar {
			return driver(g.devices.char, rdev)
		}
	case colBlockDriver:
		if f.class == classBlock {
			return driver(g.devices.block, rdev)
		}
	case colMiscDev:
		if f.class == classChar && rdev.major == miscMajor {
			return g.devices.miscName(rdev)
		}
	case colInode:
		return strconv.FormatUint(f.stat.Ino, 10)
	case colNlink:
		return strconv.FormatUint(f.stat.Nlink, 10)
	case colSize:
		return strconv.FormatInt(f.size, 10)
	case colFUID:
		return strconv.Itoa(f.stat.UID)
	case colOwner:
		return g.userName(f.stat.UID)
	case colMountID:
		id, ok := f.info.Value("mnt_id")
		if !ok {
			return "0"
		}
		return id
	case colNSName, colNSType:
		if kind, ok := f.namespace(); ok {
			if id == colNSType {
				return kind
			}
			return f.target
		}
	case colEndpoints:
		g.needSockets(ctx)
		return g.endpoints(f)
	case colAnon:
		return f.anon()
	}
	if id == colTunDevNetNS || id == colTunIface || id == colSockNetNS && f.class == classChar {
		return g.tunCell(f, id)
	}
	if f.class == classSocket {
		g.needSockets(ctx)
		return g.socketCell(f, id)
	}
	if f.class == classChar {
		return f.terminalCell(id)
	}
	return g.anonCell(f, id)
}

// needSockets reads the sockets when they are not there yet.
func (g *gatherer) needSockets(ctx context.Context) {
	if g.sockets == nil {
		g.readSockets(ctx)
	}
}

// statTypes holds the names of the types of files.
var statTypes = [...]string{
	classUnknown: "UNKN", classRegular: "REG", classFolder: "DIR", classChar: "CHR", classBlock: "BLK", classFIFO: "FIFO", classLink: "LINK",
	classSocket: "SOCK", classAnon: "UNKN",
}

// use returns how the process has f.
func (f *file) use() string {
	if f.fd >= 0 {
		return strconv.Itoa(f.fd)
	}
	return f.assoc
}

// isDevice reports whether f is a file of a device.
func (f *file) isDevice() bool {
	return f.class == classChar || f.class == classBlock
}

// deleted reports whether no folder has f any more. Only a file with a path can
// be in a folder.
func (f *file) deleted() bool {
	return f.stat.Nlink == 0 && strings.HasPrefix(f.target, "/")
}

// kind returns the type of f, with more about a socket or an inode without a
// type.
func (g *gatherer) kind(f *file) string {
	switch {
	case f.class == classSocket && f.protocol != "":
		return f.protocol
	case f.class == classAnon && f.anon() != "":
		return f.anon()
	case g.isQueue(f):
		return "mqueue"
	}
	return statTypes[f.class]
}

// access returns the access of f as r, w and x.
func (f *file) access() string {
	b := []byte("---")
	switch {
	case f.region != nil && f.failed == nil:
		copy(b, f.region.Mode[:min(3, len(f.region.Mode))])
	case f.failed != nil:
		return "???"
	case f.fd < 0 || f.info.Flags&openfiles.OpenPath != 0:
	default:
		// The number 3 opens a device only for ioctl.
		mode := f.info.Flags & 3
		if mode == 0 || mode == openfiles.ReadWrite {
			b[0] = 'r'
		}
		if mode == openfiles.WriteOnly || mode == openfiles.ReadWrite {
			b[1] = 'w'
		}
	}
	return string(b)
}

// extendedAccess returns the access of f, whether it is deleted, its lock, and
// whether the process waits for it.
func (f *file) extendedAccess() string {
	if f.failed != nil {
		return "????--"
	}
	b := []byte(f.access() + "---")
	if f.deleted() {
		b[3] = 'D'
	}
	for _, l := range f.info.Lines("lock:") {
		// The fields are the number, the kind, whether it is mandatory, and the
		// access.
		if w := strings.Fields(l); len(w) > 3 && b[4] != 'L' {
			b[4] = 'l'
			if w[3] == "WRITE" {
				b[4] = 'L'
			}
		}
	}
	if f.fd >= 0 && f.waits[f.fd] {
		b[5] = 'm'
	}
	return string(b)
}

// source returns the file system, the partition or the driver of f.
func (g *gatherer) source(f *file) string {
	if f.isDevice() {
		dev := newDevice(f.stat.Rdev)
		if f.class == classBlock {
			return g.devices.partition(dev)
		}
		return g.devices.charSource(dev)
	}
	if strings.HasPrefix(f.target, anonPrefix) {
		return "anon_inodefs"
	}
	if _, ok := f.namespace(); ok {
		return "nsfs"
	}
	switch name, _, _ := strings.Cut(f.target, ":["); {
	case g.isQueue(f):
		return "mqueue"
	case strings.HasPrefix(f.target, "/"):
	case name == "pipe" && f.class == classFIFO:
		return "pipefs"
	case name == "socket" && f.class == classSocket:
		return "sockfs"
	}
	return g.devices.fileSource(newDevice(f.stat.Dev))
}

// driver returns the name of the driver of dev in the table drivers, or its
// major number.
func driver(drivers map[uint32]string, dev device) string {
	if name := drivers[dev.major]; name != "" {
		return name
	}
	return strconv.FormatUint(uint64(dev.major), 10)
}

// namespaceKinds are the types of namespaces in the names of their files.
var namespaceKinds = [...]string{"cgroup", "ipc", "mnt", "net", "pid", "time", "user", "uts"}

// namespace returns the type of the namespace f.
func (f *file) namespace() (string, bool) {
	kind, _, ok := strings.Cut(f.target, ":[")
	return kind, ok && slices.Contains(namespaceKinds[:], kind)
}

// queueSize is the size of the file of a queue of messages of POSIX, whose text
// has a fixed length.
const queueSize = 80

// isQueue reports whether f is a queue of messages. Where no mount shows the
// file system of the queues, its device has no name, and the name of the file
// has one slash.
func (g *gatherer) isQueue(f *file) bool {
	if f.class != classRegular {
		return false
	}
	dev := newDevice(f.stat.Dev)
	kind := g.devices.mounts[dev]
	return kind == "mqueue" || kind == "" && dev.major == 0 && f.fd >= 0 && f.size == queueSize && strings.LastIndexByte(f.target, '/') == 0
}

// userName returns the name of the user uid, or its number.
func (g *gatherer) userName(uid int) string {
	name, ok := g.names[uid]
	if !ok {
		name = strconv.Itoa(uid)
		if users := g.inv.Host.Users; users != nil {
			if u, err := users.LookupUser("", uid, true); err == nil {
				name = u.Name
			}
		}
		g.names[uid] = name
	}
	return name
}

// name returns the name of f, or what is known about a file without one.
func (g *gatherer) name(ctx context.Context, f *file) string {
	switch {
	case f.failed != nil:
		return f.target
	case f.class == classSocket:
		g.needSockets(ctx)
		if s := g.socketOf(f); s != nil {
			return s.name(f)
		}
	case f.class == classAnon:
		if s := g.anonName(f); s != "" {
			return s
		}
	case f.isPtmx():
		return "tty-index=" + f.terminalCell(colPtmxTTYIndex)
	case f.isTun():
		return g.tunName(f)
	case f.deleted():
		// As in the reference, the blank before the mark stays.
		return strings.TrimSuffix(f.target, strings.TrimSpace(deletedMark))
	}
	return f.target
}

// flagName is a flag of an open file.
type flagName struct {
	bit  uint64
	name string
}

// openFlags returns the names of the flags in bits on the architecture arch.
func openFlags(arch string, bits uint64) string {
	var names []string
	switch bits & 3 {
	case openfiles.WriteOnly:
		names = append(names, "wronly")
	case openfiles.ReadWrite:
		names = append(names, "rdwr")
	}
	// The numbers come from the headers fcntl.h of the kernel, which are under
	// the Linux-syscall-note.
	direct, largeFile, directory, noFollow := uint64(0o40000), uint64(0o100000), uint64(0o200000), uint64(0o400000)
	if arch == "arm64" || arch == "arm" || arch == "ppc64le" {
		directory, noFollow, direct, largeFile = 0o40000, 0o100000, 0o200000, 0o400000
	}
	if arch == "ppc64le" {
		direct, largeFile = 0o400000, 0o200000
	}
	const dsync, sync, tmpfile = 0o10000, 0o4000000, 0o20000000
	list := []flagName{
		{0o100, "creat"}, {0o200, "excl"}, {0o400, "noctty"}, {0o1000, "trunc"}, {0o2000, "append"}, {0o4000, "nonblock"}, {dsync, "dsync"},
		{0o20000, "fasync"}, {direct, "direct"}, {largeFile, "largefile"}, {directory, "directory"}, {noFollow, "nofollow"}, {0o1000000, "noatime"},
		{0o2000000, "cloexec"}, {sync, "_sync"}, {openfiles.OpenPath, "path"}, {tmpfile, "_tmpfile"},
	}
	for _, f := range list {
		if bits&f.bit != 0 {
			names = append(names, f.name)
		}
	}
	return strings.Join(names, ",")
}
