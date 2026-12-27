package proc

// A build by Go starts a child with namespaces through os/exec, which
// cannot mount proc or give the mounts a propagation other than private
// between the fork and execve. Such a child starts through the starter:
// os/exec gives the starter the namespaces, and the starter takes the
// other steps and then runs the child.

import (
	"fmt"
	"runtime"
	"strconv"
)

// The codes of the steps of the namespaces that a starter writes to its
// pipe of errors. Each is a small letter that no other step uses.
var nsCodes = map[byte]NSStep{
	'm': NSMount,
	'r': NSRoot,
	'd': NSDir,
	'q': NSProcPropagation,
	'p': NSProcMount,
	'g': NSGroups,
	'i': NSGID,
	'j': NSUID,
	'n': NSUnshare,
	't': NSTime,
	'k': NSCaps,
	'x': NSPdeathsig,
	'a': NSEnter,
	'f': NSFork,
	'h': NSCgroup,
	'o': NSDirPath,
	'v': NSRootDir,
	'y': NSWorkDir,
	'b': NSOwner,
}

// nsCode returns the code of the step s.
func nsCode(s NSStep) byte {
	for c, t := range nsCodes {
		if t == s {
			return c
		}
	}
	return starterExec
}

// nsStarter reports whether the child of attr starts through the starter
// for its namespaces. Only a build by Go on Linux needs it, for MountProc,
// for a propagation other than private, for the offsets of the clocks, and
// for maps that os/exec cannot write.
func nsStarter(attr *Attr) bool {
	ns := attr.Namespaces
	if ns == nil || runtime.Compiler == "tinygo" || runtime.GOOS != "linux" {
		return false
	}
	if ns.Enter != nil {
		// Without a starter, the process makes the child itself.
		return attr.Starter != ""
	}
	return ns.MountProc != "" || ns.Propagation != 0 && ns.Propagation != msRec|msPrivate ||
		len(ns.TimeOffsets) > 0 || ns.Outer != nil && (attr.Starter != "" || ns.Outer.needsWait(ns))
}

// lateUnshare returns the flags of ns.Unshare that the starter takes on
// the thread that calls execve. A process of Go cannot start a thread
// after unshare(CLONE_NEWPID), or after unshare(CLONE_NEWTIME). In the
// starter this holds for one thread only, which is locked, and the runtime
// starts no thread from a locked one. The offsets of a time namespace must
// be there before a process enters it, and execve enters it.
func lateUnshare(ns *Namespaces) uintptr {
	late := ns.Unshare & cloneNewPID
	if len(ns.TimeOffsets) > 0 {
		late |= ns.Unshare & cloneNewTime
	}
	return late
}

// nsArgs returns the arguments of a starter for the steps of ns that the
// starter takes on.
func nsArgs(ns *Namespaces) []string {
	prop := ns.Propagation
	if prop == 0 && ns.Unshare&cloneNewNS != 0 {
		prop = msRec | msPrivate
	}
	args := []string{"nsprop=" + strconv.FormatUint(uint64(prop), 10)}
	if late := lateUnshare(ns); late != 0 {
		args = append(args, "nsunshare="+strconv.FormatUint(uint64(late), 10))
	}
	for _, o := range ns.TimeOffsets {
		args = append(args, "nstime="+o.text())
	}
	if ns.Clone&cloneNewUser != 0 {
		args = append(args, "nsdrop=1")
	}
	if ns.KeepCaps {
		args = append(args, "nscaps=1")
	}
	if ns.Pdeathsig != 0 {
		args = append(args, "nsdeath="+strconv.Itoa(ns.Pdeathsig))
	}
	if ns.Root != "" {
		args = append(args, "nsroot="+ns.Root, "nsdir="+ns.Dir)
	}
	if ns.MountProc != "" {
		args = append(args, "nsproc="+ns.MountProc)
	}
	if ns.SetGID {
		args = append(args, "nsgid="+strconv.Itoa(ns.GID))
	}
	if ns.SetUID {
		args = append(args, "nsuid="+strconv.Itoa(ns.UID))
	}
	return args
}

// The flags of clone(2) that the starter needs by name.
const (
	cloneNewTime = 0x80
	cloneNewNS   = 0x20000
	cloneNewUser = 0x10000000
	cloneNewPID  = 0x20000000
)

// starterNamespaces returns the namespaces that the starter itself starts
// in. The starter takes the other steps of ns. A new mount namespace moves
// from Unshare to Clone, which leaves the propagation to the starter.
//
// A process loses its capabilities in a new user namespace at execve,
// unless its user ID maps to root. So the starter gets each of them as an
// ambient capability, with KeepCaps, and takes them back after its steps.
func starterNamespaces(ns *Namespaces) *Namespaces {
	sn := *ns
	sn.Root, sn.Dir, sn.MountProc, sn.Propagation = "", "", "", 0
	sn.SetGID, sn.SetUID = false, false
	sn.KeepCaps, sn.Pdeathsig, sn.TimeOffsets = ns.Clone&cloneNewUser != 0, 0, nil
	sn.Unshare &^= lateUnshare(ns)
	if sn.Outer != nil {
		sn.UIDMap, sn.GIDMap, sn.Outer = nil, nil, nil
	}
	if sn.Unshare&cloneNewNS != 0 {
		sn.Unshare &^= cloneNewNS
		sn.Clone |= cloneNewNS
	}
	return &sn
}

// parseNS reads an argument of the namespaces of a starter.
func (st *starter) parseNS(key, value string) error {
	switch key {
	case "nsroot":
		st.ns.Root = value
	case "nsdir":
		st.ns.Dir = value
	case "nsproc":
		st.ns.MountProc = value
	case "nstime":
		o, err := parseTimeOffset(value)
		if err != nil {
			return err
		}
		st.ns.TimeOffsets = append(st.ns.TimeOffsets, o)
	default:
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return fmt.Errorf("starter: bad %s %q", key, value)
		}
		switch key {
		case "nsprop":
			st.ns.Propagation = uintptr(n)
		case "nsunshare":
			st.ns.Unshare = uintptr(n)
		case "nsdrop":
			st.nsDrop = n != 0
		case "nscaps":
			st.ns.KeepCaps = n != 0
		case "nsdeath":
			st.ns.Pdeathsig = int(n)
		case "nsgid":
			st.ns.SetGID, st.ns.GID = true, int(n)
		case "nsuid":
			st.ns.SetUID, st.ns.UID = true, int(n)
		}
	}
	return nil
}
