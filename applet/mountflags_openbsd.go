package applet

import "golang.org/x/sys/unix"

// mountFlagsOfSystem holds the flags of a mount that not each system has.
var mountFlagsOfSystem = [...]mountFlag{
	{unix.MNT_NODEV, "nodev"},
	{unix.MNT_NOPERM, "noperm"},
	{unix.MNT_WXALLOWED, "wxallowed"},
	{unix.MNT_SOFTDEP, "softdep"},
}
