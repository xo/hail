package applet

import "golang.org/x/sys/unix"

// sysctlTrap is the number of the system call of sysctl(3).
const sysctlTrap = unix.SYS_SYSCTL
