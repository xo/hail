package nmap

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
)

// system is the network of the host. Each probe waits in a task of its own.
type system struct {
	inv *applet.Invocation
	// answers holds the answers that the engine did not take yet. It has a
	// place for each socket, so that no task waits for the engine.
	answers chan answer
	tasks   sync.WaitGroup
}

// newSystem returns the network of the host of inv, for sockets probes at the
// same time.
func newSystem(inv *applet.Invocation, sockets int) *system {
	return &system{inv: inv, answers: make(chan answer, sockets)}
}

// errStopped is the error of a probe whose task ended before its answer came.
var errStopped = errors.New("the probe stopped")

// start sends a probe.
func (n *system) start(ctx context.Context, a answer, addr netip.Addr, p probe, wait time.Duration) {
	n.tasks.Add(1)
	applet.Go(func() {
		defer n.tasks.Done()
		a.out, a.err = failed, errStopped
		// The engine counts the answers, so one must come after a panic too.
		defer func() { n.answers <- a }()
		if p.echo {
			a.out, a.rtt, a.err = n.echo(ctx, addr, wait)
		} else {
			a.out, a.rtt, a.err = n.connect(ctx, addr, p.port, wait)
		}
		if ctx.Err() != nil {
			a.out = canceled
		}
	})
}

// next returns the next answer.
func (n *system) next(ctx context.Context, d time.Duration) (answer, bool) {
	select {
	case a := <-n.answers:
		return a, true
	default:
	}
	if d == 0 {
		return answer{}, false
	}
	if d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	select {
	case a := <-n.answers:
		return a, true
	case <-ctx.Done():
		return answer{}, false
	}
}

// connect connects to a port, and closes the connection at once.
func (n *system) connect(ctx context.Context, addr netip.Addr, port uint16, wait time.Duration) (outcome, time.Duration, error) {
	from := n.inv.Now()
	c, err := n.inv.SocketsOf().Dial(ctx, "tcp", "", net.JoinHostPort(addr.String(), strconv.Itoa(int(port))), wait)
	rtt := n.inv.Now().Sub(from)
	if err != nil {
		return outcomeOf(err), rtt, err
	}
	defer c.Close()
	// A connection to a port of this host can leave from the same port, and
	// so meet itself. Then no program listens there.
	if l, r := c.LocalAddr(), c.RemoteAddr(); l != nil && r != nil && l.String() == r.String() {
		return refused, rtt, nil
	}
	return opened, rtt, nil
}

// outcomeOf returns what the error err of a connection says about a port.
func outcomeOf(err error) outcome {
	var no syscall.Errno
	if errors.As(err, &no) {
		if o, ok := outcomes[no]; ok {
			return o
		}
	}
	var ne net.Error
	if errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return silent
	}
	return failed
}

// echo sends an echo request and waits for its reply.
func (n *system) echo(ctx context.Context, addr netip.Addr, wait time.Duration) (outcome, time.Duration, error) {
	from := n.inv.Now()
	sock, err := n.inv.PingerOf().OpenPing(ctx, applet.PingOptions{Dst: addr, Size: echoSize, Wait: wait})
	if err != nil {
		return echoError(err), -1, err
	}
	defer sock.Close()
	if err := sock.Send(1, 0, make([]byte, echoSize)); err != nil {
		return echoError(err), -1, err
	}
	for {
		left := wait - n.inv.Now().Sub(from)
		if left <= 0 {
			return silent, -1, nil
		}
		a, ok, err := sock.Receive(ctx, left)
		switch {
		case err != nil:
			return echoError(err), -1, err
		case !ok:
			return silent, -1, nil
		case a.Kind == applet.PingReply:
			return replied, a.RTT, nil
		case a.Kind == applet.PingUnreachable:
			return noHost, -1, nil
		}
	}
}

// echoSize is the number of bytes of data in an echo request, as ping sends.
const echoSize = 56

// echoError returns the outcome of an echo request that the system did not
// send. The connections to the ports still say whether the host is up, so an
// error that says nothing about the host counts as no answer.
func echoError(err error) outcome {
	o := outcomeOf(err)
	if o == busy && !noAddress(err) {
		return busy
	}
	var se *os.SyscallError
	if errors.Is(err, errors.ErrUnsupported) || errors.As(err, &se) && se.Syscall == "socket" {
		return noEcho
	}
	switch o {
	case noHost, noNet, prohibited:
		return o
	}
	return silent
}
