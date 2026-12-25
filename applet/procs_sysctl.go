//go:build darwin || freebsd || netbsd || openbsd

package applet

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds what the parts Procs of macOS, FreeBSD, NetBSD and
// OpenBSD share: each reads the processes and the counters through sysctl.

// bsdMaxComLen is MAXCOMLEN of NetBSD and macOS, the most bytes of the name
// of a command.
const bsdMaxComLen = 16

// sysctlTries is how often sysctlTable reads a table that grows.
const sysctlTries = 8

// sysctlTable reads the table name, with the numbers args after its name.
// The call asks for the size first, so a table that grows in between fails
// with ENOMEM, and sysctlTable reads it again. The kernel gives the size,
// which bounds the memory.
func sysctlTable(name string, args ...int) ([]byte, error) {
	for try := 0; ; try++ {
		b, err := unix.SysctlRaw(name, args...)
		if err == nil {
			return b, nil
		}
		if try+1 == sysctlTries || !errors.Is(err, unix.ENOMEM) && !errors.Is(err, unix.ENOSPC) {
			return nil, fmt.Errorf("sysctl %s: %w", name, err)
		}
	}
}

// sysctlNumber returns the number name, of 4 or 8 bytes, or 0 when the
// system does not have it.
func sysctlNumber(name string) uint64 {
	b, err := unix.SysctlRaw(name)
	if err != nil {
		return 0
	}
	return number(b)
}

// sysctlPath returns the path that the table name holds, up to its NUL.
func sysctlPath(name string, args ...int) (string, error) {
	b, err := sysctlTable(name, args...)
	if err != nil {
		return "", err
	}
	s := cText(b)
	if s == "" {
		return "", syscall.ENOENT
	}
	return s, nil
}

// sysctlBoot returns the time at which the system started.
func sysctlBoot() (time.Time, error) {
	b, err := sysctlTable("kern.boottime")
	if err != nil {
		return time.Time{}, err
	}
	if runtime.GOOS == "netbsd" {
		return decodeTimespec(b)
	}
	return decodeTimeval(b)
}

// sysctlSystem returns the counters that these systems give by the same
// names: the times and the averages of the load.
func sysctlSystem() (procSystem, error) {
	boot, err := sysctlBoot()
	if err != nil {
		return procSystem{}, err
	}
	s := procSystem{now: systemClock{}.Now(), boot: boot, pidMax: 100000}
	if b, err := sysctlTable("vm.loadavg"); err == nil {
		s.load = loads(b)
	}
	return s, nil
}

// onePID returns the only process of infos, or ESRCH when there is none.
func onePID(infos []procInfo, err error) (procInfo, error) {
	switch {
	case err != nil:
		return procInfo{}, err
	case len(infos) == 0:
		return procInfo{}, syscall.ESRCH
	}
	return infos[0], nil
}
