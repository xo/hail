//go:build (linux || (!tinygo && unix)) && !wasip2

package proc

// This file holds the part of the starter that sets the umask and the
// limits, and runs the child, on Unix.

import (
	"errors"
	"os"
	"os/signal"
	"runtime"
	"syscall"
)

// needsStarter reports whether the child at path with the arguments argv
// and attr starts through a starter.
func needsStarter(path string, argv []string, attr *Attr) bool {
	return attr.SetUmask && !attr.OwnUmask || len(attr.Limits) > 0 || attr.Settings.changes() || nsStarter(attr.Namespaces) ||
		attr.Starter != "" && (needsIgnore(attr) || argv0Lost(path, argv))
}

// runStarter sets the umask and the limits of st, closes the descriptors
// that the child does not get, and runs the child.
func runStarter(st starter) {
	// The pipe of errors closes when execve succeeds.
	syscall.CloseOnExec(st.fd)
	if st.setUmask {
		syscall.Umask(st.umask)
	}
	for _, l := range st.limits {
		if err := setLimit(l); err != nil {
			failStarter(st.fd, starterLimit, errnoOf(err))
		}
	}
	for _, fd := range st.closed {
		_ = syscall.Close(fd)
	}
	// The runtime of Go handles most signals, and execve gives a handled
	// signal its default action. An ignored signal stays ignored, unless
	// the starter gives it its default action.
	for _, sig := range st.dfl {
		setDefault(sig)
	}
	for _, sig := range st.ignore {
		signal.Ignore(sig)
	}
	// Linux keeps some settings for each thread. The thread that sets
	// them calls execve.
	runtime.LockOSThread()
	runNS(&st)
	if s, err := applySettings(&st.settings); err != nil {
		failStarter(st.fd, settingCode(s), errnoOf(err))
	}
	err := execSearch(st.path, st.argv, os.Environ(), st.settings.Search)
	failStarter(st.fd, starterExec, errnoOf(err))
}

// errnoOf returns the errno of err, or EINVAL.
func errnoOf(err error) syscall.Errno {
	var e syscall.Errno
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return syscall.ENOSYS
	}
	return syscall.EINVAL
}

// failStarter writes the step s and the errno e on the pipe of errors fd,
// and ends the starter with status 127.
func failStarter(fd int, s byte, e syscall.Errno) {
	if fd >= 0 {
		msg := [starterMsg]byte{s, byte(e), byte(e >> 8), byte(e >> 16), byte(e >> 24)}
		_, _ = syscall.Write(fd, msg[:])
	}
	os.Exit(127)
}
