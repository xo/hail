package applet

import "golang.org/x/sys/unix"

// mountFlagsOfSystem holds the flags of a mount that not each system has.
var mountFlagsOfSystem = [...]mountFlag{
	{unix.MNT_NODEV, "nodev"},
	{unix.MNT_UNION, "union"},
	{unix.MNT_JOURNALED, "journaled"},
	{unix.MNT_DONTBROWSE, "nobrowse"},
	{unix.MNT_AUTOMOUNTED, "automounted"},
	{unix.MNT_CPROTECT, "protect"},
}
