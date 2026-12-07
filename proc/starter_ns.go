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

// nsStarter reports whether the child of ns starts through the starter.
// Only a build by Go on Linux needs it, for MountProc or for a propagation
// other than private.
func nsStarter(ns *Namespaces) bool {
	if ns == nil || runtime.Compiler == "tinygo" || runtime.GOOS != "linux" {
		return false
	}
	return ns.MountProc != "" || ns.Propagation != 0 && ns.Propagation != msRec|msPrivate
}

// nsArgs returns the arguments of a starter for the steps of ns that the
// starter takes on.
func nsArgs(ns *Namespaces) []string {
	prop := ns.Propagation
	if prop == 0 && ns.Unshare&cloneNewNS != 0 {
		prop = msRec | msPrivate
	}
	args := []string{"nsprop=" + strconv.FormatUint(uint64(prop), 10)}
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

// The flags CLONE_NEWNS and CLONE_NEWPID of clone(2).
const (
	cloneNewNS  = 0x20000
	cloneNewPID = 0x20000000
)

// starterNamespaces returns the namespaces that the starter itself starts
// in. The starter takes the other steps of ns. A new mount namespace moves
// from Unshare to Clone, which leaves the propagation to the starter.
func starterNamespaces(ns *Namespaces) *Namespaces {
	sn := *ns
	sn.Root, sn.Dir, sn.MountProc, sn.Propagation = "", "", "", 0
	sn.SetGID, sn.SetUID = false, false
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
	default:
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return fmt.Errorf("starter: bad %s %q", key, value)
		}
		switch key {
		case "nsprop":
			st.ns.Propagation = uintptr(n)
		case "nsgid":
			st.ns.SetGID, st.ns.GID = true, int(n)
		case "nsuid":
			st.ns.SetUID, st.ns.UID = true, int(n)
		}
	}
	return nil
}
