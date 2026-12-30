//go:build !tinygo

package applet

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This file holds the part Pinger of Windows. iphlpapi sends an echo request
// and waits for its one answer, for a user who is no administrator. It sets
// the identifier and the number of a request itself, and gives neither, so a
// request waits for its answer on a task of its own, which knows its number.

var (
	iphlpapi         = windows.NewLazySystemDLL("iphlpapi.dll")
	icmpCreateFile   = iphlpapi.NewProc("IcmpCreateFile")
	icmp6CreateFile  = iphlpapi.NewProc("Icmp6CreateFile")
	icmpCloseHandle  = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSendEcho2Ex  = iphlpapi.NewProc("IcmpSendEcho2Ex")
	icmp6SendEcho2   = iphlpapi.NewProc("Icmp6SendEcho2")
	errNoPingOptions = fmt.Errorf("the identifier of a request: %w", unsupported)
)

// maxInFlight is the most requests that wait for an answer at one time. Each
// one holds a thread.
const maxInFlight = 256

// systemPinger is the part Pinger of Windows.
type systemPinger struct{}

// OpenPing opens a handle of iphlpapi.
func (systemPinger) OpenPing(ctx context.Context, o PingOptions) (*PingSocket, error) {
	o.Dst = o.Dst.Unmap()
	v6 := o.Dst.Is6()
	if o.ID != 0 {
		return nil, errNoPingOptions
	}
	if o.Interface != "" && !o.Source.IsValid() {
		a, err := windowsInterfaceAddr(o.Interface, v6)
		if err != nil {
			return nil, err
		}
		o.Source = a
	}
	local, err := windowsRoute(ctx, o)
	if err != nil {
		return nil, err
	}
	create := icmpCreateFile
	if v6 {
		create = icmp6CreateFile
	}
	h, _, err := create.Call()
	if windows.Handle(h) == windows.InvalidHandle {
		return nil, os.NewSyscallError("IcmpCreateFile", err)
	}
	if o.Wait <= 0 {
		o.Wait = 10 * time.Second
	}
	c := &windowsPing{handle: h, o: o, local: local, answers: make(chan PingAnswer, maxInFlight), done: make(chan struct{})}
	return &PingSocket{PingConn: c, Local: local, MTU: min(linkMTU(local), maxEchoPacket)}, nil
}

// maxEchoPacket is the size of the largest packet of IPv4 that
// IcmpSendEcho2Ex sends. Its data has at most 65500 bytes.
const maxEchoPacket = 65500 + ipv4Header + icmpHeader

// windowsRoute returns the address that a packet to o.Dst comes from. It
// connects a socket of UDP, which sends nothing.
func windowsRoute(ctx context.Context, o PingOptions) (netip.Addr, error) {
	d := net.Dialer{}
	if o.Source.IsValid() {
		d.LocalAddr = net.UDPAddrFromAddrPort(netip.AddrPortFrom(o.Source, 0))
	}
	conn, err := d.DialContext(ctx, "udp", netip.AddrPortFrom(o.Dst, 1025).String())
	if err != nil {
		var no syscall.Errno
		if op, ok := err.(*net.OpError); ok {
			if se, ok := op.Err.(*os.SyscallError); ok {
				no, _ = se.Err.(syscall.Errno)
				if no != 0 {
					return netip.Addr{}, os.NewSyscallError(se.Syscall, no)
				}
			}
		}
		return netip.Addr{}, err
	}
	defer conn.Close()
	a, err := netip.ParseAddrPort(conn.LocalAddr().String())
	if err != nil {
		return netip.Addr{}, err
	}
	return a.Addr().Unmap().WithZone(""), nil
}

// windowsInterfaceAddr returns the first address of the interface name.
func windowsInterfaceAddr(name string, v6 bool) (netip.Addr, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return netip.Addr{}, os.NewSyscallError("interface "+name, syscall.ENODEV)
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
	return netip.Addr{}, os.NewSyscallError("interface "+name, syscall.EADDRNOTAVAIL)
}

// windowsPing is a handle that sends echo requests.
type windowsPing struct {
	handle  uintptr
	o       PingOptions
	local   netip.Addr
	answers chan PingAnswer
	// done closes at Close. waiting counts the requests that wait, and
	// closed says that the last one closes the handle.
	done    chan struct{}
	waiting atomic.Int32
	closed  atomic.Bool
}

