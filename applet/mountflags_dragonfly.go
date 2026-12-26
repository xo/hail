package applet

import "golang.org/x/sys/unix"

// mountFlagsOfSystem holds the flags of a mount that not each system has.
var mountFlagsOfSystem = [...]mountFlag{
	{unix.MNT_NODEV, "nodev"},
	{unix.MNT_NOSYMFOLLOW, "nosymfollow"},
	{unix.MNT_NOCLUSTERR, "noclusterr"},
	{unix.MNT_NOCLUSTERW, "noclusterw"},
	{unix.MNT_SUIDDIR, "suiddir"},
	{unix.MNT_SOFTDEP, "soft-updates"},
}
