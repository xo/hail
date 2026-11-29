//go:build freebsd || dragonfly

package proc

// continuedStatus is the status of wait4 for a child that went on after a
// stop. FreeBSD and DragonFly give the number of SIGCONT, as sys/wait.h
// says.
const continuedStatus = 0x13
