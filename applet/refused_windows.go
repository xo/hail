//go:build !tinygo

package applet

import (
	"errors"
	"net"

	"golang.org/x/sys/windows"
)

// refusedUDP makes the connected socket of datagrams c report a port that no
// program reads, as the other systems do. Windows calls it a reset of the
// connection, and Go turns that report off for every socket of UDP.
func refusedUDP(c net.Conn) net.Conn {
	u, ok := c.(*net.UDPConn)
	if !ok {
		return c
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return c
	}
	on := []byte{1, 0, 0, 0}
	var n uint32
	cerr := raw.Control(func(fd uintptr) {
		err = windows.WSAIoctl(windows.Handle(fd), windows.SIO_UDP_CONNRESET, &on[0], uint32(len(on)), nil, 0, &n, nil, 0)
	})
	if cerr != nil || err != nil {
		return c
	}
	return &refusingConn{u}
}

// refusingConn is a connected socket of UDP whose refused port has the error
// that the other systems give.
type refusingConn struct {
	*net.UDPConn
}

func (c *refusingConn) Read(p []byte) (int, error) {
	n, err := c.UDPConn.Read(p)
	return n, refused("read", err)
}

func (c *refusingConn) Write(p []byte) (int, error) {
	n, err := c.UDPConn.Write(p)
	return n, refused("write", err)
}

// refused returns err, or the error of a refused connection in place of that
// of a reset one.
func refused(op string, err error) error {
	if errors.Is(err, windows.WSAECONNRESET) {
		return &net.OpError{Op: op, Net: "udp", Err: windows.WSAECONNREFUSED}
	}
	return err
}
