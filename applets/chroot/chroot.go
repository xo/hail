// Package chroot is the applet chroot, which follows chroot of GNU
// coreutils (D47, D51). It runs a program with another root directory,
// and with the groups and the IDs of --groups and --userspec. Without a
// program it runs "$SHELL -i", or "/bin/sh -i". In a whole process, the
// program replaces the process, as D57 says.
//
// GNU looks up the names of --userspec and --groups after it changes the
// root. The applet looks them up before, in the database of the old root,
// so that the runner gets every attribute at once.
package chroot

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/chown"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Chroot is the applet chroot.
var Chroot = &applet.Command{Name: "chroot", Run: run}

// statusFail is the status of chroot when it fails itself.
const statusFail = 125

// run runs chroot.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	// unset is a value that no argument can hold, which tells whether
	// --groups was given.
	const unset = "\x00"
	groups, userspec, skipChdir := unset, "", false
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with another root directory",
		Operands:      "NEWROOT [COMMAND [ARG]...]",
		Status:        statusFail,
		StopAtOperand: true,
		Flags: ox.Flags().
			String("groups", "give the program the supplementary groups G_LIST, as g1,g2,...", ox.Spec("G_LIST"), ox.Bind(&groups)).
			String("userspec", "give the program the user and group USER:GROUP, as names or numbers", ox.Spec("USER:GROUP"), ox.Bind(&userspec)).
			Bool("skip-chdir", "do not change the directory to the new root", ox.Bind(&skipChdir)),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(statusFail, "missing operand")
	}
	root := operands[0]
	if skipChdir && !isRoot(inv, root) {
		return inv.Usage(statusFail, "option --skip-chdir only permitted if NEWROOT is old %s", inv.Quote("/"))
	}
	groupsGiven := groups != unset
	if root == "" {
		// The runner takes an empty root as no root.
		inv.Errorf("cannot change root directory to %s: %s", inv.QuoteAlways(root), applet.ErrorText(syscall.ENOENT))
		return applet.Exit(statusFail)
	}
	argv := operands[1:]
	if len(argv) == 0 {
		shell, ok := inv.Env.Lookup("SHELL")
		if !ok || shell == "" {
			shell = "/bin/sh"
		}
		argv = []string{shell, "-i"}
	}
	attr := applet.ProcAttr{Replace: true}
	s := &attr.Settings
	s.Root, s.KeepDir = root, skipChdir
	if userspec != "" {
		o, _, err := chown.ParseOwner(inv.Host.Users, userspec)
		if err != nil {
			inv.Errorf("%s: %s", err, inv.Quote(userspec))
			return applet.Exit(statusFail)
		}
		if o.UID >= 0 {
			s.SetUID, s.UID = true, o.UID
		}
		if o.GID < 0 && o.UID >= 0 {
			// A user alone takes the login group of the user.
			if u, err := inv.Host.Users.LookupUser("", o.UID, true); err == nil {
				o.GID = u.GID
			} else {
				inv.Errorf("no group specified for unknown uid: %d", o.UID)
				return applet.Exit(statusFail)
			}
		}
		if o.GID >= 0 {
			s.SetGID, s.GID = true, o.GID
		}
		if !groupsGiven && s.SetUID {
			if gs, ok := userGroups(inv, o.UID, o.GID); ok {
				s.SetGroups, s.Groups = true, gs
			}
		}
	}
	if groupsGiven {
		gs, ok := groupList(inv, groups)
		if !ok {
			return applet.Exit(statusFail)
		}
		s.SetGroups, s.Groups = true, gs
	}
	res, err := wrap.Run(ctx, inv, argv, attr)
	if err == nil {
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		switch ae.Setting {
		case proc.SettingRoot:
			inv.Errorf("cannot change root directory to %s: %s", inv.QuoteAlways(root), applet.ErrorText(ae.Err))
		case proc.SettingChdir:
			inv.Errorf("cannot chdir to root directory: %s", applet.ErrorText(ae.Err))
		case proc.SettingGroups:
			inv.Errorf("failed to set supplemental groups: %s", applet.ErrorText(ae.Err))
		case proc.SettingGID:
			inv.Errorf("failed to set group-ID: %s", applet.ErrorText(ae.Err))
		default:
			inv.Errorf("failed to set user-ID: %s", applet.ErrorText(ae.Err))
		}
		return applet.Exit(statusFail)
	}
	inv.Errorf("failed to run command %s: %s", inv.Quote(argv[0]), applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// isRoot reports whether the folder dir is the root of the file system:
// its path is "/", or it is the same file as "/".
func isRoot(inv *applet.Invocation, dir string) bool {
	if path.Clean(inv.Abs(dir)) == "/" {
		return true
	}
	a, err1 := inv.Stat(dir)
	b, err2 := inv.Stat("/")
	return err1 == nil && err2 == nil && vfs.SameFile(a, b)
}

// userGroups returns the groups of the user uid with the group gid, as
// initgroups gives them, when the database knows the user.
func userGroups(inv *applet.Invocation, uid, gid int) ([]int, bool) {
	users := inv.Host.Users
	if users == nil {
		return nil, false
	}
	u, err := users.LookupUser("", uid, true)
	if err != nil {
		return nil, false
	}
	gs := []int{gid}
	if gl, ok := users.(applet.GroupLister); ok {
		list, err := gl.UserGroups(u.Name, gid)
		if err != nil {
			return nil, false
		}
		for _, g := range list {
			gs = append(gs, g.GID)
		}
	}
	return gs, true
}

// groupList reads the list of groups of --groups: names or numbers with
// commas between them. It writes the error of a group that it does not
// know.
func groupList(inv *applet.Invocation, list string) ([]int, bool) {
	gs := []int{}
	for _, name := range strings.Split(list, ",") {
		if name == "" {
			continue
		}
		if inv.Host.Users != nil && !strings.HasPrefix(name, "+") {
			if g, err := inv.Host.Users.LookupGroup(name, 0, false); err == nil {
				gs = append(gs, g.GID)
				continue
			}
		}
		n, err := strconv.ParseUint(strings.TrimPrefix(name, "+"), 10, 32)
		if err != nil {
			inv.Errorf("invalid group %s", inv.Quote(name))
			return nil, false
		}
		gs = append(gs, int(n))
	}
	return gs, true
}
