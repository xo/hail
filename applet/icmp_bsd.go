//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package applet

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"runtime"
	"time"

	"golang.org/x/sys/unix"
)

// This file holds the part Pinger of macOS and the BSD systems. macOS gives
// each user a socket of datagrams for ICMP. It gives that socket the
// messages of the routers too, after their header of IP, as a raw socket
// gets them. The BSD systems have only the raw socket, which needs root.

// pingSocket opens the socket of datagrams on macOS, and the raw socket on
// the BSD systems.
func pingSocket(family, proto int) (fd int, raw bool, err error) {
	if runtime.GOOS == "darwin" {
		fd, err = openSocket(family, unix.SOCK_DGRAM, proto)
		return fd, false, err
	}
	fd, err = openSocket(family, unix.SOCK_RAW, proto)
	return fd, true, err
}

// pingSource gives o the address of its interface on a BSD system, which
// has no option that binds a socket to an interface.
func pingSource(o *PingOptions) error {
	if o.Interface == "" || o.Source.IsValid() || runtime.GOOS == "darwin" {
		return nil
	}
	a, err := interfaceAddr(o.Interface, o.Dst.Is6())
	if err != nil {
		return err
	}
	o.Source = a
	return nil
}

// interfaceIndex returns the number of the interface name.
func interfaceIndex(name string) (int, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return 0, os.NewSyscallError("interface "+name, unix.ENXIO)
	}
	return i.Index, nil
}

// interfaceAddr returns the first address of IPv4 of the interface name, or
// of IPv6 when v6 is true.
func interfaceAddr(name string, v6 bool) (netip.Addr, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return netip.Addr{}, os.NewSyscallError("interface "+name, unix.ENXIO)
	}
	addrs, err := i.Addrs()
	if err != nil {
		return netip.Addr{}, err
	}
	for _, a := range addrs {
		p, err := netip.ParsePrefix(a.String())
		if err == nil && p.Addr().Unmap().Is6() == v6 {
			return p.Addr().Unmap(), nil
		}
	}
	return netip.Addr{}, os.NewSyscallError("interface "+name, unix.EADDRNOTAVAIL)
}

// systemOptions sets the option for the MTU of the path.
func (c *unixPing) systemOptions(o PingOptions) error {
	c.header = !c.v6
	flag := 0
	switch o.PathMTU {
	case PathMTUDefault, PathMTUWant:
		return nil
	case PathMTUDo, PathMTUProbe, PathMTUTrace:
		flag = 1
	}
	level, opt := unix.IPPROTO_IPV6, unix.IPV6_DONTFRAG
	if !c.v6 {
		level, opt = unix.IPPROTO_IP, dontFragment
	}
	if opt == 0 {
		if flag == 0 {
			return nil
		}
		return fmt.Errorf("the flag \"don't fragment\": %w", unsupported)
	}
	err := unix.SetsockoptInt(c.fd, level, opt, flag)
	if o.PathMTU == PathMTUTrace && noFlag6(o.Dst) {
		return nil
	}
	return os.NewSyscallError("setsockopt", err)
}

// noFlag6 reports whether the system has no flag "don't fragment" for a
// request to dst. macOS refuses it for ICMPv6.
func noFlag6(dst netip.Addr) bool { return runtime.GOOS == "darwin" && dst.Is6() }

// socketMTU returns the MTU of the link of the address local, or that of the
// path to o.Dst where [PathMTUTrace] needs it. It returns 0 when the system
// does not give it.
func socketMTU(o PingOptions, local netip.Addr) int {
	mtu := linkMTU(local)
	if o.PathMTU != PathMTUTrace || !noFlag6(o.Dst) {
		return mtu
	}
	dst, err := pingSockaddr(o.Dst, probePort)
	if err != nil {
		return mtu
	}
	fd, err := openSocket(unix.AF_INET6, unix.SOCK_DGRAM, 0)
	if err != nil {
		return mtu
	}
	defer unix.Close(fd)
	if err := unix.Connect(fd, dst); err != nil {
		return mtu
	}
	info, err := unix.GetsockoptIPv6MTUInfo(fd, unix.IPPROTO_IPV6, unix.IPV6_PATHMTU)
	if err != nil || info.Mtu == 0 || int64(info.Mtu) > int64(mtu) && mtu > 0 {
		return mtu
	}
	return int(info.Mtu)
}

// bind binds the socket to the source of o, when it gives one.
func (c *unixPing) bind(o PingOptions) error {
	if !o.Source.IsValid() {
		return nil
	}
	sa, err := pingSockaddr(o.Source, 0)
	if err != nil {
		return err
	}
	return os.NewSyscallError("bind", unix.Bind(c.fd, sa))
}

// readError finds nothing: these systems have no queue of errors.
func (c *unixPing) readError() (PingAnswer, readResult) {
	return PingAnswer{}, readNothing
}

// drainErrors finds nothing.
func (c *unixPing) drainErrors() bool { return false }

// systemControl finds nothing: the header of IP gives the time to live.
func systemControl(unix.SocketControlMessage) (int, time.Time) {
	return -1, time.Time{}
}
