//go:build tinygo && linux && !wasip2

package applet

import (
	"context"
	"fmt"
	"io"

	"golang.org/x/sys/unix"
)

// systemNetwork is the part Network under TinyGo on Linux. The package net
// of TinyGo does not reach the sockets of the system, so it connects to a
// Unix socket with the system calls. It cannot reach the network.
type systemNetwork struct{}

// Dial connects to the Unix socket address for the networks "unixgram"
// and "unix", and fails for another network.
func (systemNetwork) Dial(_ context.Context, network, address string) (io.WriteCloser, error) {
	kind := unix.SOCK_DGRAM
	switch network {
	case "unixgram":
	case "unix":
		kind = unix.SOCK_STREAM
	default:
		return nil, fmt.Errorf("dial %s: %w", network, unsupported)
	}
	fd, err := unix.Socket(unix.AF_UNIX, kind|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err := unix.Connect(fd, &unix.SockaddrUnix{Name: address}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return socket(fd), nil
}

// socket is a connected socket.
type socket int

// Write sends p. A peer that is gone gives the error EPIPE and not SIGPIPE,
// which ends a program by TinyGo.
func (s socket) Write(p []byte) (int, error) {
	for {
		n, err := unix.SendmsgN(int(s), p, nil, nil, unix.MSG_NOSIGNAL)
		if err != unix.EINTR {
			if n < 0 {
				n = 0
			}
			return n, err
		}
	}
}

func (s socket) Close() error {
	return unix.Close(int(s))
}
