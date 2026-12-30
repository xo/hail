package applet

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

// semctlTrap is the number of the system call of semctl.
const semctlTrap = unix.SYS___SEMCTL

// ipcObjects returns the file of the kind kind of /proc/sysvipc, from the
// arrays of the kernel that ipcs of FreeBSD reads.
func ipcObjects(kind IPCKind) ([]byte, error) {
	name := map[IPCKind]string{
		IPCQueue: "kern.ipc.msqids", IPCSemaphores: "kern.ipc.sema", IPCShared: "kern.ipc.shmsegs",
	}[kind]
	mib, err := nameMIB(name)
	if err != nil {
		return nil, err
	}
	b, err := getParam(mib, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return ipcTable(runtime.GOOS, kind, b), nil
}

// ipcLimits returns the file name of /proc/sys/kernel, from the parameters
// of the kernel that have the names of the limits.
func ipcLimits(_ IPCKind, name string) ([]byte, error) {
	var vals []uint64
	for _, n := range ipcLimitNames[name] {
		mib, err := nameMIB("kern.ipc." + n)
		if err != nil {
			return nil, err
		}
		b, err := getParam(mib, nil)
		if err != nil {
			return nil, fmt.Errorf("kern.ipc.%s: %w", n, err)
		}
		vals = append(vals, ipcField{size: len(b)}.read(b))
	}
	return ipcLimitFile(vals), nil
}

// ipcFile makes freebsdSource an ipcSource.
func (freebsdSource) ipcFile(name string) ([]byte, error) {
	return ipcFile(name)
}
