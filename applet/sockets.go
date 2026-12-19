package applet

import (
	"context"
	"fmt"
	"net"
	"time"
)

// Resolver looks up the addresses of names, for nc and wget.
type Resolver interface {
	// Lookup returns the addresses of the host host, as text, in the order
	// that the resolver gives them. network is "ip", "ip4" or "ip6".
	Lookup(ctx context.Context, network, host string) ([]string, error)
}

// ResolverOf returns the part Resolver of the host of inv, or a part that
// fails with an error that wraps errors.ErrUnsupported when the host has
// none.
func (inv *Invocation) ResolverOf() Resolver {
	if inv.Host.Resolver != nil {
		return inv.Host.Resolver
	}
	return noSockets{}
}

// Sockets opens sockets, for nc and wget. A connection, a listener and a
// socket of datagrams that the part returns close when the context of the
// call ends, so that a read or an accept that waits for the network ends
// when the applet is stopped.
type Sockets interface {
	// Dial connects to address on the network network: "tcp", "tcp4",
	// "tcp6", "udp", "udp4", "udp6", "unix" or "unixgram". When local is
	// not "", the socket is bound to the local address local first. When
	// timeout is not zero, the connect fails after timeout. A connection
	// of a stream has the method CloseWrite.
	Dial(ctx context.Context, network, local, address string, timeout time.Duration) (net.Conn, error)
	// Listen listens for connections of streams on address, on the network
	// "tcp", "tcp4", "tcp6" or "unix".
	Listen(ctx context.Context, network, address string) (net.Listener, error)
	// ListenPacket opens a socket of datagrams on address, on the network
	// "udp", "udp4", "udp6" or "unixgram".
	ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error)
}

// SocketsOf returns the part Sockets of the host of inv, or a part that
// fails with an error that wraps errors.ErrUnsupported when the host has
// none.
func (inv *Invocation) SocketsOf() Sockets {
	if inv.Host.Sockets != nil {
		return inv.Host.Sockets
	}
	return noSockets{}
}

// noSockets is the part Sockets and the part Resolver of a platform that
// lacks them.
type noSockets struct{}

func (noSockets) Lookup(context.Context, string, string) ([]string, error) {
	return nil, fmt.Errorf("lookup: %w", unsupported)
}

func (noSockets) Dial(context.Context, string, string, string, time.Duration) (net.Conn, error) {
	return nil, fmt.Errorf("dial: %w", unsupported)
}

func (noSockets) Listen(context.Context, string, string) (net.Listener, error) {
	return nil, fmt.Errorf("listen: %w", unsupported)
}

func (noSockets) ListenPacket(context.Context, string, string) (net.PacketConn, error) {
	return nil, fmt.Errorf("listen: %w", unsupported)
}
