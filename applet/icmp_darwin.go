package applet

import (
	"os"

	"golang.org/x/sys/unix"
)

// dontFragment is the option of a socket of IPv4 that sets the flag "don't
// fragment".
const dontFragment = unix.IP_DONTFRAG

// pingDevice binds the socket fd to the interface of o.
func pingDevice(fd int, o PingOptions) error {
	if o.Interface == "" {
		return nil
	}
	i, err := interfaceIndex(o.Interface)
	if err != nil {
		return err
	}
	if o.Dst.Is6() {
		err = unix.SetsockoptInt(fd, unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, i)
	} else {
		err = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_BOUND_IF, i)
	}
	return os.NewSyscallError("setsockopt", err)
}
