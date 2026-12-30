package applet

import "io/fs"

// FileProber asks Linux for what /proc does not say about the open files of the
// processes, for lsfd. It is nil on the other systems. An error holds the
// errno of the call that failed.
type FileProber interface {
	// PIDFD opens a descriptor that stands for the process pid. It returns what
	// describes that descriptor, and the text of its file in fdinfo.
	PIDFD(pid int) (fs.FileInfo, []byte, error)
	// Shares reports whether the thread tid of the process pid uses the same
	// part as the process.
	Shares(pid, tid int, part TaskPart) (bool, error)
	// ReadMemory reads the memory of the process pid at the address addr into b,
	// and returns the count of bytes.
	ReadMemory(pid int, addr uint64, b []byte) (int, error)
	// TunNamespace returns the number of the network namespace that holds the
	// interface of the descriptor fd of the process pid, which is an open
	// /dev/net/tun.
	TunNamespace(pid, fd int) (uint64, error)
	// PageSize returns the size of a page of memory in bytes.
	PageSize() int
	// Arch returns the architecture whose numbers of flags and of system calls
	// /proc shows, with the name that Go has for it.
	Arch() string
}

// TaskPart is a part of a process that its threads share, unless one made its
// own.
type TaskPart int

// The parts of a process that a thread can have for itself.
const (
	// TaskMemory is the memory, and so the files that it maps.
	TaskMemory TaskPart = iota
	// TaskFiles is the table of the descriptors.
	TaskFiles
	// TaskFolders is the working directory, the root directory and the umask.
	TaskFolders
)
