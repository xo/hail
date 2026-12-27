package applet

import "os"

// NamespaceFiles opens the namespaces of Linux that no path names, for
// nsenter. The caller closes each file. An error holds the errno of the call that
// failed.
type NamespaceFiles interface {
	// Process opens a descriptor of the process pid, which setns(2) takes for
	// the namespaces of the process. When inode is not 0, it is the number of
	// the process in the file system of these descriptors, and Process gives
	// ESRCH for a process with another number.
	Process(pid int, inode uint64) (*os.File, error)
	// ByID opens the namespace with the number id.
	ByID(id uint64) (*os.File, error)
	// Socket opens the network namespace of the descriptor fd, a socket, of the
	// process of the descriptor process. The error is an [*os.SyscallError],
	// which names the call that failed.
	Socket(process *os.File, fd int) (*os.File, error)
	// UserParent opens the user namespace above the user namespace f.
	UserParent(f *os.File) (*os.File, error)
}
