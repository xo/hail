//go:build linux && !wasip2

package applet

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

const (
	// fileIDNSFS is the type of a handle of a namespace, which
	// golang.org/x/sys/unix does not name.
	fileIDNSFS = 0xf1
	// nsHandleSize is the size of a handle of a namespace: the ID, the kind and
	// the inode. A kind of 0 and an inode of 0 fit every namespace.
	nsHandleSize = 16
)

// systemNamespaceFiles is the part NamespaceFiles of Linux.
type systemNamespaceFiles struct{}

// hostNamespaceFiles returns the part NamespaceFiles of Linux.
func hostNamespaceFiles() NamespaceFiles {
	return systemNamespaceFiles{}
}

// Process opens the process pid.
func (systemNamespaceFiles) Process(pid int, inode uint64) (*os.File, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, fmt.Errorf("pidfd_open: %w", err)
	}
	if inode != 0 {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil || uint64(st.Ino) != inode {
			_ = unix.Close(fd)
			return nil, fmt.Errorf("the inode of the process: %w", unix.ESRCH)
		}
	}
	return os.NewFile(uintptr(fd), "process"), nil
}

// ByID opens the namespace id through a handle of the file system of the
// namespaces, which older kernels do not have. The mount namespace of the process
// stands for that file system.
func (systemNamespaceFiles) ByID(id uint64) (*os.File, error) {
	own, err := unix.Open("/proc/self/ns/mnt", unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("the own mount namespace: %w", err)
	}
	defer unix.Close(own)
	h := make([]byte, nsHandleSize)
	binary.NativeEndian.PutUint64(h, id)
	fd, err := unix.OpenByHandleAt(own, unix.NewFileHandle(fileIDNSFS, h), unix.O_RDONLY|unix.O_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("open_by_handle_at: %w", err)
	}
	return os.NewFile(uintptr(fd), "namespace"), nil
}

// Socket takes a copy of the socket and asks it for its namespace.
func (systemNamespaceFiles) Socket(process *os.File, fd int) (*os.File, error) {
	p := int(process.Fd())
	defer runtime.KeepAlive(process)
	s, err := unix.PidfdGetfd(p, fd, 0)
	if err != nil {
		return nil, &os.SyscallError{Syscall: fmt.Sprintf("pidfd_getfd(%d, %d)", p, fd), Err: err}
	}
	defer unix.Close(s)
	n, err := unix.IoctlRetInt(s, unix.SIOCGSKNS)
	if err != nil {
		return nil, &os.SyscallError{Syscall: fmt.Sprintf("ioctl(%d, SIOCGSKNS)", s), Err: err}
	}
	return os.NewFile(uintptr(n), "namespace"), nil
}

// UserParent opens the user namespace above the one of f.
func (systemNamespaceFiles) UserParent(f *os.File) (*os.File, error) {
	defer runtime.KeepAlive(f)
	n, err := unix.IoctlRetInt(int(f.Fd()), unix.NS_GET_USERNS)
	if err != nil {
		return nil, fmt.Errorf("NS_GET_USERNS: %w", err)
	}
	return os.NewFile(uintptr(n), "namespace"), nil
}