// ipOptions is the struct IP_OPTION_INFORMATION.
type ipOptions struct {
	ttl, tos, flags, size uint8
	data                  *byte
}

// echoReply is the struct ICMP_ECHO_REPLY.
type echoReply struct {
	address  [4]byte
	status   uint32
	rtt      uint32
	dataSize uint16
	reserved uint16
	data     *byte
	options  ipOptions
}

// The struct ICMPV6_ECHO_REPLY holds the address of the sender at the byte
// 6, the status at the byte 28 and the time at the byte 32. The data comes
// after them.
const (
	echoReply6Addr   = 6
	echoReply6Status = 28
	echoReply6Size   = 36
)

// noFragment is the flag IP_FLAG_DF.
const noFragment = 2

// The values of IP_STATUS that say what happened to a request.
const (
	ipSuccess         = 0
	ipNetUnreachable  = 11002
	ipHostUnreachable = 11003
	ipProtUnreachable = 11004
	ipPortUnreachable = 11005
	ipPacketTooBig    = 11009
	ipTimedOut        = 11010
	ipTTLExpired      = 11013
	ipTTLReassembly   = 11014
	ipParameter       = 11015
	ipSourceQuench    = 11016
	ip6Unreachable    = 11040
	ip6TimeExceeded   = 11041
)

// Send starts a request.
func (c *windowsPing) Send(seq uint16, ttl int, data []byte) error {
	if c.waiting.Load() >= maxInFlight {
		return os.NewSyscallError("sendmsg", syscall.ENOBUFS)
	}
	opt := &ipOptions{ttl: uint8(ttl), tos: uint8(c.o.TOS)}
	if ttl == 0 {
		opt.ttl = 128
	}
	switch c.o.PathMTU {
	case PathMTUDo, PathMTUProbe, PathMTUTrace:
		opt.flags = noFragment
	}
	data = append([]byte(nil), data...)
	c.waiting.Add(1)
	Go(func() {
		defer c.release()
		a, ok := c.echo(opt, data)
		if !ok {
			return
		}
		a.Seq = seq
		select {
		case c.answers <- a:
		case <-c.done:
		}
	})
	return nil
}

// release ends one request. The last one after Close closes the handle, so
// that no request uses a handle that is gone.
func (c *windowsPing) release() {
	if c.waiting.Add(-1) == 0 && c.closed.Load() {
		c.closeHandle()
	}
}

// closeHandle closes the handle once.
func (c *windowsPing) closeHandle() {
	if h := atomic.SwapUintptr(&c.handle, 0); h != 0 {
		_, _, _ = icmpCloseHandle.Call(h)
	}
}

// echo sends one request and waits for its answer. ok is false when no
// answer came.
func (c *windowsPing) echo(opt *ipOptions, data []byte) (a PingAnswer, ok bool) {
	// The reply holds the data, an error of 8 bytes and an IO_STATUS_BLOCK.
	buf := make([]uint64, (int(unsafe.Sizeof(echoReply{}))+len(data)+echoReply6Size+64)/8+1)
	var req *byte
	if len(data) > 0 {
		req = &data[0]
	}
	wait := uintptr(c.o.Wait / time.Millisecond)
	size := uintptr(len(buf) * 8)
	start := time.Now()
	var n uintptr
	if c.o.Dst.Is6() {
		src, dst := sockaddr6(c.o.Source), sockaddr6(c.o.Dst)
		n, _, _ = icmp6SendEcho2.Call(atomic.LoadUintptr(&c.handle), 0, 0, 0,
			uintptr(unsafe.Pointer(&src)), uintptr(unsafe.Pointer(&dst)),
			uintptr(unsafe.Pointer(req)), uintptr(len(data)), uintptr(unsafe.Pointer(opt)),
			uintptr(unsafe.Pointer(&buf[0])), size, wait)
	} else {
		var src [4]byte
		if c.o.Source.IsValid() {
			src = c.o.Source.As4()
		}
		dst := c.o.Dst.As4()
		n, _, _ = icmpSendEcho2Ex.Call(atomic.LoadUintptr(&c.handle), 0, 0, 0,
			uintptr(binary.NativeEndian.Uint32(src[:])), uintptr(binary.NativeEndian.Uint32(dst[:])),
			uintptr(unsafe.Pointer(req)), uintptr(len(data)), uintptr(unsafe.Pointer(opt)),
			uintptr(unsafe.Pointer(&buf[0])), size, wait)
	}
	rtt := time.Since(start)
	if n == 0 {
		// GetLastError gives the status when no answer came.
		return PingAnswer{}, false
	}
	a = PingAnswer{TTL: -1, RTT: rtt}
	var status uint32
	if c.o.Dst.Is6() {
		b := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*8)
		// The words of the address are in the order of the network.
		a.From = netip.AddrFrom16([16]byte(b[echoReply6Addr:]))
		status = binary.NativeEndian.Uint32(b[echoReply6Status:])
		if status == ipSuccess {
			a.Data = b[echoReply6Size:min(echoReply6Size+len(data), len(b))]
		}
	} else {
		r := (*echoReply)(unsafe.Pointer(&buf[0]))
		a.From, status = netip.AddrFrom4(r.address), r.status
		if status == ipSuccess {
			a.TTL = int(r.options.ttl)
			if r.data != nil && int(r.dataSize) <= len(buf)*8 {
				a.Data = append([]byte(nil), unsafe.Slice(r.data, r.dataSize)...)
			}
		}
	}
	return a, setStatus(&a, status, c.o.Dst.Is6())
}

