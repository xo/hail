//go:build linux && !wasip2

package applet

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// maxNamespaces bounds the namespaces above one. Linux nests no more than 32
// user or PID namespaces.
const maxNamespaces = 64

// cloneKinds gives the kind for the flag of clone(2).
var cloneKinds = map[int]NamespaceKind{
	unix.CLONE_NEWNS: MountNamespace, unix.CLONE_NEWNET: NetNamespace, unix.CLONE_NEWPID: PIDNamespace,
	unix.CLONE_NEWUTS: UTSNamespace, unix.CLONE_NEWIPC: IPCNamespace, unix.CLONE_NEWUSER: UserNamespace,
	unix.CLONE_NEWCGROUP: CgroupNamespace, unix.CLONE_NEWTIME: TimeNamespace,
}

// systemNamespaces is the part Namespaces of Linux.
type systemNamespaces struct{}

// hostNamespaces returns the part Namespaces of Linux.
func hostNamespaces() Namespaces {
	return systemNamespaces{}
}

// Namespace describes the namespace of f, and those above it.
func (systemNamespaces) Namespace(f any) (*Namespace, error) {
	d, ok := f.(interface{ Fd() uintptr })
	if !ok {
		return nil, fmt.Errorf("namespace: %w", unix.EBADF)
	}
	return describeNamespace(int(d.Fd()), maxNamespaces)
}

// SocketNamespace takes a copy of the socket fd of the process pid, and
// describes its namespace. The kernel allows both to a user who can trace the
// process and is the root of the namespace.
func (systemNamespaces) SocketNamespace(pid, fd int) (*Namespace, error) {
	p, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, fmt.Errorf("pidfd_open: %w", err)
	}
	defer unix.Close(p)
	s, err := unix.PidfdGetfd(p, fd, 0)
	if err != nil {
		return nil, fmt.Errorf("pidfd_getfd: %w", err)
	}
	defer unix.Close(s)
	n, err := unix.IoctlRetInt(s, unix.SIOCGSKNS)
	if err != nil {
		return nil, fmt.Errorf("SIOCGSKNS: %w", err)
	}
	defer unix.Close(n)
	return describeNamespace(n, maxNamespaces)
}

// describeNamespace describes the namespace of the descriptor fd, and no more
// than depth namespaces above it.
func describeNamespace(fd, depth int) (*Namespace, error) {
	flag, err := unix.IoctlRetInt(fd, unix.NS_GET_NSTYPE)
	if err != nil {
		// A file that is no namespace gives ENOTTY.
		return nil, fmt.Errorf("NS_GET_NSTYPE: %w", err)
	}
	kind, ok := cloneKinds[flag]
	if !ok {
		return nil, fmt.Errorf("a namespace of the kind %#x: %w", flag, unsupported)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, fmt.Errorf("fstat: %w", err)
	}
	n := &Namespace{Kind: kind, ID: uint64(st.Ino), NetID: -1}
	switch kind {
	case UserNamespace:
		if uid, err := unix.IoctlGetUint32(fd, unix.NS_GET_OWNER_UID); err == nil {
			n.UID = int(uid)
		}
		// The owner of a user namespace is the one above it.
		n.Parent, err = relatedNamespace(fd, unix.NS_GET_USERNS, "NS_GET_USERNS", depth)
		n.Owner = n.Parent
		return n, err
	case PIDNamespace:
		if n.Parent, err = relatedNamespace(fd, unix.NS_GET_PARENT, "NS_GET_PARENT", depth); err != nil {
			return nil, err
		}
	case NetNamespace:
		if id, err := (systemNetConfig{}).NSID(descriptorFile(fd)); err == nil {
			n.NetID = id
		}
	}
	n.Owner, err = relatedNamespace(fd, unix.NS_GET_USERNS, "NS_GET_USERNS", depth)
	return n, err
}

// relatedNamespace describes the namespace that the ioctl call, with the name
// name, gives for that of fd. It returns nil when the kernel refuses to show
// it, as for one outside the user namespace of the process.
func relatedNamespace(fd int, call uint, name string, depth int) (*Namespace, error) {
	if depth == 0 {
		return nil, nil
	}
	to, err := unix.IoctlRetInt(fd, call)
	switch {
	case errors.Is(err, unix.ENOTTY):
		return nil, &NamespaceCallError{Name: name}
	case err != nil:
		return nil, nil
	}
	defer unix.Close(to)
	return describeNamespace(to, depth-1)
}

// descriptorFile is a descriptor with the method that NSID asks for.
type descriptorFile int

// Fd returns the descriptor.
func (f descriptorFile) Fd() uintptr {
	return uintptr(f)
}
