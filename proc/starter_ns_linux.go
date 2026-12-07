//go:build !wasip2

package proc

import "syscall"

// runNS takes the steps of the namespaces of st, in the order of unshare
// of util-linux, and ends the starter with the step that fails.
func runNS(st *starter) {
	ns := &st.ns
	fail := func(s NSStep, err error) {
		failStarter(st.fd, nsCode(s), errnoOf(err))
	}
	if ns.Propagation != 0 {
		if err := syscall.Mount("none", "/", "", ns.Propagation, ""); err != nil {
			fail(NSMount, err)
		}
	}
	if ns.Root != "" {
		if err := syscall.Chroot(ns.Root); err != nil {
			fail(NSRoot, err)
		}
		dir := ns.Dir
		if dir == "" {
			dir = "/"
		}
		if err := syscall.Chdir(dir); err != nil {
			fail(NSDir, err)
		}
	}
	if ns.MountProc != "" {
		// The change of the propagation of the root changed that of a
		// proc that is mounted, unless the root moved or the change was
		// not to private. A directory with no mount gives EINVAL.
		if ns.Root == "" && ns.Propagation != msRec|msPrivate {
			if err := syscall.Mount("none", ns.MountProc, "", msRec|msPrivate, ""); err != nil && err != syscall.EINVAL {
				fail(NSProcPropagation, err)
			}
		}
		if err := syscall.Mount("proc", ns.MountProc, "proc", syscall.MS_NOSUID|syscall.MS_NOEXEC|syscall.MS_NODEV, ""); err != nil {
			fail(NSProcMount, err)
		}
	}
	ids := Settings{SetGroups: ns.SetGID, SetGID: ns.SetGID, GID: ns.GID, SetUID: ns.SetUID, UID: ns.UID}
	if s, err := applyIDs(&ids); err != nil {
		step := map[Setting]NSStep{SettingGroups: NSGroups, SettingGID: NSGID, SettingUID: NSUID}[s]
		fail(step, err)
	}
}
