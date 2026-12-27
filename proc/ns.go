package proc

// This file holds what unshare gives a child (D57): new namespaces, the
// maps of the IDs of a new user namespace, and what the child sets inside
// them before execve.

import "errors"

// Namespaces holds the namespaces that a child starts in, and what it sets
// inside them before it calls execve. They are features of Linux. Elsewhere
// [Start] fails with an error that wraps [errors.ErrUnsupported]. Linux
// refuses a new user namespace to a process with more than one thread, so
// the child takes the namespaces between the fork and execve, and no
// starter is involved. A child with Namespaces and a setting that needs
// the starter starts the starter in the namespaces.
type Namespaces struct {
	// Clone holds the flags CLONE_NEW* that the child is made with. With
	// CLONE_NEWPID, the child is the first process of the new PID
	// namespace.
	Clone uintptr
	// Unshare holds the flags CLONE_NEW* that the child takes after the
	// maps, as unshare(2) takes them. With CLONE_NEWPID, the children of
	// the program are in the new PID namespace, and the program is not.
	// With CLONE_NEWNS, every mount becomes private.
	Unshare uintptr
	// UIDMap and GIDMap are the maps of the IDs of a new user namespace of
	// Clone. Setgroups lets the child call setgroups(2) in it. Without it,
	// the child cannot, which a GIDMap of a user that is not root needs.
	UIDMap, GIDMap []IDMap
	Setgroups      bool
	// Root is the root directory of the child, as a path of the operating
	// system, after the namespaces. Dir is then the directory of the
	// child inside the new root, "/" when it is empty, in place of
	// [Attr.Dir].
	Root, Dir string
	// SetGID drops the supplementary groups and sets the group ID GID.
	// SetUID sets the user ID UID. Both are IDs inside the namespaces.
	SetGID, SetUID bool
	GID, UID       int
	// KeepCaps makes each permitted capability of the child ambient, so
	// that the program keeps it.
	KeepCaps bool
	// Pdeathsig is the signal that the child gets when the thread of hail
	// that started it ends, or 0.
	Pdeathsig int
	// Propagation is the propagation that the child gives every mount of
	// its new mount namespace, as mount(2) takes it, such as
	// MS_REC|MS_SLAVE. Zero makes the mounts of Unshare private, and
	// leaves those of Clone as they are.
	Propagation uintptr
	// MountProc is an absolute path where the child mounts a new proc
	// file system, after Root, as unshare --mount-proc does. A path
	// inside Root is a path inside the new root.
	MountProc string
	// Outer is not nil when the child waits in its new user namespace
	// until hail wrote the maps from outside (ns_maps.go).
	Outer *OuterMaps
	// TimeOffsets holds the offsets of the clocks of a new time namespace
	// of Unshare.
	TimeOffsets []TimeOffset
	// Enter is not nil when the child enters namespaces that exist
	// (ns_enter.go).
	Enter *Enter
}

// The flags of mount(2) for a propagation.
const (
	msRec     = 0x4000
	msPrivate = 0x40000
)

// IDMap maps Count IDs from Outer, outside a user namespace, to Inner,
// inside it, as uid_map holds them.
type IDMap struct {
	Inner, Outer, Count int
}

// NSStep names the step of a child of [Namespaces] that failed, in an
// [NSError].
type NSStep string

// The steps of a child of Namespaces.
const (
	NSUnshare   NSStep = "unshare"
	NSMaps      NSStep = "maps"
	NSMount     NSStep = "mount"
	NSRoot      NSStep = "root"
	NSDir       NSStep = "dir"
	NSGroups    NSStep = "groups"
	NSGID       NSStep = "gid"
	NSUID       NSStep = "uid"
	NSCaps      NSStep = "caps"
	NSPdeathsig NSStep = "pdeathsig"
	// NSProcMount is the mount of MountProc, and NSProcPropagation the
	// change of its propagation to private before it.
	NSProcMount       NSStep = "proc"
	NSProcPropagation NSStep = "proc propagation"
	// NSTime is the write of TimeOffsets.
	NSTime NSStep = "time"
	// NSUnknown is a step that the build cannot tell. Under Go, os/exec
	// gives the errno of the child and not its step.
	NSUnknown NSStep = ""
)

// NSError is the error of a step of a child of Namespaces. No program
// ran.
type NSError struct {
	Step NSStep
	Err  error
	// Space is the index in Spaces of [Enter] for the step NSEnter.
	Space int
}

func (e *NSError) Error() string {
	if e.Step == NSUnknown {
		return "namespaces: " + e.Err.Error()
	}
	return "namespaces: " + string(e.Step) + ": " + e.Err.Error()
}

func (e *NSError) Unwrap() error {
	return e.Err
}

// errNoNamespaces is the error of Namespaces on a platform without them.
var errNoNamespaces = &NSError{Step: NSUnshare, Err: errors.ErrUnsupported}

// innerID returns the ID inside the namespace that the map m gives the ID
// outer, or -1.
func innerID(m []IDMap, outer int) int {
	for _, r := range m {
		if outer >= r.Outer && outer < r.Outer+r.Count {
			return r.Inner + outer - r.Outer
		}
	}
	return -1
}

// childDir returns the working directory of the child of attr: the
// directory of its namespaces inside a new root, or attr.Dir.
func childDir(attr *Attr) string {
	ns := attr.Namespaces
	if ns == nil || ns.Root == "" {
		return attr.Dir
	}
	if ns.Dir == "" {
		return "/"
	}
	return ns.Dir
}
