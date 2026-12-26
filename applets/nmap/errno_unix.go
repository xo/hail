//go:build unix && !wasip2

package nmap

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// systemRetry is false because the system reports a refused connection at
// once.
const systemRetry = false

// outcomes says what each error of connect(2) means.
var outcomes = map[syscall.Errno]outcome{
	unix.ECONNREFUSED: refused,
	unix.ECONNRESET:   reset,
	unix.ETIMEDOUT:    silent,

	unix.EHOSTUNREACH: noHost,
	unix.EHOSTDOWN:    noHost,
	unix.ENETUNREACH:  noNet,
	unix.ENETDOWN:     noNet,
	unix.EACCES:       prohibited,
	unix.EPERM:        prohibited,
	unix.ENOPROTOOPT:  noProto,

	unix.EMFILE:        busy,
	unix.ENFILE:        busy,
	unix.ENOBUFS:       busy,
	unix.ENOMEM:        busy,
	unix.EAGAIN:        busy,
	unix.EADDRNOTAVAIL: busy,
	// macOS gives this error when a connection to a port of this host would
	// leave from the same port, and so meet itself. The next one leaves from
	// another port.
	unix.EINVAL: busy,
}

// noAddress reports whether err says that the system has no address or no
// port to send from.
func noAddress(err error) bool {
	return errors.Is(err, unix.EADDRNOTAVAIL) || errors.Is(err, unix.EINVAL)
}
