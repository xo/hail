package whois

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// The limits of one query. A server can send without end, or send a byte
// from time to time.
const (
	// dialTimeout is the longest wait for a connection to one address.
	dialTimeout = 30 * time.Second
	// idleTimeout is the longest wait for more of an answer. The reference
	// waits 60 seconds in all.
	idleTimeout = 60 * time.Second
	// maxTime is the longest time of a whole answer, and maxAnswer is its
	// largest size in bytes.
	maxTime   = 10 * time.Minute
	maxAnswer = 256 << 20
	// maxAddrs is the number of addresses of a server that the client tries.
	maxAddrs = 8
	// chunk is the longest piece of a line that the client holds.
	chunk = 64 * 1024
)

// answer holds what an answer says about other servers.
type answer struct {
	// refer and whois are the values of the lines of whois.iana.org.
	refer, whois string
	// referral is the value of the line ReferralServer of ARIN.
	referral string
	// registrar is the server of the registrar of a domain.
	registrar string
	// registrant is true when the answer has data of the registrant, so
	// that the registrar has no more to say.
	registrant bool
	// record is true when whois.iana.org has a record of the object.
	record bool
}

// read takes what line says about other servers. The first value counts.
func (a *answer) read(line string) {
	key, val, ok := strings.Cut(line, ":")
	val = strings.TrimSpace(val)
	if !ok || val == "" {
		return
	}
	set := func(p *string) {
		if *p == "" {
			*p = val
		}
	}
	switch key = strings.ToLower(strings.TrimSpace(key)); key {
	case "refer":
		set(&a.refer)
	case "whois":
		set(&a.whois)
	case "referralserver":
		set(&a.referral)
	case "registrar whois server":
		set(&a.registrar)
	case "domain", "inetnum", "inet6num", "as-block":
		a.record = true
	default:
		if strings.HasPrefix(key, "registrant ") {
			a.registrant = true
		}
	}
}

// show asks the server r about object, and writes the answer.
func (c *client) show(ctx context.Context, r server, object string) (*answer, error) {
	flags := c.o.flags
	if r.first {
		flags = nil
	}
	q, warn := line(r, object, flags)
	if warn {
		c.printf(warning)
	}
	hidden := false
	return c.ask(ctx, r, q, func(line string, end bool) {
		if hidden {
			return
		}
		c.writeLine(line, end)
		// ICANN sets this line for the end of a record of a domain. Only
		// legal text follows it.
		hidden = c.o.hide && strings.HasPrefix(strings.TrimSpace(line), ">>> Last update of ")
	})
}

// writeLine writes a line of an answer to the standard output. end is false
// for a piece of a line that goes on.
func (c *client) writeLine(line string, end bool) {
	if c.term {
		line = visible(line)
	}
	_, _ = c.out.WriteString(line)
	if end {
		_ = c.out.WriteByte('\n')
	}
}

// ask sends the query q to the server r, and gives each line of the answer
// to each. A line has no end of line. A line that is longer than chunk comes
// in pieces, and end is true for the last one.
func (c *client) ask(ctx context.Context, r server, q string, each func(line string, end bool)) (*answer, error) {
	c.printQuery(r, q)
	// The user sees what the client does while it waits.
	if err := c.out.Flush(); err != nil {
		return nil, &errWrite{err}
	}
	conn, err := c.dial(ctx, r)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	end := c.inv.Now().Add(maxTime)
	_ = conn.SetWriteDeadline(c.inv.Now().Add(idleTimeout))
	if _, err := io.WriteString(conn, q+"\r\n"); err != nil {
		return nil, netError("write", err)
	}
	ans := &answer{}
	in := bufio.NewReaderSize(&timedReader{conn: conn, inv: c.inv, end: end, left: maxAnswer}, chunk)
	inside := false // in a line whose first pieces are out
	for {
		b, err := in.ReadSlice('\n')
		more := errors.Is(err, bufio.ErrBufferFull)
		if len(b) > 0 || inside && !more {
			line := string(b)
			if !more {
				line = strings.TrimRight(line, "\r\n")
			}
			if !inside {
				ans.read(line)
			}
			each(line, !more)
			inside = more
		}
		switch {
		case err == nil, more:
		case ctx.Err() != nil:
			// The end of ctx closes the connection, which can look like the
			// end of the answer.
			return nil, ctx.Err()
		case errors.Is(err, io.EOF):
			return ans, nil
		default:
			return nil, netError("read", err)
		}
		if in.Buffered() == 0 {
			if err := c.out.Flush(); err != nil {
				return nil, &errWrite{err}
			}
		}
	}
}

