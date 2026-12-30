package applettest

import (
	"context"
	"math"
	"net/netip"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// PingNet is a network of a test for ping, mtr and tracepath, with a clock
// of its own (W256, W333). It is the parts Pinger and Clock of a host, and
// the part PathPinger of Linux. Its time moves
// only while the applet waits: Receive moves it to the next answer, to the
// next event of At, or to the end of the wait. So a run gives the same
// output each time, and takes no time.
type PingNet struct {
	// Answer gives the answers to the request r. A nil Answer gives none.
	Answer func(r PingRequest) []PingReply
	// RefuseOpen gives the error of OpenPing. A nil RefuseOpen refuses
	// nothing.
	RefuseOpen func(o applet.PingOptions) error
	// RefuseSend gives the error of Send for the request r. A nil
	// RefuseSend refuses nothing.
	RefuseSend func(r PingRequest) error
	// Local is the address of the host.
	Local netip.Addr
	// ID is the identifier of the requests.
	ID int
	// MTU is the MTU of the link of the host, or 0 for one that the host
	// does not give.
	MTU int

	mu     sync.Mutex
	now    time.Time
	events []pingEvent
	// opened and sent hold what the applet asked for.
	opened []applet.PingOptions
	sent   []PingRequest
	closed int
}

// PingRequest is a request that the applet sent.
type PingRequest struct {
	Dst netip.Addr
	Seq uint16
	// Port is the port of a packet of UDP, and 0 for a request of ICMP.
	Port int
	TTL  int
	Data []byte
	// At is the time of the request on the clock of the network.
	At time.Time
}

// PingReply is one answer of a [PingNet], which comes after After.
type PingReply struct {
	After  time.Duration
	Answer applet.PingAnswer
}

// pingEvent is an answer that is on its way, or an act of the test.
type pingEvent struct {
	at     time.Time
	answer applet.PingAnswer
	do     func()
}

// NewPingNet returns a network whose clock starts at start.
func NewPingNet(start time.Time) *PingNet {
	return &PingNet{now: start, Local: netip.MustParseAddr("192.0.2.1"), ID: 1234}
}

// Now returns the time of the clock of the network.
func (n *PingNet) Now() time.Time {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.now
}

// Sleep moves the clock by d.
func (n *PingNet) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.now = n.now.Add(d)
	return nil
}

// At calls do at the time after after the time of now, while the applet
// waits for an answer. do ends that wait, as a signal or a key does. The
// wait goes on only when the applet does not end it within a second.
func (n *PingNet) At(after time.Duration, do func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.add(pingEvent{at: n.now.Add(after), do: do})
}

// add puts the event e in its place. An event comes after those of the same
// time.
func (n *PingNet) add(e pingEvent) {
	i := len(n.events)
	for i > 0 && n.events[i-1].at.After(e.at) {
		i--
	}
	n.events = slices.Insert(n.events, i, e)
}

// Sent returns the requests that the applet sent.
func (n *PingNet) Sent() []PingRequest {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.sent)
}

// Opened returns the options of each socket that the applet opened, and how
// many of them it closed.
func (n *PingNet) Opened() (opened []applet.PingOptions, closed int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.opened), n.closed
}

