package applet

import "strings"

// Mounter mounts and unmounts file systems, for mount and umount.
//
// A path that a request holds is an absolute path of the system. The part
// resolves each path one time, and then works with the open file, so that
// another process cannot replace a part of the path between two calls (D56).
type Mounter interface {
	// Mount does what r asks. An error of a call of the system is a
	// [MountError].
	Mount(r MountRequest) error
	// Unmount unmounts the file system on target. It does not follow a
	// symbolic link at the end of target.
	Unmount(target string, how UnmountFlags) error
	// AttachLoop connects a file to a free loop device. The device goes
	// away with its last user, so the caller keeps the device open with the
	// result until the file system is mounted.
	AttachLoop(r LoopRequest) (Loop, error)
	// DetachLoop disconnects the file of the loop device at path.
	DetachLoop(path string) error
}

// MountOp is what a [MountRequest] does.
type MountOp int

// The values of MountOp.
const (
	// MountNew mounts a file system.
	MountNew MountOp = iota
	// MountBind shows the folder or the file Source at Target too.
	MountBind
	// MountMove moves the mount at Source to Target.
	MountMove
	// MountRemount changes the options of the file system at Target and
	// the attributes of the mount.
	MountRemount
	// MountAttrs changes only the attributes of the mount at Target.
	MountAttrs
	// MountNone changes nothing but the propagation.
	MountNone
)

// MountAttr is a set of attributes of one mount. A file system that is
// mounted in two places can have other attributes in each place.
type MountAttr uint

// The attributes of a mount.
const (
	AttrReadOnly MountAttr = 1 << iota
	AttrNoSUID
	AttrNoDev
	AttrNoExec
	AttrNoAtime
	AttrStrictAtime
	AttrRelAtime
	AttrNoDirAtime
	AttrNoSymFollow

	// AttrAtime holds the attributes that exclude each other.
	AttrAtime = AttrNoAtime | AttrStrictAtime | AttrRelAtime
)

// Propagation is how a mount shares the mounts below it with its copies.
type Propagation int

// The values of Propagation.
const (
	PropagationShared Propagation = iota
	PropagationSlave
	PropagationPrivate
	PropagationUnbindable
)

// PropagationChange is one change of the propagation of a mount.
type PropagationChange struct {
	To Propagation
	// Recursive changes the mounts below the mount too.
	Recursive bool
}

// PathLinks is what happens to the symbolic links of a path.
type PathLinks int

// The values of PathLinks.
const (
	// LinksRefused fails for a path with a symbolic link. A caller gives a
	// path without one, and a link in it is then new.
	LinksRefused PathLinks = iota
	// LinksAbove follows each link but the last element of the path.
	LinksAbove
	// LinksFollowed follows each link.
	LinksFollowed
)

// MountRequest is one change of the table of mounts.
type MountRequest struct {
	Op MountOp
	// Source is a device, a name, or the path of a folder or a file.
	Source string
	// Target is the path that the mount appears on.
	Target string
	// SourceLinks and TargetLinks say how the paths are read. SourceLinks
	// counts only for MountBind and MountMove.
	SourceLinks, TargetLinks PathLinks
	// Type is the type of the file system.
	Type string
	// Options holds the options of the file system, as "name" or
	// "name=value", in their order. The options ro, rw, sync, async,
	// dirsync, lazytime, nolazytime, mand and nomand are among them.
	Options []string
	// Set and Clear hold the attributes of the mount to change.
	Set, Clear MountAttr
	// SetAll and ClearAll hold those to change on the mounts below too.
	SetAll, ClearAll MountAttr
	// Recursive takes the mounts below Source along, for MountBind.
	Recursive bool
	// Beneath puts the mount below the mount that is on top at Target.
	Beneath bool
	// Exclusive fails when the kernel would use a file system again that
	// is mounted already.
	Exclusive bool
	// Propagation holds the changes to make after the mount, in order.
	Propagation []PropagationChange
}

// The steps of a mount, for the field Step of MountError.
const (
	// StepType asks the kernel for the type of the file system.
	StepType = "fsopen"
	// StepConfig gives the kernel the options and the source.
	StepConfig = "fsconfig"
	// StepSource opens the source of a bind mount or of a move.
	StepSource = "open_tree"
	// StepTarget opens the target.
	StepTarget = "open"
	// StepAttrs changes the attributes of the mount.
	StepAttrs = "mount_setattr"
	// StepAttach puts the mount at its place.
	StepAttach = "move_mount"
	// StepMount is the one call mount(2), or nmount(2) of FreeBSD.
	StepMount = "mount"
	// StepPropagation changes the propagation. The mount itself succeeded.
	StepPropagation = "propagation"
)

// MountError is the error of a mount.
type MountError struct {
	// Step is the step that failed.
	Step string
	// Err is the error of the call.
	Err error
	// Messages holds what the kernel said about the error. It names an
	// option, and never holds its value.
	Messages []string
}

// Error returns the step and the error.
func (e *MountError) Error() string {
	if len(e.Messages) > 0 {
		return e.Step + ": " + strings.Join(e.Messages, ", ")
	}
	return e.Step + ": " + e.Err.Error()
}

// Unwrap returns the error of the call.
func (e *MountError) Unwrap() error {
	return e.Err
}

// UnmountFlags says how to unmount.
type UnmountFlags uint

// The values of UnmountFlags.
const (
	// UnmountForce unmounts a file system whose server does not answer.
	UnmountForce UnmountFlags = 1 << iota
	// UnmountLazy takes the mount out of the tree at once, and lets the
	// kernel finish when nothing uses it.
	UnmountLazy
)

// LoopRequest asks for a loop device: a block device whose content is a file.
type LoopRequest struct {
	// File is the path of the file, without a symbolic link.
	File string
	// Device is the path of the device to use, or empty for a free one.
	Device string
	// Offset is where the content starts in the file, and SizeLimit is its
	// size, or 0 for all of it.
	Offset, SizeLimit uint64
	// ReadOnly opens the file only to read it.
	ReadOnly bool
}

// Loop is a loop device that the process holds open.
type Loop struct {
	// Path is the path of the device.
	Path string
	// ReadOnly is true when the device cannot be written.
	ReadOnly bool
	// Close lets the device go.
	Close func() error
}
