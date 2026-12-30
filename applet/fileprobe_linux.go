//go:build linux && !wasip2

package applet

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/vfs"
)

// systemFileProbe is the part FileProbe of Linux.
type systemFileProbe struct{}

// hostFileProbe returns the part FileProbe of Linux.
func hostFileProbe() FileProber {
	return systemFileProbe{}
}

// maxFdinfo bounds the text of a file in fdinfo.
const maxFdinfo = 1 << 16

// PIDFD opens a pidfd and describes it.
func (systemFileProbe) PIDFD(pid int) (fs.FileInfo, []byte, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, nil, os.NewSyscallError("pidfd_open", err)
	}
	defer unix.Close(fd)
	name := strconv.Itoa(fd)
	fsys, p, err := vfs.OS().Resolve("/proc/self")
	if err != nil {
		return nil, nil, err
	}
	info, err := fs.Stat(fsys, p+"/fd/"+name)
	if err != nil {
		return nil, nil, err
	}
	f, err := fsys.Open(p + "/fdinfo/" + name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, maxFdinfo))
	return info, text, err
}

// kcmpTypes gives the type of kcmp(2) for a part, from the header kcmp.h,
// which is under the Linux-syscall-note.
var kcmpTypes = [...]uintptr{TaskMemory: 1, TaskFiles: 2, TaskFolders: 3}

// Shares compares the part of the two threads with kcmp(2).
func (systemFileProbe) Shares(pid, tid int, part TaskPart) (bool, error) {
	order, _, errno := unix.Syscall6(unix.SYS_KCMP, uintptr(pid), uintptr(tid), kcmpTypes[part], 0, 0, 0)
	if errno != 0 {
		return false, os.NewSyscallError("kcmp", errno)
	}
	return order == 0, nil
}

// ReadMemory reads the memory with process_vm_readv(2).
func (systemFileProbe) ReadMemory(pid int, addr uint64, b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if uint64(uintptr(addr)) != addr {
		return 0, unix.EFAULT
	}
	local := []unix.Iovec{{Base: &b[0]}}
	local[0].SetLen(len(b))
	n, err := unix.ProcessVMReadv(pid, local, []unix.RemoteIovec{{Base: uintptr(addr), Len: len(b)}}, 0)
	return max(n, 0), os.NewSyscallError("process_vm_readv", err)
}

// TunNamespace takes a copy of the descriptor and asks it for the namespace of
// its interface.
func (systemFileProbe) TunNamespace(pid, fd int) (uint64, error) {
	p, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return 0, os.NewSyscallError("pidfd_open", err)
	}
	defer unix.Close(p)
	t, err := unix.PidfdGetfd(p, fd, 0)
	if err != nil {
		return 0, os.NewSyscallError("pidfd_getfd", err)
	}
	defer unix.Close(t)
	n, err := unix.IoctlRetInt(t, unix.TUNGETDEVNETNS)
	if err != nil {
		return 0, fmt.Errorf("TUNGETDEVNETNS: %w", err)
	}
	defer unix.Close(n)
	var st unix.Stat_t
	if err := unix.Fstat(n, &st); err != nil {
		return 0, os.NewSyscallError("fstat", err)
	}
	return uint64(st.Ino), nil
}

// PageSize returns the size of a page.
func (systemFileProbe) PageSize() int {
	return unix.Getpagesize()
}

// Arch returns the architecture of hail. A process of 32 bits on a kernel of 64
// bits has the same flags here on amd64.
func (systemFileProbe) Arch() string {
	return runtime.GOARCH
}