// timedReader reads an answer, with a limit for each wait, for the time and
// for the size.
type timedReader struct {
	conn net.Conn
	inv  *applet.Invocation
	end  time.Time
	left int
}

func (r *timedReader) Read(p []byte) (int, error) {
	now := r.inv.Now()
	if !now.Before(r.end) {
		return 0, errTimeout
	}
	if r.left <= 0 {
		return 0, &errStatus{exitNetwork, fmt.Sprintf("The answer is larger than %d MB.", maxAnswer>>20)}
	}
	wait := now.Add(idleTimeout)
	if wait.After(r.end) {
		wait = r.end
	}
	_ = r.conn.SetReadDeadline(wait)
	n, err := r.conn.Read(p[:min(len(p), r.left)])
	r.left -= n
	return n, err
}

// errTimeout is the error of a server that does not answer in time.
var errTimeout = &errStatus{exitNetwork, "Timeout."}

// netError returns the error err of the step op with the text of the
// reference, such as "connect: Connection refused".
func netError(op string, err error) error {
	var se *errStatus
	if errors.As(err, &se) {
		return err
	}
	var ne net.Error
	if op != "connect" && errors.As(err, &ne) && ne.Timeout() {
		return errTimeout
	}
	text := applet.ErrorText(err)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		text = "Connection timed out"
	case errors.Is(err, errors.ErrUnsupported):
		text = "Operation not supported"
	}
	return &errStatus{exitNetwork, op + ": " + text}
}

// dial connects to the server r. It looks up the name itself and connects to
// the addresses that it checked, so that a second lookup cannot give another
// address.
func (c *client) dial(ctx context.Context, r server) (net.Conn, error) {
	port, err := strconv.ParseUint(r.port, 10, 16)
	if err != nil {
		return nil, &errStatus{exitNetwork, "getaddrinfo(" + r.host + "): Servname not supported for ai_socktype"}
	}
	addrs, err := c.addresses(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, a := range addrs[:min(len(addrs), maxAddrs)] {
		var conn net.Conn
		conn, err = c.inv.SocketsOf().Dial(ctx, "tcp", "", netip.AddrPortFrom(a, uint16(port)).String(), dialTimeout)
		if err == nil {
			c.private = !public(a)
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, netError("connect", err)
}

// addresses returns the addresses of the server r. When an answer named the
// server, it returns only addresses of the public internet, unless the
// server that answered is itself in a private network (D87).
func (c *client) addresses(ctx context.Context, r server) ([]netip.Addr, error) {
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(r.host); err == nil {
		addrs = append(addrs, a)
	} else {
		var names []string
		if r.host != "" {
			names, err = c.inv.ResolverOf().Lookup(ctx, "ip", r.host)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for _, s := range names {
			if a, err := netip.ParseAddr(s); err == nil {
				addrs = append(addrs, a)
			}
		}
		if len(addrs) == 0 {
			text := "Name or service not known"
			if errors.Is(err, errors.ErrUnsupported) {
				text = "Operation not supported"
			}
			return nil, &errStatus{exitNetwork, "getaddrinfo(" + r.host + "): " + text}
		}
	}
	if !r.referral || c.private {
		return addrs, nil
	}
	var open []netip.Addr
	for _, a := range addrs {
		if public(a) {
			open = append(open, a)
		}
	}
	if len(open) == 0 {
		return nil, &errStatus{exitNone, "whois: the referral to " + r.label() + " leads into a private network, so it is not followed"}
	}
	return open, nil
}

// public reports whether a is an address of a host on the public internet,
// and not one of this host, of a private network, of a link, of a provider
// (RFC 6598) or of a group. An address of IPv6 that holds one of IPv4, for
// NAT64 or 6to4, leads to the address that it holds.
func public(a netip.Addr) bool {
	a = a.Unmap()
	if a.Is6() {
		b := a.As16()
		switch {
		case netip.MustParsePrefix("64:ff9b::/96").Contains(a):
			return public(netip.AddrFrom4([4]byte(b[12:16])))
		case netip.MustParsePrefix("2002::/16").Contains(a):
			return public(netip.AddrFrom4([4]byte(b[2:6])))
		}
		// Every address of a host on the internet is in this block.
		return netip.MustParsePrefix("2000::/3").Contains(a)
	}
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4"} {
		if netip.MustParsePrefix(p).Contains(a) {
			return false
		}
	}
	return true
}
