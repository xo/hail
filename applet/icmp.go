package applet

import (
	"context"
	"fmt"
	"net/netip"
	"time"
)

// This file holds the part of the host that sends echo requests of ICMP and
// gets their answers, for ping, mtr and tracepath (W256, W333). The files icmp_*.go hold the
// parts of the systems, and applettest holds the network of a test.

// Pinger opens sockets of ICMP, for ping, mtr and tracepath.
type Pinger interface {
	// OpenPing opens a socket that sends echo requests to o.Dst. An error
	// of a system call is an *os.SyscallError that names the call, such as
	// "connect" for a destination with no route, "bind" for an address
	// that is not of this host, and "socket" where the system lets only
	// root open the socket.
	OpenPing(ctx context.Context, o PingOptions) (*PingSocket, error)
}

// PathPinger is a [Pinger] that also sends packets of UDP and gets the
// messages of ICMP about them, for tracepath. Linux has it, because its
// kernel gives these messages to a socket of UDP with no root.
type PathPinger interface {
	// OpenPath opens a socket of UDP that sends to o.Dst. Send sends the
	// packet seq to the port port+seq, always with the flag "don't
	// fragment". A packet that is larger than the MTU of the link of this
	// host gives the error EMSGSIZE, and then Receive gives an answer of
	// the kind PingUnreachable with no address in From and with that MTU in
	// Info. A packet of UDP from the destination is a PingReply.
	OpenPath(ctx context.Context, o PingOptions, port int) (*PingSocket, error)
}

// PathMTU says what the system does with a packet that is larger than the
// MTU of the path, as the option -M of ping gives it.
type PathMTU int

// The values of PathMTU.
const (
	// PathMTUDefault leaves the choice to the system.
	PathMTUDefault PathMTU = iota
	// PathMTUDo sets the flag "don't fragment" and refuses a packet that
	// is too large.
	PathMTUDo
	// PathMTUWant finds the MTU of the path, and splits a packet that is
	// too large.
	PathMTUWant
	// PathMTUProbe sets the flag "don't fragment" and sends a packet that
	// is too large all the same.
	PathMTUProbe
	// PathMTUTrace is PathMTUProbe for tracepath, which first sends a packet
	// of the MTU of the socket. macOS has no flag "don't fragment" for the
	// ICMP of IPv6. There the MTU of the socket is the one that the system
	// knows for the path, so that it splits no packet of that size.
	PathMTUTrace
	// PathMTUDont never sets the flag "don't fragment".
	PathMTUDont
)

// PingOptions says where a socket of ICMP sends, and how.
type PingOptions struct {
	// Dst is the destination, an address of IPv4 or IPv6. An address of a
	// link of IPv6 has a zone.
	Dst netip.Addr
	// Source is the address that the socket sends from, or the zero Addr.
	Source netip.Addr
	// Interface is the name of the interface that the socket sends on, or
	// "".
	Interface string

	// TOS is the type of service of IPv4, or the traffic class of IPv6.
	TOS int
	// PathMTU says what happens to a packet that is too large.
	PathMTU PathMTU
	// ID is the identifier of the requests, or 0 for one that the part
	// chooses.
	ID int
	// Broadcast allows a broadcast address as the destination.
	Broadcast bool
	// NoLoop keeps the packets of a multicast address from this host.
	NoLoop bool

	// Size is the most bytes of data that Send gets.
	Size int
	// Wait is how long an answer can take. Windows waits for each answer
	// for that time, and drops a later one. Zero means 10 seconds. The
	// other systems give a late answer too.
	Wait time.Duration
}

// PingSocket is an open socket of ICMP.
type PingSocket struct {
	PingConn
	// Local is the address that the packets come from.
	Local netip.Addr
	// ID is the identifier of the requests, or 0 when the system does not
	// give it.
	ID int
	// MTU is the MTU of the link of Local, or 0 when the system does not
	// give it. A path has no larger one. Linux gives it in the answers of a
	// [PathPinger] only.
	MTU int
}

// PingConn sends echo requests and gets their answers. One goroutine calls
// it at a time.
type PingConn interface {
	// Send sends the echo request seq with the data data. ttl is the time
	// to live of the packet, or its hop limit for IPv6. Zero means that of
	// the system.
	Send(seq uint16, ttl int, data []byte) error
	// Receive waits for the next answer, at most for d, or without a limit
	// when d is negative. ok is false when d passed first. It returns the
	// error of ctx when ctx ends first.
	Receive(ctx context.Context, d time.Duration) (a PingAnswer, ok bool, err error)
	// Close closes the socket.
	Close() error
}

// PingKind is the kind of a [PingAnswer].
type PingKind int

// The kinds of answers.
const (
	// PingReply is the echo reply.
	PingReply PingKind = iota + 1
	// PingExceeded says that the time to live ended at a router.
	PingExceeded
	// PingUnreachable says that the packet cannot reach its destination.
	// A packet that is too large for the path is of this kind too.
	PingUnreachable
	// PingOther is another message about the request, such as a redirect.
	PingOther
)

// PingAnswer is an answer to an echo request.
type PingAnswer struct {
	// Kind is the kind of the answer.
	Kind PingKind
	// From is the address of the host that sent the answer.
	From netip.Addr
	// Seq is the number of the request that it answers.
	Seq uint16
	// TTL is the time to live of a reply, or its hop limit, and -1 when
	// the system does not give it.
	TTL int

	// Type and Code are the type and the code of the message, as ICMP or
	// ICMPv6 numbers them.
	Type, Code int
	// Info is the MTU of a packet that is too large, or the place of the
	// fault in a message about a wrong field.
	Info uint32
	// NextHop is the router that a redirect names.
	NextHop netip.Addr

	// Data is the data of a reply. It stays valid until the next call of
	// Receive.
	Data []byte
	// RTT is the time from the request to the answer. It is negative when
	// the part does not know the request.
	RTT time.Duration
}

// PingerOf returns the part Pinger of the host of inv, or a part that
// fails with an error that wraps errors.ErrUnsupported when the host has
// none.
func (inv *Invocation) PingerOf() Pinger {
	if inv.Host.Pinger != nil {
		return inv.Host.Pinger
	}
	return noPinger{}
}

// noPinger is the part Pinger of a platform that lacks it.
type noPinger struct{}

// OpenPing fails.
func (noPinger) OpenPing(context.Context, PingOptions) (*PingSocket, error) {
	return nil, fmt.Errorf("ICMP: %w", unsupported)
}
