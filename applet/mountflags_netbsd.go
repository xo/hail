package applet

import "golang.org/x/sys/unix"

// mountFlagsOfSystem holds the flags of a mount that not each system has.
var mountFlagsOfSystem = [...]mountFlag{
	{unix.MNT_NODEV, "nodev"},
	{unix.MNT_NOCOREDUMP, "nocoredump"},
	{unix.MNT_NODEVMTIME, "nodevmtime"},
	{unix.MNT_UNION, "union"},
	{unix.MNT_LOG, "log"},
	{unix.MNT_DISCARD, "discard"},
	{unix.MNT_RELATIME, "relatime"},
	{unix.MNT_SOFTDEP, "soft dependencies"},
	{unix.MNT_SYMPERM, "symperm"},
	{unix.MNT_EXTATTR, "extattr"},
}
