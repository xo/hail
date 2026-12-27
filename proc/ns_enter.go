package proc

// This file holds what nsenter gives a child (D127): the namespaces of another
// process.
//
// Linux lets a process enter a user namespace or a time namespace with setns(2)
// only when the process has one thread. A process of Go always has more, and
// os/exec has no setns. So the child is made with a raw clone, and enters the
// namespaces between the clone and execve, as in a build by TinyGo
// (spawn_linux.go).
//
// The shell itself never makes such a clone under Go. It starts the starter, a
// new copy of hail that does nothing else, and the starter makes the clone. The
// child is then a child of hail and not of the starter (CLONE_PARENT), so that
// hail waits for it as for any other child. For namespaces that one thread can
// enter, the starter enters them itself, and no clone is needed. A standalone
// binary has no starter, and makes the clone in its own process.

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Enter holds the namespaces of another process that a child enters, and what the
// child does inside them, in this order: it enters Spaces, joins Cgroup, takes
// its root and its directory, and starts a copy of itself for Fork. The child
// then takes the IDs of [Namespaces], and keeps the capabilities for KeepCaps when
// its user is not 0. The user 0 gets them from execve.
//
// With Enter, Start finds the program in the namespaces, in the PATH of Env, as
// execvp of glibc does. The other fields of Namespaces that make or change a
// namespace must be empty, and the child cannot start a group or a session.
type Enter struct {
	// Spaces holds the namespaces. The child tries each one without its
	// user namespace first, because it can lose the right to enter the
	// others with its user namespace. It then enters those that are left, in
	// their order, because it can also get that right from its user namespace.
	Spaces []EnterSpace
	// EarlyGroups drops the supplementary groups before Spaces when the
	// kernel allows it, and else with SetGID after them.
	EarlyGroups bool
	// LooseGroups goes on when the kernel refuses to drop the groups for
	// SetGID.
	LooseGroups bool
	// Cgroup is a file cgroup.procs, open to write, or nil. The child
	// writes itself into it.
	Cgroup *os.File
	// Root and Dir are open directories, or nil. With OpenDir, the child opens
	// DirPath in the namespaces, before it changes its root, and takes it for
	// Dir.
	Root, Dir *os.File
	OpenDir   bool
	DirPath   string
	// Owner is an open file, or nil. With OwnerUID or OwnerGID, the child
	// takes its owner or its group for UID or GID of [Namespaces]. It reads
	// them in the namespaces, because a user namespace maps them.
	Owner              *os.File
	OwnerUID, OwnerGID bool
	// Fork makes the program a new process, which is in the PID namespace of
	// Spaces. Without it, only the children of the program are.
	Fork bool
}

// EnterSpace is a file that setns(2) takes: a file of a namespace, or a
// descriptor of a process.
type EnterSpace struct {
	File *os.File
	// Flags holds the flags CLONE_NEW* of the namespaces to enter.
	Flags uintptr
}

// The steps of a child of Enter.
const (
	// NSEnter is setns(2). Space of the [NSError] tells the namespace.
	NSEnter NSStep = "enter"
	// NSCgroup is the write to Cgroup.
	NSCgroup NSStep = "cgroup"
	// NSDirPath opens DirPath.
	NSDirPath NSStep = "directory path"
	// NSRootDir and NSWorkDir change the directory to Root and to Dir.
	NSRootDir NSStep = "root directory"
	NSWorkDir NSStep = "working directory"
	// NSOwner reads the owner of Owner.
	NSOwner NSStep = "owner"
	// NSFork is the clone.
	NSFork NSStep = "fork"
)

// The codes of the process IDs that a starter and its child write to the pipe
// of errors. starterChild is the child of the starter, and starterFork the
// process that the child starts for Fork.
const (
	starterChild = '1'
	starterFork  = '2'
)

// spaceShift is the place of Space in the number that goes with a step on the
// pipe of errors. An errno is below it.
const spaceShift = 16

