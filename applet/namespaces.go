package applet

import "errors"

// Namespaces describes the namespaces of Linux, for lsns. It is nil on the
// other systems, which have none.
type Namespaces interface {
	// Namespace describes the namespace that the open file f names, such as
	// a file of /proc/PID/ns or of /run/netns. f has a method Fd() uintptr
	// where the namespace is one of the system. It fails with a
	// *NamespaceCallError when the kernel lacks a call that lsns needs.
	Namespace(f any) (*Namespace, error)
	// SocketNamespace describes the namespace of the network of the
	// descriptor fd of the process pid, which is a socket.
	SocketNamespace(pid, fd int) (*Namespace, error)
}

// NamespaceKind is a kind of namespace.
type NamespaceKind int

// The kinds of namespaces.
const (
	MountNamespace NamespaceKind = iota
	NetNamespace
	PIDNamespace
	UTSNamespace
	IPCNamespace
	UserNamespace
	CgroupNamespace
	TimeNamespace
)

// Namespace is a namespace of Linux.
type Namespace struct {
	Kind NamespaceKind
	// ID is the number of the inode, as in "net:[4026531840]".
	ID uint64
	// Owner is the user namespace that owns the namespace, and Parent is
	// the namespace above a user or PID namespace. Each is nil when the
	// kernel does not show it to the process.
	Owner, Parent *Namespace
	// UID is the user who made a user namespace, and 0 for the other kinds.
	UID int
	// NetID is the number that the namespace of the process gives to a
	// namespace of the network, or -1 when it has none.
	NetID int32
}

// NamespaceCallError is the error of a call that the kernel lacks. Name is the
// name of the call in ioctl_ns(2).
type NamespaceCallError struct {
	Name string
}

// Error returns the text of the error.
func (e *NamespaceCallError) Error() string {
	return "the kernel has no " + e.Name
}

// Unwrap returns [errors.ErrUnsupported].
func (e *NamespaceCallError) Unwrap() error {
	return errors.ErrUnsupported
}
