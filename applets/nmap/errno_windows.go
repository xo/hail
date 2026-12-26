package nmap

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// systemRetry is true because Windows tries a refused connection again by
// itself, for about two seconds, before it reports the error.
const systemRetry = true

// outcomes says what each error of a connection means. A timeout of the
// system has a number of its own for each function.
var outcomes = map[syscall.Errno]outcome{
	windows.WSAECONNREFUSED:          refused,
	windows.ERROR_CONNECTION_REFUSED: refused,
	windows.WSAECONNRESET:            reset,
	windows.WSAECONNABORTED:          reset,
	windows.WSAETIMEDOUT:             silent,
	windows.ERROR_SEM_TIMEOUT:        silent,

	windows.WSAEHOSTUNREACH:           noHost,
	windows.WSAEHOSTDOWN:              noHost,
	windows.ERROR_HOST_UNREACHABLE:    noHost,
	windows.WSAENETUNREACH:            noNet,
	windows.WSAENETDOWN:               noNet,
	windows.ERROR_NETWORK_UNREACHABLE: noNet,
	windows.WSAEACCES:                 prohibited,

	windows.WSAEMFILE:        busy,
	windows.WSAENOBUFS:       busy,
	windows.WSAEADDRNOTAVAIL: busy,
}

// noAddress reports whether err says that the system has no address or no
// port to send from.
func noAddress(err error) bool { return errors.Is(err, windows.WSAEADDRNOTAVAIL) }
