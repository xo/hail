package applet

import (
	"io/fs"
	"maps"
	"strconv"
	"strings"
)

// This file reads the structures in which macOS and the BSD systems give
// the objects of System V IPC, and writes them in the layout of the files
// of /proc/sysvipc of Linux, which ipcs, ipcrm and lsipc read. The files
// ipc_GOOS.go hold the calls. This file builds on every system, so that its
// tests run on Linux.

// ipcField is a number in a structure.
type ipcField struct {
	off, size int
}

// read returns the number f of the structure r.
func (f ipcField) read(r record) uint64 {
	switch f.size {
	case 2:
		return uint64(r.u16(f.off))
	case 4:
		return uint64(r.u32(f.off))
	}
	return r.u64(f.off)
}

// ipcLayout is the layout of the structure of one kind of object.
type ipcLayout struct {
	// head is the offset of the first object, after the limits. size is the
	// size of an object.
	head, size int
	// fields holds the numbers of an object by the names of the columns of
	// /proc. "seq" is the sequence that the ID holds.
	fields map[string]ipcField
	// used is the number that a free entry does not have, and mask the bits
	// of it that count.
	used string
	mask uint64
}

// ipcColumns holds the columns of each file of /proc/sysvipc. The columns
// rss and swap of shm are left out, because only Linux has the numbers. The
// column qbytes, the most bytes that a queue holds, is not in the file of
// Linux, where IPC_STAT gives it.
var ipcColumns = [...][]string{
	IPCQueue: {
		"key", "msqid", "perms", "cbytes", "qnum", "lspid", "lrpid",
		"uid", "gid", "cuid", "cgid", "stime", "rtime", "ctime", "qbytes",
	},
	IPCSemaphores: {"key", "semid", "perms", "nsems", "uid", "gid", "cuid", "cgid", "otime", "ctime"},
	IPCShared: {
		"key", "shmid", "perms", "size", "cpid", "lpid", "nattch",
		"uid", "gid", "cuid", "cgid", "atime", "dtime", "ctime",
	},
}

// ipcPerm returns the fields of an object: those of perm, the structure
// ipc_perm of the system, and more.
func ipcPerm(perm, more map[string]ipcField) map[string]ipcField {
	m := maps.Clone(perm)
	maps.Copy(m, more)
	return m
}

// The structures ipc_perm of each system, from <sys/ipc.h>. The key is a
// long on FreeBSD and OpenBSD, and an int on macOS. NetBSD has the structure
// ipc_perm_sysctl.
var (
	freebsdPerm = map[string]ipcField{
		"cuid": {0, 4}, "cgid": {4, 4}, "uid": {8, 4}, "gid": {12, 4}, "perms": {16, 2}, "seq": {18, 2}, "key": {24, 8},
	}
	netbsdPerm = map[string]ipcField{
		"key": {0, 8}, "uid": {8, 4}, "gid": {12, 4}, "cuid": {16, 4}, "cgid": {20, 4}, "perms": {24, 4}, "seq": {28, 2},
	}
	openbsdPerm = map[string]ipcField{
		"cuid": {0, 4}, "cgid": {4, 4}, "uid": {8, 4}, "gid": {12, 4}, "perms": {16, 4}, "seq": {20, 2}, "key": {24, 8},
	}
	// The structures of macOS are packed to 4 bytes.
	darwinPerm = map[string]ipcField{
		"uid": {0, 4}, "gid": {4, 4}, "cuid": {8, 4}, "cgid": {12, 4}, "perms": {16, 2}, "seq": {18, 2}, "key": {20, 4},
	}
)

// The bits of the mode of a segment on FreeBSD and NetBSD, from <sys/shm.h>,
// and the bit of a set of semaphores that is in use, from <sys/sem.h>.
const (
	bsdShmRemoved = 0x400
	bsdShmUsed    = 0x800
	bsdSemUsed    = 0o1000
)

