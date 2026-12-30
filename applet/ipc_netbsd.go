package applet

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/unix"
)

// semctlTrap is the number of the system call of semctl.
const semctlTrap = unix.SYS___SEMCTL

// ipcInfo returns the structures of the kind kind, from the parameter
// kern.ipc.sysvipc_info. The numbers are those of <sys/sysctl.h>.
func ipcInfo(kind IPCKind) ([]byte, error) {
	const kernSysvipc, sysvipcInfo = 82, 1
	sub := map[IPCKind]int32{IPCQueue: 4, IPCSemaphores: 5, IPCShared: 6}[kind]
	b, err := getParam([]int32{unix.CTL_KERN, kernSysvipc, sysvipcInfo, sub}, nil)
	if err != nil {
		return nil, fmt.Errorf("kern.ipc.sysvipc_info: %w", err)
	}
	return b, nil
}

// ipcObjects returns the file of the kind kind of /proc/sysvipc.
func ipcObjects(kind IPCKind) ([]byte, error) {
	b, err := ipcInfo(kind)
	if err != nil {
		return nil, err
	}
	return ipcTable(runtime.GOOS, kind, b), nil
}

// ipcLimits returns the file name of /proc/sys/kernel, which holds limits
// of the kind kind.
func ipcLimits(kind IPCKind, name string) ([]byte, error) {
	b, err := ipcInfo(kind)
	if err != nil {
		return nil, err
	}
	return ipcLimit(runtime.GOOS, name, b)
}

// ipcFile makes netbsdSource an ipcSource.
func (netbsdSource) ipcFile(name string) ([]byte, error) {
	return ipcFile(name)
}
