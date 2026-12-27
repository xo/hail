//go:build (linux || (!tinygo && unix)) && !wasip2

package proc

// This file holds the part of the starter that sets the umask and the
// limits, and runs the child, on Unix.

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

// needsStarter reports whether the child at path with the arguments argv
// and attr starts through a starter.
func needsStarter(path string, argv []string, attr *Attr) bool {
	return attr.SetUmask && !attr.OwnUmask || len(attr.Limits) > 0 || attr.Settings.changes() || nsStarter(attr) ||
		attr.Starter != "" && (needsIgnore(attr) || argv0Lost(path, argv))
}

// readStarter reads the request of a starter from descriptor
// starterReqFd, and gives the starter the pipe of errors on descriptor
// starterErrFd.
func readStarter() (starter, error) {
	st := starter{fd: starterErrFd}
	b, err := readRequest(starterReqFd)
	_ = syscall.Close(starterReqFd)
	if err != nil {
		return st, err
	}
	args, err := decodeRequest(b)
	if err != nil {
		return st, err
	}
	st, err = parseStarter(args)
	st.fd = starterErrFd
	return st, err
}

// readRequest reads the request on the pipe fd until it ends.
func readRequest(fd int) ([]byte, error) {
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		return nil, errors.New("starter: no request on a pipe")
	}
	var b []byte
	ready := false
	buf := make([]byte, 64<<10)
	for {
		n, err := syscall.Read(fd, buf)
		switch {
		case err == syscall.EINTR:
			continue
		case err != nil:
			return nil, fmt.Errorf("starter: reading the request: %w", err)
		case n == 0 && string(b) == waitPrefix:
			return nil, errNoMaps
		case n == 0:
			return b, nil
		}
		if len(b)+n > maxRequest {
			return nil, errors.New("starter: the request is too long")
		}
		b = append(b, buf[:n]...)
		if !ready && len(b) >= len(waitPrefix) && string(b[:len(waitPrefix)]) == waitPrefix {
			// The check of the parent is over, so its user IDs and
			// those of the starter can change with the maps.
			ready = true
			msg := [starterMsg]byte{starterReady}
			_, _ = syscall.Write(starterErrFd, msg[:])
		}
	}
}

// moveFiles moves the files of the child of st down to their places, and
// the pipe of errors above them. hail gives each file starterShift above
// its place (startStarter). A place whose file hail did not give closes.
// The starter makes these moves at its own start-up, which D7 allows.
func moveFiles(st *starter) {
	errFd, err := unix.FcntlInt(uintptr(st.fd), unix.F_DUPFD_CLOEXEC, st.files+starterShift)
	if err != nil {
		failStarter(st.fd, starterUsage, errnoOf(err))
	}
	_ = syscall.Close(st.fd)
	st.fd = errFd
	for fd := 3; fd < st.files; fd++ {
		// A descriptor that closes on execve is not a file of the child.
		// The runtime of Go can open such a descriptor as it starts.
		src := fd + starterShift
		if !passes(src) || unix.Dup2(src, fd) != nil {
			closePlace(fd)
		}
	}
	for fd := max(st.files, starterReqFd); fd < st.files+starterShift; fd++ {
		closePlace(fd)
	}
	for _, fd := range st.closed {
		_ = syscall.Close(fd)
	}
}

// passes reports whether the descriptor fd is open and stays open on execve.
func passes(fd int) bool {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	return err == nil && flags&unix.FD_CLOEXEC == 0
}

// closePlace closes the descriptor fd, which is not a file of the child. One
// that closes on execve stays open until then, because it can belong to the
// runtime of Go. The runtime ends the process when the descriptor that it
// waits on is closed.
func closePlace(fd int) {
	if passes(fd) {
		_ = syscall.Close(fd)
	}
}

// runStarter moves the files of the child, sets the umask and the limits of
// st, and runs the child.
func runStarter(st starter) {
	moveFiles(&st)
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
	if st.ns.Enter == nil {
		runNS(&st)
	}
	if s, err := applySettings(&st.settings); err != nil {
		failStarter(st.fd, settingCode(s), errnoOf(err))
	}
	if st.ns.Enter != nil {
		runEnter(&st)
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