// ipcLayouts holds the layouts of each system by its GOOS, from <sys/msg.h>,
// <sys/sem.h> and <sys/shm.h>, in the order of [IPCKind]. An entry of
// FreeBSD is the structure of the kernel, which holds pointers after the
// structure that programs see.
var ipcLayouts = map[string][3]ipcLayout{
	"freebsd": {
		IPCQueue: {size: 120, used: "qbytes", mask: 1<<64 - 1, fields: ipcPerm(freebsdPerm, map[string]ipcField{
			"cbytes": {48, 8}, "qnum": {56, 8}, "qbytes": {64, 8}, "lspid": {72, 4}, "lrpid": {76, 4},
			"stime": {80, 8}, "rtime": {88, 8}, "ctime": {96, 8},
		})},
		IPCSemaphores: {size: 80, used: "perms", mask: bsdSemUsed, fields: ipcPerm(freebsdPerm, map[string]ipcField{
			"nsems": {40, 2}, "otime": {48, 8}, "ctime": {56, 8},
		})},
		IPCShared: {size: 104, used: "perms", mask: bsdShmUsed, fields: ipcPerm(freebsdPerm, map[string]ipcField{
			"size": {32, 8}, "lpid": {40, 4}, "cpid": {44, 4}, "nattch": {48, 4},
			"atime": {56, 8}, "dtime": {64, 8}, "ctime": {72, 8},
		})},
	},
	"netbsd": {
		IPCQueue: {head: 24, size: 96, used: "qbytes", mask: 1<<64 - 1, fields: ipcPerm(netbsdPerm, map[string]ipcField{
			"qnum": {32, 8}, "qbytes": {40, 8}, "cbytes": {48, 8}, "lspid": {56, 4}, "lrpid": {60, 4},
			"stime": {64, 8}, "rtime": {72, 8}, "ctime": {80, 8},
		})},
		IPCSemaphores: {head: 40, size: 56, used: "perms", mask: bsdSemUsed, fields: ipcPerm(netbsdPerm, map[string]ipcField{
			"nsems": {32, 2}, "otime": {40, 8}, "ctime": {48, 8},
		})},
		IPCShared: {head: 24, size: 80, used: "perms", mask: bsdShmUsed, fields: ipcPerm(netbsdPerm, map[string]ipcField{
			"size": {32, 8}, "lpid": {40, 4}, "cpid": {44, 4}, "atime": {48, 8}, "dtime": {56, 8}, "ctime": {64, 8},
			"nattch": {72, 4},
		})},
	},
	"openbsd": {
		IPCQueue: {head: 24, size: 160, used: "qbytes", mask: 1<<64 - 1, fields: ipcPerm(openbsdPerm, map[string]ipcField{
			"cbytes": {48, 8}, "qnum": {56, 8}, "qbytes": {64, 8}, "lspid": {72, 4}, "lrpid": {76, 4},
			"stime": {80, 8}, "rtime": {96, 8}, "ctime": {112, 8},
		})},
		IPCSemaphores: {head: 40, size: 112, used: "ctime", mask: 1<<64 - 1, fields: ipcPerm(openbsdPerm, map[string]ipcField{
			"nsems": {40, 2}, "otime": {48, 8}, "ctime": {64, 8},
		})},
		IPCShared: {head: 24, size: 104, used: "cpid", mask: 1<<32 - 1, fields: ipcPerm(openbsdPerm, map[string]ipcField{
			"size": {32, 4}, "lpid": {36, 4}, "cpid": {40, 4}, "nattch": {44, 2},
			"atime": {48, 8}, "dtime": {64, 8}, "ctime": {80, 8},
		})},
	},
	"darwin": {
		IPCQueue: {size: 116, used: "qbytes", mask: 1<<64 - 1, fields: ipcPerm(darwinPerm, map[string]ipcField{
			"cbytes": {32, 8}, "qnum": {40, 8}, "qbytes": {48, 8}, "lspid": {56, 4}, "lrpid": {60, 4},
			"stime": {64, 8}, "rtime": {76, 8}, "ctime": {88, 8},
		})},
		IPCSemaphores: {size: 72, used: "perms", mask: bsdSemUsed, fields: ipcPerm(darwinPerm, map[string]ipcField{
			"nsems": {28, 2}, "otime": {32, 8}, "ctime": {44, 8},
		})},
		IPCShared: {size: 76, used: "perms", mask: bsdShmUsed, fields: ipcPerm(darwinPerm, map[string]ipcField{
			"size": {24, 8}, "lpid": {32, 4}, "cpid": {36, 4}, "nattch": {40, 2},
			"atime": {44, 8}, "dtime": {52, 8}, "ctime": {60, 8},
		})},
	},
}

// ipcHeader returns the first line of the file of the kind kind.
func ipcHeader(kind IPCKind) []byte {
	return []byte(strings.Join(ipcColumns[kind], " ") + "\n")
}

