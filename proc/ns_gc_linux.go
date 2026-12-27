//go:build !tinygo && linux

package proc

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// overflowID is the ID that a user namespace shows for an ID that it does
// not map.
const overflowID = 65534

// setNamespaces gives the namespaces ns of a child to os/exec.
func setNamespaces(sys *syscall.SysProcAttr, ns *Namespaces) error {
	if ns.SetGID && len(ns.GIDMap) > 0 && !ns.Setgroups {
		// The kernel refuses setgroups(2) after the map denies it.
		// os/exec leaves the call out instead of failing.
		return &NSError{Step: NSGroups, Err: syscall.EPERM}
	}
	sys.Cloneflags = ns.Clone
	sys.Unshareflags = ns.Unshare
	if ns.Propagation == msRec|msPrivate && ns.Clone&cloneNewNS != 0 {
		// os/exec makes the mounts of a namespace private after unshare(2) only,
		// and not after clone(2).
		sys.Cloneflags &^= cloneNewNS
		sys.Unshareflags |= cloneNewNS
	}
	for _, m := range ns.UIDMap {
		sys.UidMappings = append(sys.UidMappings, syscall.SysProcIDMap{ContainerID: m.Inner, HostID: m.Outer, Size: m.Count})
	}
	for _, m := range ns.GIDMap {
		sys.GidMappings = append(sys.GidMappings, syscall.SysProcIDMap{ContainerID: m.Inner, HostID: m.Outer, Size: m.Count})
	}
	sys.GidMappingsEnableSetgroups = ns.Setgroups
	sys.Chroot = ns.Root
	if ns.SetUID || ns.SetGID {
		// os/exec sets both IDs. The one that ns keeps is the ID that
		// the maps give the ID of hail.
		uid, gid := ns.UID, ns.GID
		if !ns.SetUID {
			uid = innerOrOverflow(ns.UIDMap, os.Geteuid())
		}
		if !ns.SetGID {
			gid = innerOrOverflow(ns.GIDMap, os.Getegid())
		}
		sys.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), NoSetGroups: !ns.SetGID}
	}
	if ns.KeepCaps {
		for c := 0; c <= lastCap(); c++ {
			sys.AmbientCaps = append(sys.AmbientCaps, uintptr(c))
		}
	}
	sys.Pdeathsig = syscall.Signal(ns.Pdeathsig)
	return nil
}

// innerOrOverflow returns the ID inside the namespace of the ID outer, or
// the overflow ID.
func innerOrOverflow(m []IDMap, outer int) int {
	if id := innerID(m, outer); id >= 0 {
		return id
	}
	return overflowID
}

// nsError gives the error of a child of namespaces. os/exec tells no step
// of the child, so an errno other than that of execve is an [NSError] of
// an unknown step.
func nsError(ns *Namespaces, err error) error {
	if ns == nil || err == nil {
		return err
	}
	var pe *fs.PathError
	var errno syscall.Errno
	if !errors.As(err, &pe) || !errors.As(err, &errno) {
		return err
	}
	switch errno {
	case syscall.ENOENT, syscall.EACCES, syscall.ENOEXEC, syscall.ENOTDIR, syscall.E2BIG, syscall.ETXTBSY:
		return err
	}
	return &NSError{Step: NSUnknown, Err: errno}
}
