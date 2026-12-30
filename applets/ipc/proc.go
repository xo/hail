// Package ipc holds the applets ipcs, lsipc, ipcrm and ipcmk, which follow
// the programs of util-linux (D47, D51). They read the objects of System V IPC
// in /proc/sysvipc through the part Procs of the host. ipcrm removes them
// and ipcmk makes them through the part IPC.
package ipc

import (
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// object is one line of a file of /proc/sysvipc, by the names of the
// columns of its header.
type object map[string]string

// num returns the column name of o as a number, or 0.
func (o object) num(name string) int64 {
	n, _ := strconv.ParseInt(o[name], 10, 64)
	return n
}

// unum returns the column name of o as an unsigned number, or 0.
func (o object) unum(name string) uint64 {
	n, _ := strconv.ParseUint(o[name], 10, 64)
	return n
}

// key returns the key of o, as the 32 bits that /proc prints as a signed
// number.
func (o object) key() uint32 {
	return uint32(int32(o.num("key")))
}

// perms returns the mode of o, which /proc prints in octal.
func (o object) perms() uint32 {
	n, _ := strconv.ParseUint(o["perms"], 8, 32)
	return uint32(n)
}

// The files of /proc/sysvipc, and the column of the ID in each.
var kinds = [...]struct {
	file, id string
}{
	applet.IPCQueue:      {"sysvipc/msg", "msqid"},
	applet.IPCSemaphores: {"sysvipc/sem", "semid"},
	applet.IPCShared:     {"sysvipc/shm", "shmid"},
}

// readObjects returns the objects of the kind kind, in the order of
// /proc.
func readObjects(procs applet.Procs, kind applet.IPCKind) ([]object, error) {
	if procs == nil {
		return nil, nil
	}
	buf, err := procs.ReadFile(0, kinds[kind].file)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(buf), "\n")
	if len(lines) == 0 {
		return nil, nil
	}
	header := strings.Fields(lines[0])
	var objs []object
	for _, l := range lines[1:] {
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		o := make(object, len(header))
		for i, h := range header {
			if i < len(f) {
				o[h] = f[i]
			}
		}
		objs = append(objs, o)
	}
	return objs, nil
}

// id returns the ID of the object o of the kind kind.
func id(o object, kind applet.IPCKind) int64 {
	return o.num(kinds[kind].id)
}