// maxSpaces is the most namespaces that a child enters.
const maxSpaces = 64

// checkEnter refuses what a child of Enter cannot have.
func checkEnter(attr *Attr) error {
	ns := attr.Namespaces
	if ns == nil || ns.Enter == nil {
		return nil
	}
	if attr.Setsid || attr.Setpgid {
		return errors.New("a child that enters namespaces cannot start a group or a session")
	}
	if ns.Clone|ns.Unshare|ns.Propagation != 0 || ns.Root != "" || ns.MountProc != "" || ns.Outer != nil ||
		len(ns.UIDMap)+len(ns.GIDMap)+len(ns.TimeOffsets) > 0 {
		return errors.New("a child cannot make namespaces and enter others")
	}
	if len(ns.Enter.Spaces) > maxSpaces {
		return errors.New("a child cannot enter so many namespaces")
	}
	return nil
}

// alone reports whether only a process with one thread can do what e asks.
func (e *Enter) alone() bool {
	for _, s := range e.Spaces {
		if s.Flags&(cloneNewUser|cloneNewTime) != 0 {
			return true
		}
	}
	return e.Fork
}

// enterArgs returns the arguments of a starter for ns.Enter, and the files that
// follow those of the child, in the order of the arguments.
func enterArgs(ns *Namespaces) (args []string, files []*os.File) {
	e := ns.Enter
	args = append(args, "nsenter=1")
	for _, s := range e.Spaces {
		args = append(args, "nsspace="+strconv.FormatUint(uint64(s.Flags), 10))
		files = append(files, s.File)
	}
	for _, f := range []struct {
		name string
		file *os.File
	}{{"cgroup", e.Cgroup}, {"root", e.Root}, {"dir", e.Dir}, {"owner", e.Owner}} {
		if f.file != nil {
			args = append(args, "nsfile="+f.name)
			files = append(files, f.file)
		}
	}
	for _, o := range []struct {
		name string
		on   bool
	}{{"groups", e.EarlyGroups}, {"loosegroups", e.LooseGroups}, {"fork", e.Fork}, {"caps", ns.KeepCaps}, {"owneruid", e.OwnerUID}, {"ownergid", e.OwnerGID}} {
		if o.on {
			args = append(args, "nsopt="+o.name)
		}
	}
	if e.OpenDir {
		args = append(args, "nsdirpath="+e.DirPath)
	}
	if ns.SetGID {
		args = append(args, "nsgid="+strconv.Itoa(ns.GID))
	}
	if ns.SetUID {
		args = append(args, "nsuid="+strconv.Itoa(ns.UID))
	}
	return args, files
}

// parseEnter reads an argument of enterArgs. It returns false when key is
// another argument. The files that it names come later (openEnter).
func (st *starter) parseEnter(key, value string) (bool, error) {
	if !strings.HasPrefix(key, "ns") {
		return false, nil
	}
	if key == "nsenter" {
		st.ns.Enter = &Enter{}
		return true, nil
	}
	e := st.ns.Enter
	if e == nil {
		return false, nil
	}
	bad := fmt.Errorf("starter: bad %s %q", key, value)
	switch key {
	case "nsspace":
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil || len(e.Spaces) == maxSpaces {
			return true, bad
		}
		e.Spaces = append(e.Spaces, EnterSpace{Flags: uintptr(n)})
	case "nsfile":
		st.enterFiles = append(st.enterFiles, value)
	case "nsdirpath":
		e.OpenDir, e.DirPath = true, value
	case "nsopt":
		switch value {
		case "groups":
			e.EarlyGroups = true
		case "loosegroups":
			e.LooseGroups = true
		case "fork":
			e.Fork = true
		case "caps":
			st.ns.KeepCaps = true
		case "owneruid":
			e.OwnerUID = true
		case "ownergid":
			e.OwnerGID = true
		default:
			return true, bad
		}
	default:
		return false, nil
	}
	return true, nil
}