// OpenPing opens a socket of the network.
func (n *PingNet) OpenPing(_ context.Context, o applet.PingOptions) (*applet.PingSocket, error) {
	if n.RefuseOpen != nil {
		if err := n.RefuseOpen(o); err != nil {
			return nil, err
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.opened = append(n.opened, o)
	local := n.Local
	if o.Source.IsValid() {
		local = o.Source
	}
	id := n.ID
	if o.ID != 0 {
		id = o.ID
	}
	return &applet.PingSocket{PingConn: &pingConn{n: n, dst: o.Dst}, Local: local, ID: id, MTU: n.MTU}, nil
}

// OpenPath opens a socket of UDP of the network, as Linux does.
func (n *PingNet) OpenPath(ctx context.Context, o applet.PingOptions, port int) (*applet.PingSocket, error) {
	s, err := n.OpenPing(ctx, o)
	if err != nil {
		return nil, err
	}
	s.PingConn.(*pingConn).port = port
	return &applet.PingSocket{PingConn: s.PingConn}, nil
}

// pingConn is a socket of a [PingNet].
type pingConn struct {
	n   *PingNet
	dst netip.Addr
	// port is the port of the first packet of UDP, or 0 for ICMP.
	port   int
	closed bool
}

// Send sends a request, and puts its answers on their way.
func (c *pingConn) Send(seq uint16, ttl int, data []byte) error {
	r := PingRequest{Dst: c.dst, Seq: seq, TTL: ttl, Data: slices.Clone(data), At: c.n.Now()}
	if c.port > 0 {
		r.Port = c.port + int(seq)
		if r.Port > math.MaxUint16 {
			return PingError("sendto", syscall.EINVAL)
		}
		if err := c.checkMTU(r); err != nil {
			return err
		}
	}
	c.n.mu.Lock()
	c.n.sent = append(c.n.sent, r)
	c.n.mu.Unlock()
	if c.n.RefuseSend != nil {
		if err := c.n.RefuseSend(r); err != nil {
			return err
		}
	}
	if c.n.Answer == nil {
		return nil
	}
	replies := c.n.Answer(r)
	c.n.mu.Lock()
	defer c.n.mu.Unlock()
	for _, p := range replies {
		p.Answer.RTT = p.After
		c.n.add(pingEvent{at: c.n.now.Add(p.After), answer: p.Answer})
	}
	return nil
}

// checkMTU returns the error of a packet of UDP that is larger than the MTU
// of the link, and puts what the kernel of Linux says about it on its way.
func (c *pingConn) checkMTU(r PingRequest) error {
	size := len(r.Data) + 28
	if c.dst.Is6() {
		size = len(r.Data) + 48
	}
	if c.n.MTU == 0 || size <= c.n.MTU {
		return nil
	}
	a := applet.PingAnswer{Kind: applet.PingUnreachable, Seq: r.Seq, TTL: -1, Info: uint32(c.n.MTU), RTT: -1}
	if c.dst.Is6() {
		// Linux names the packet for IPv6 only, so only that has a time.
		a.RTT = 0
	}
	c.n.mu.Lock()
	defer c.n.mu.Unlock()
	c.n.add(pingEvent{at: c.n.now, answer: a})
	return PingError("sendto", syscall.EMSGSIZE)
}

// eventWait is how long an act of the test has to end the wait.
const eventWait = time.Second

// Receive moves the clock to the next event, or by d.
func (c *pingConn) Receive(ctx context.Context, d time.Duration) (applet.PingAnswer, bool, error) {
	n := c.n
	n.mu.Lock()
	end := n.now.Add(d)
	n.mu.Unlock()
	for {
		if err := ctx.Err(); err != nil {
			return applet.PingAnswer{}, false, err
		}
		n.mu.Lock()
		if len(n.events) == 0 || d >= 0 && n.events[0].at.After(end) {
			if d < 0 {
				n.mu.Unlock()
				<-ctx.Done()
				return applet.PingAnswer{}, false, ctx.Err()
			}
			n.now = end
			n.mu.Unlock()
			return applet.PingAnswer{}, false, nil
		}
		e := n.events[0]
		n.events = n.events[1:]
		if e.at.After(n.now) {
			n.now = e.at
		}
		n.mu.Unlock()
		if e.do == nil {
			return e.answer, true, nil
		}
		e.do()
		select {
		case <-ctx.Done():
		case <-time.After(eventWait):
		}
	}
}

// Close closes the socket.
func (c *pingConn) Close() error {
	c.n.mu.Lock()
	defer c.n.mu.Unlock()
	if !c.closed {
		c.closed = true
		c.n.closed++
	}
	return nil
}

// PingError returns the error of the system call call that the part Pinger
// of a system gives.
func PingError(call string, err syscall.Errno) error {
	return os.NewSyscallError(call, err)
}

// Signals is the part Catcher of a test: Send gives the applet a signal.
type Signals struct {
	ch chan os.Signal
}

// NewSignals returns the signals of a test.
func NewSignals() *Signals {
	return &Signals{ch: make(chan os.Signal, 8)}
}

// Catch returns the channel of the signals.
func (s *Signals) Catch(...syscall.Signal) (<-chan os.Signal, func()) {
	return s.ch, func() {}
}

// Send sends the signal sig to the applet.
func (s *Signals) Send(sig syscall.Signal) {
	s.ch <- sig
}
