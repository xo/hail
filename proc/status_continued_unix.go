//go:build unix && !darwin && !freebsd && !dragonfly && !wasip2

package proc

// continuedStatus is the status of wait4 for a child that went on after a
// stop. Linux, NetBSD, OpenBSD and illumos give 0xffff.
const continuedStatus = 0xffff
