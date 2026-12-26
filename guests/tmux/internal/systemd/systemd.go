// Package systemd gives a server the socket that systemd opened, and gives each
// pane a scope of its own (D112). It uses no C library (D97).
package systemd

import (
	"errors"
	"strconv"
)

// firstFD is the first descriptor that systemd passes.
const firstFD = 3

// ErrTooMany is the error of a unit that passes more than one socket.
var ErrTooMany = errors.New("systemd passed more than one socket")

// SocketFD returns the descriptor of the socket that systemd opened for the
// process pid, or 0 when it opened none.
func SocketFD(pid int, getenv func(string) string) (int, error) {
	if p, err := strconv.Atoi(getenv("LISTEN_PID")); err != nil || p != pid {
		return 0, nil //nolint:nilerr // the socket is for another process
	}
	switch n, err := strconv.Atoi(getenv("LISTEN_FDS")); {
	case err != nil || n < 1:
		return 0, nil //nolint:nilerr // there is no socket
	case n > 1:
		return 0, ErrTooMany
	}
	return firstFD, nil
}
