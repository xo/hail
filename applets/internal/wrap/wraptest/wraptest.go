// Package wraptest runs the cases of a wrapper in memory, as a user that is
// not root runs them under the reference.
package wraptest

import (
	"context"
	"errors"
	"io/fs"
	"runtime"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
)

// User is a runner that runs its programs in memory, as Programs does, and
// refuses the settings that the kernel refuses to a user that is not root:
// a lower niceness, a root directory, a real-time policy, the real-time
// class of I/O, another user or group, and the privileges of setpriv
// that need root. An affinity without a
// processor of the host fails as the kernel fails it. Pid is the process ID in the
// error of a setting.
type User struct {
	Programs applettest.Programs
	Pid      int
}

// Run runs the program argv[0].
func (u User) Run(ctx context.Context, inv *applet.Invocation, argv []string) (applet.Result, error) {
	return u.RunAttr(ctx, inv, argv, applet.ProcAttr{})
}

// RunAttr runs the program argv[0] in memory, unless a setting of attr
// fails.
func (u User) RunAttr(ctx context.Context, inv *applet.Invocation, argv []string, attr applet.ProcAttr) (applet.Result, error) {
	if s, err := refuse(inv, &attr.Settings); err != nil {
		return applet.Result{}, &proc.AttrError{Setting: s, Pid: u.Pid, Err: err}
	}
	if ns := attr.Namespaces; ns != nil {
		if err := refuseNS(ns); err != nil {
			return applet.Result{}, err
		}
	}
	if attr.Ctty && !inv.IsTerminal(0) {
		return applet.Result{}, &proc.AttrError{Setting: proc.SettingCtty, Pid: u.Pid, Err: syscall.ENOTTY}
	}
	return u.Programs.RunAttr(ctx, inv, argv, attr)
}

// refuse returns the first setting of s that the kernel refuses to a user
// that is not root, and its error. A root directory that is missing or is
// not a directory fails as chroot(2) fails it, before the permission.
func refuse(inv *applet.Invocation, s *proc.Settings) (proc.Setting, error) {
	if s.Nice < 0 {
		return proc.SettingNice, syscall.EACCES
	}
	if s.SetIOPrio {
		switch class := s.IOPrio >> 13; {
		case class == 1:
			return proc.SettingIOPrio, syscall.EPERM
		case class > 3:
			return proc.SettingIOPrio, syscall.EINVAL
		}
	}
	if p := s.Sched; p != nil {
		switch p.Policy {
		case 1, 2:
			return proc.SettingSched, syscall.EPERM
		case 6:
			if p.Runtime < 1024 || p.Deadline == 0 || p.Runtime > p.Deadline || p.Period != 0 && p.Deadline > p.Period {
				return proc.SettingSched, syscall.EINVAL
			}
			return proc.SettingSched, syscall.EPERM
		}
	}
	if s.CPUs != nil {
		none := true
		for cpu := range runtime.NumCPU() {
			if cpu/64 < len(s.CPUs) && s.CPUs[cpu/64]&(1<<(cpu%64)) != 0 {
				none = false
			}
		}
		if none {
			return proc.SettingCPUs, syscall.EINVAL
		}
	}
	if s.Root != "" {
		fi, err := inv.Stat(s.Root)
		switch {
		case err != nil:
			var pe *fs.PathError
			if errors.As(err, &pe) {
				err = pe.Err
			}
			return proc.SettingRoot, err
		case !fi.IsDir():
			return proc.SettingRoot, syscall.ENOTDIR
		}
		return proc.SettingRoot, syscall.EPERM
	}
	switch {
	case s.SetGroups:
		return proc.SettingGroups, syscall.EPERM
	case s.SetGID:
		return proc.SettingGID, syscall.EPERM
	case s.SetUID:
		return proc.SettingUID, syscall.EPERM
	}
	if s.Privs != nil {
		return refusePrivs(inv, s.Privs)
	}
	return "", nil
}

// refusePrivs returns the first privilege of p that the kernel refuses to
// a user that is not root, and its error, in the order in which the
// process sets them. A user that is not root cannot take another ID, set
// the groups, the secure bits or the bounding set, or add to the
// inheritable set a capability that it does not hold. SELinux and
// AppArmor are off, and the kernel takes no label.
func refusePrivs(inv *applet.Invocation, p *proc.Privs) (proc.Setting, error) {
	switch {
	case p.LSM == "apparmor":
		return proc.SettingAppArmor, syscall.EINVAL
	case p.Label != "":
		return proc.SettingLabel, syscall.EINVAL
	case p.SetRESUID && (p.RUID != -1 || p.EUID != -1):
		return proc.SettingRESUID, syscall.EPERM
	case p.SetRESGID && (p.RGID != -1 || p.EGID != -1):
		return proc.SettingRESGID, syscall.EPERM
	case p.SetGroups:
		return proc.SettingGroups, syscall.EPERM
	case p.SetSecurebits:
		return proc.SettingSecurebits, syscall.EPERM
	case p.SetBounding:
		return proc.SettingBounding, syscall.EPERM
	}
	if p.SetInheritable {
		var cur applet.Privs
		if inv.Host.Privs != nil {
			cur, _ = inv.Host.Privs.Privs()
		}
		if p.Inheritable&^(cur.Inheritable|cur.Permitted) != 0 {
			return proc.SettingInheritable, syscall.EPERM
		}
	}
	if p.SetPtracer && p.Ptracer > 0 {
		if inv.Host.Procs == nil {
			return proc.SettingPtracer, syscall.EINVAL
		}
		if _, err := inv.Host.Procs.ReadFile(p.Ptracer, "stat"); err != nil {
			return proc.SettingPtracer, syscall.EINVAL
		}
	}
	return "", nil
}

// cloneNewUser is the flag of clone(2) for a new user namespace.
const cloneNewUser = 0x10000000

// cloneNewPID is the flag CLONE_NEWPID of clone(2).
const cloneNewPID = 0x20000000

// refuseNS returns the error of the first step of the namespaces ns that
// the kernel refuses to a user that is not root. Without a new user
// namespace, the user cannot take another namespace or another root.
// Inside one, the user cannot call setgroups(2) after a map of the groups
// that denies it, and cannot take an ID that the maps lack.
func refuseNS(ns *proc.Namespaces) error {
	user := ns.Clone&cloneNewUser != 0
	switch {
	case !user && ns.Clone|ns.Unshare != 0:
		return &proc.NSError{Step: proc.NSUnshare, Err: syscall.EPERM}
	case !user && ns.Root != "":
		return &proc.NSError{Step: proc.NSRoot, Err: syscall.EPERM}
	case ns.MountProc != "" && ns.Clone&cloneNewPID == 0:
		// Only the first process of a new PID namespace that the user
		// namespace owns can mount proc.
		return &proc.NSError{Step: proc.NSProcMount, Err: syscall.EPERM}
	case ns.SetGID && (!ns.Setgroups || len(ns.GIDMap) == 0):
		return &proc.NSError{Step: proc.NSGroups, Err: syscall.EPERM}
	case ns.SetGID && !holds(ns.GIDMap, ns.GID):
		return &proc.NSError{Step: proc.NSGID, Err: syscall.EINVAL}
	case ns.SetUID && !holds(ns.UIDMap, ns.UID):
		return &proc.NSError{Step: proc.NSUID, Err: syscall.EINVAL}
	}
	return nil
}

// holds reports whether the map m holds the ID inner.
func holds(m []proc.IDMap, inner int) bool {
	for _, r := range m {
		if inner >= r.Inner && inner < r.Inner+r.Count {
			return true
		}
	}
	return false
}
