//go:build !tinygo && !js

package applet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/vfs"
)

// systemSockets is the part Sockets of the system, on the package net.
type systemSockets struct{}

// Lookup asks the resolver of Go, which reads /etc/hosts and then asks the
// servers of DNS.
func (systemSockets) Lookup(ctx context.Context, network, host string) ([]string, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, network, host)
	if err != nil {
		return nil, err
	}
	addrs := make([]string, len(ips))
	for i, ip := range ips {
		addrs[i] = ip.Unmap().String()
	}
	return addrs, nil
}

// Dial connects with net.Dialer.
func (systemSockets) Dial(ctx context.Context, network, local, address string, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout}
	if local != "" {
		la, err := localAddr(network, socketPath(network, local))
		if err != nil {
			return nil, err
		}
		d.LocalAddr = la
	}
	c, err := d.DialContext(ctx, network, socketPath(network, address))
	if err != nil {
		return nil, socketError("dial", network, address, err)
	}
	return watchConn(ctx, refusedUDP(c)), nil
}

// socketPath returns address as the system takes it. A socket of Unix has a
// path, which can be one of the shell on Windows, as in /tmp/x.
func socketPath(network, address string) string {
	if hostWindows && strings.HasPrefix(network, "unix") {
		return vfs.HostMSYS().NativeBackslash(address)
	}
	return address
}

// wsaENETDOWN is the error of Windows for a dead network. Windows also gives
// it for the path of a socket of Unix that is not there.
const wsaENETDOWN syscall.Errno = 10050

// socketError returns err, the failure of op on address, or the error of a
// file that is not there when Windows means that.
func socketError(op, network, address string, err error) error {
	if runtime.GOOS == "windows" && strings.HasPrefix(network, "unix") && errors.Is(err, wsaENETDOWN) {
		return &fs.PathError{Op: op, Path: address, Err: syscall.ENOENT}
	}
	return err
}

// localAddr returns the local address local on the network network.
func localAddr(network, local string) (net.Addr, error) {
	switch {
	case strings.HasPrefix(network, "tcp"):
		return net.ResolveTCPAddr(network, local)
	case strings.HasPrefix(network, "udp"):
		return net.ResolveUDPAddr(network, local)
	case strings.HasPrefix(network, "unix"):
		return &net.UnixAddr{Name: local, Net: network}, nil
	}
	return nil, net.UnknownNetworkError(network)
}

// Listen listens with net.ListenConfig.
func (systemSockets) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, network, socketPath(network, address))
	if err != nil {
		return nil, socketError("listen", network, address, err)
	}
	if u, ok := l.(*net.UnixListener); ok {
		// nc leaves the file of the socket, as OpenBSD netcat does.
		u.SetUnlinkOnClose(false)
	}
	w := &watchedListener{Listener: l, ctx: ctx}
	w.stop = context.AfterFunc(ctx, func() { _ = l.Close() })
	return w, nil
}

// ListenPacket opens a socket of datagrams with net.ListenConfig.
func (systemSockets) ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error) {
	var lc net.ListenConfig
	p, err := lc.ListenPacket(ctx, network, socketPath(network, address))
	if err != nil {
		return nil, err
	}
	w := &watchedPacket{PacketConn: p}
	w.stop = context.AfterFunc(ctx, func() { _ = p.Close() })
	return w, nil
}

// watchConn returns c, which closes when ctx ends.
func watchConn(ctx context.Context, c net.Conn) net.Conn {
	w := &watchedConn{Conn: c}
	w.stop = context.AfterFunc(ctx, func() { _ = c.Close() })
	return w
}

// watchedConn is a connection that closes when a context ends.
type watchedConn struct {
	net.Conn
	stop func() bool
}

func (c *watchedConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

// CloseWrite shuts down the side of the connection that writes.
func (c *watchedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return fmt.Errorf("shutdown: %w", unsupported)
}

// watchedListener is a listener that closes when a context ends. Each
// connection that it accepts closes then too.
type watchedListener struct {
	net.Listener
	// ctx is the context of the call that opened the listener. Each
	// connection that it accepts closes when ctx ends.
	ctx  context.Context
	stop func() bool
}

func (l *watchedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return watchConn(l.ctx, c), nil
}

func (l *watchedListener) Close() error {
	l.stop()
	return l.Listener.Close()
}

// watchedPacket is a socket of datagrams that closes when a context ends.
type watchedPacket struct {
	net.PacketConn
	stop func() bool
}

func (p *watchedPacket) Close() error {
	p.stop()
	return p.PacketConn.Close()
}