// setStatus sets the kind, the type and the code of a from the status
// status. It returns false when no answer came.
func setStatus(a *PingAnswer, status uint32, v6 bool) bool {
	set := func(kind PingKind, t4, c4, t6, c6 int) {
		a.Kind, a.Type, a.Code = kind, t4, c4
		if v6 {
			a.Type, a.Code = t6, c6
		}
	}
	switch status {
	case ipSuccess:
		set(PingReply, icmp4Reply, 0, icmp6Reply, 0)
	case ipNetUnreachable:
		set(PingUnreachable, icmp4Unreachable, 0, icmp6Unreachable, 0)
	case ipHostUnreachable:
		set(PingUnreachable, icmp4Unreachable, 1, icmp6Unreachable, 3)
	case ipProtUnreachable:
		// ICMPv6 gives this number to a destination that a rule forbids.
		set(PingUnreachable, icmp4Unreachable, 2, icmp6Unreachable, 1)
	case ipPortUnreachable:
		set(PingUnreachable, icmp4Unreachable, 3, icmp6Unreachable, 4)
	case ip6Unreachable:
		set(PingUnreachable, icmp4Unreachable, 1, icmp6Unreachable, 0)
	case ipPacketTooBig:
		set(PingUnreachable, icmp4Unreachable, 4, icmp6TooBig, 0)
	case ipTTLExpired, ip6TimeExceeded:
		set(PingExceeded, icmp4Exceeded, 0, icmp6Exceeded, 0)
	case ipTTLReassembly:
		set(PingExceeded, icmp4Exceeded, 1, icmp6Exceeded, 1)
	case ipParameter:
		set(PingOther, icmp4Parameter, 0, icmp6Parameter, 0)
	case ipSourceQuench:
		set(PingOther, icmp4Quench, 0, icmp6Parameter, 0)
	default:
		return false
	}
	return true
}

// sockaddr6 returns the address a as a struct sockaddr_in6. The zero Addr
// gives the address of every interface.
func sockaddr6(a netip.Addr) windows.RawSockaddrInet6 {
	sa := windows.RawSockaddrInet6{Family: windows.AF_INET6}
	if !a.IsValid() {
		return sa
	}
	sa.Addr = a.As16()
	if z := a.Zone(); z != "" {
		if n, err := strconv.ParseUint(z, 10, 32); err == nil {
			sa.Scope_id = uint32(n)
		} else if i, err := net.InterfaceByName(z); err == nil {
			sa.Scope_id = uint32(i.Index)
		}
	}
	return sa
}

// Receive waits for the next answer.
func (c *windowsPing) Receive(ctx context.Context, d time.Duration) (PingAnswer, bool, error) {
	var after <-chan time.Time
	if d >= 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		after = t.C
	}
	select {
	case a := <-c.answers:
		return a, true, nil
	default:
	}
	select {
	case a := <-c.answers:
		return a, true, nil
	case <-ctx.Done():
		return PingAnswer{}, false, ctx.Err()
	case <-after:
		return PingAnswer{}, false, nil
	}
}

// Close ends the socket. iphlpapi cannot stop a request that waits, so its
// task goes on until the answer comes or the time of Wait passes. The task
// uses only its own memory, and the last one closes the handle.
func (c *windowsPing) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	close(c.done)
	if c.waiting.Load() == 0 {
		c.closeHandle()
	}
	return nil
}