// ipcEntry adds the line of the entry r with the index i to b, unless the
// entry is free.
func (l ipcLayout) ipcEntry(b []byte, kind IPCKind, i int, r record) []byte {
	if l.fields[l.used].read(r)&l.mask == 0 {
		return b
	}
	for _, name := range ipcColumns[kind] {
		v := l.fields[name].read(r)
		switch name {
		case "msqid", "semid", "shmid":
			// IXSEQ_TO_IPCID of <sys/ipc.h>.
			b = strconv.AppendInt(b, int64(int32(uint32(l.fields["seq"].read(r))<<16|uint32(i)&0xffff)), 10)
		case "key", "lspid", "lrpid", "cpid", "lpid":
			b = strconv.AppendInt(b, int64(int32(uint32(v))), 10)
		case "perms":
			mode := v & 0o777
			if kind == IPCShared && l.used == "perms" && v&bsdShmRemoved != 0 {
				// Linux marks a segment that waits for its last process
				// with SHM_DEST.
				mode |= 0o1000
			}
			b = strconv.AppendUint(b, mode, 8)
		case "stime", "rtime", "ctime", "atime", "dtime", "otime":
			b = strconv.AppendInt(b, int64(v), 10)
		default:
			b = strconv.AppendUint(b, v, 10)
		}
		b = append(b, ' ')
	}
	b[len(b)-1] = '\n'
	return b
}

// ipcTable returns the file of the kind kind for the array of entries data
// of the system goos.
func ipcTable(goos string, kind IPCKind, data []byte) []byte {
	l := ipcLayouts[goos][kind]
	b := ipcHeader(kind)
	for i, off := 0, l.head; off < len(data); i, off = i+1, off+l.size {
		b = l.ipcEntry(b, kind, i, data[off:min(off+l.size, len(data))])
	}
	return b
}

// ipcFiles are the files of /proc that hold the objects of System V IPC,
// and their limits.
var ipcFiles = map[string]IPCKind{
	"sysvipc/msg": IPCQueue, "sysvipc/sem": IPCSemaphores, "sysvipc/shm": IPCShared,
	"sys/kernel/msgmax": IPCQueue, "sys/kernel/msgmni": IPCQueue, "sys/kernel/msgmnb": IPCQueue,
	"sys/kernel/sem":    IPCSemaphores,
	"sys/kernel/shmmax": IPCShared, "sys/kernel/shmmni": IPCShared, "sys/kernel/shmall": IPCShared,
}

// ipcLimitNames names the limits in each file of /proc/sys/kernel.
var ipcLimitNames = map[string][]string{
	"sys/kernel/msgmax": {"msgmax"}, "sys/kernel/msgmni": {"msgmni"}, "sys/kernel/msgmnb": {"msgmnb"},
	"sys/kernel/sem":    {"semmsl", "semmns", "semopm", "semmni"},
	"sys/kernel/shmmax": {"shmmax"}, "sys/kernel/shmmni": {"shmmni"}, "sys/kernel/shmall": {"shmall"},
}

// ipcLimitFields holds the limits in the structures msginfo, seminfo and
// shminfo of each system. FreeBSD is left out, because it has a parameter
// of the kernel for each limit.
var ipcLimitFields = map[string]map[string]ipcField{
	"netbsd": {
		"msgmax": {0, 4}, "msgmni": {4, 4}, "msgmnb": {8, 4},
		"semmni": {4, 4}, "semmns": {8, 4}, "semmsl": {16, 4}, "semopm": {20, 4},
		"shmmax": {0, 8}, "shmmni": {12, 4}, "shmall": {20, 4},
	},
	"openbsd": {
		"msgmax": {0, 4}, "msgmni": {4, 4}, "msgmnb": {8, 4},
		"semmni": {0, 4}, "semmns": {4, 4}, "semmsl": {12, 4}, "semopm": {16, 4},
		"shmmax": {0, 4}, "shmmni": {8, 4}, "shmall": {16, 4},
	},
	"darwin": {
		"msgmax": {0, 4}, "msgmni": {4, 4}, "msgmnb": {8, 4},
		"semmni": {4, 4}, "semmns": {8, 4}, "semmsl": {16, 4}, "semopm": {20, 4},
		"shmmax": {0, 8}, "shmmni": {16, 8}, "shmall": {32, 8},
	},
}

// ipcLimit returns the file name of /proc/sys/kernel for the structure info
// of the system goos.
func ipcLimit(goos, name string, info []byte) ([]byte, error) {
	var vals []uint64
	for _, n := range ipcLimitNames[name] {
		f, ok := ipcLimitFields[goos][n]
		if !ok || len(info) < f.off+f.size {
			return nil, &fs.PathError{Op: "open", Path: procPath(0, name), Err: unsupported}
		}
		vals = append(vals, f.read(info))
	}
	return ipcLimitFile(vals), nil
}

// ipcLimitFile returns the file of /proc/sys/kernel that holds vals.
func ipcLimitFile(vals []uint64) []byte {
	var b []byte
	for i, v := range vals {
		if i > 0 {
			b = append(b, '\t')
		}
		b = strconv.AppendUint(b, v, 10)
	}
	return append(b, '\n')
}
