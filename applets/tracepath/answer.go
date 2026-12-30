package tracepath

import (
	"context"
	"fmt"
	"net/netip"

	"github.com/xo/hail/applet"
)

// The types and the codes of the messages of ICMP that tracepath knows by
// name.
const (
	parameter4 = 12
	parameter6 = 4
	tooBig6    = 2

	portUnreachable4 = 3
	fragNeeded4      = 4
	portUnreachable6 = 4
)

// unreachable4 and unreachable6 hold the mark for each code of a
// destination that cannot be reached: N for its network, H for the host, A
// for a rule that forbids it, and P for the protocol.
var (
	unreachable4 = map[int]string{
		0: "!N", 1: "!H", 6: "!N", 9: "!N", 10: "!H", 11: "!N", 12: "!H", 13: "!H", 14: "!H", 15: "!H",
	}
	unreachable6 = map[int]string{0: "!N", 1: "!A", 2: "!H", 3: "!H", 5: "!A", 6: "!A", 7: "!P"}
)

// netErrors holds the text of the other codes of IPv4, as the C library
// words the errors that Linux makes of them.
var netErrors = map[int]string{
	2: "Protocol not available",
	5: "Operation not supported",
	7: "Host is down",
	8: "Machine is not on the network",
}

// answer handles the answer a while tracepath asks the router ttl hops
// away. It returns silent for an answer that says nothing about that
// router, such as a late one of the router before it.
func (t *tracer) answer(ctx context.Context, a applet.PingAnswer, ttl int) outcome {
	seq := int(a.Seq)
	if !a.From.IsValid() || seq >= len(t.ttls) || t.ttls[seq] != ttl {
		return silent
	}
	parameter := a.Kind == applet.PingOther && (!t.six && a.Type == parameter4 || t.six && a.Type == parameter6)
	if a.Kind == applet.PingOther && !parameter {
		// The packet went on after a redirect.
		return silent
	}
	if a.Kind == applet.PingReply && t.udp {
		// The host has a program on this port, and it answered.
		t.answered[seq] = true
		t.printf("%2d?: reply received 8)\n", ttl)
		return final
	}
	rtt, mark := a.RTT, ": "
	if rtt < 0 || t.answered[seq] {
		// The time of a second answer says nothing about the path.
		rtt, mark = -1, "?:"
	}
	t.answered[seq] = true
	t.printf("%2d%s %-51s%s", ttl, mark, t.name(ctx, a.From), timeOf(rtt))
	switch {
	case parameter:
		t.printf("!P\n")
		return final
	case a.Kind == applet.PingExceeded:
		if back := hopsBack(a.TTL); back > 0 && back != ttl {
			t.printf("asymm %2d ", back)
		}
		t.printf("\n")
		return answered
	case a.Kind == applet.PingReply:
		return t.reach(a, ttl)
	case !t.six && a.Code == fragNeeded4, t.six && a.Type == tooBig6:
		t.tooBig(ctx, a, ttl)
		return answered
	case !t.six && a.Code == portUnreachable4, t.six && a.Code == portUnreachable6:
		return t.reach(a, ttl)
	}
	marks := unreachable4
	if t.six {
		marks = unreachable6
	}
	if m, ok := marks[a.Code]; ok {
		t.printf("%s\n", m)
		return final
	}
	t.printf("\n")
	text, ok := netErrors[a.Code]
	if !ok || t.six {
		text = fmt.Sprintf("the message of ICMP with the type %d and the code %d", a.Type, a.Code)
	}
	t.inv.Errorf("NET ERROR: %s", text)
	return final
}

// reach writes that a packet came to the host.
func (t *tracer) reach(a applet.PingAnswer, ttl int) outcome {
	t.printf("reached\n")
	t.reached, t.hops, t.back = true, ttl, hopsBack(a.TTL)
	return final
}

// hopsBack returns the number of hops of an answer that came with the time
// to live ttl, or 0 when the system does not give it. A host starts with
// 64, 128 or 255.
func hopsBack(ttl int) int {
	switch {
	case ttl < 0:
		return 0
	case ttl <= 64:
		return 65 - ttl
	case ttl <= 128:
		return 129 - ttl
	}
	return 256 - ttl
}

// tooBig takes the MTU of the answer a. A router of before 1990 (RFC 1191)
// and Windows do not give it, and then tracepath finds it.
func (t *tracer) tooBig(ctx context.Context, a applet.PingAnswer, ttl int) {
	mtu := int(min(a.Info, largest))
	if mtu == 0 {
		mtu = t.search(ctx, ttl)
	}
	t.mtu = mtu
	t.printf("pmtu %d\n", mtu)
}

// search finds the largest packet that a router does not refuse. A packet
// with no answer in time counts as one that went on, because the router
// answers one that is too large.
func (t *tracer) search(ctx context.Context, ttl int) int {
	low := minimum4
	if t.six {
		low = minimum6
	}
	high := t.mtu
	for high-low > 1 && t.going(ctx) {
		size := low + (high-low)/2
		if t.refused(ctx, ttl, size) {
			high = size
		} else {
			low = size
		}
	}
	return min(low, t.mtu)
}

// refused sends a packet of the size size and reports whether a router says
// that it is too large.
func (t *tracer) refused(ctx context.Context, ttl, size int) bool {
	seq := len(t.ttls)
	if t.sendSize(ttl, size) != nil {
		return true
	}
	// The answer does not go to the output.
	t.answered[seq] = true
	end := t.inv.Now().Add(wait)
	for range maxAnswers {
		a, ok, err := t.sock.Receive(ctx, max(end.Sub(t.inv.Now()), 0))
		if err != nil || !ok {
			return false
		}
		if int(a.Seq) == seq && a.From.IsValid() {
			return a.Kind == applet.PingUnreachable && (!t.six && a.Code == fragNeeded4 || t.six && a.Type == tooBig6)
		}
	}
	return false
}

// name returns the address a as the output names it.
func (t *tracer) name(ctx context.Context, a netip.Addr) string {
	addr := a.String()
	if t.o.numeric && !t.o.both {
		return addr
	}
	name, ok := t.names[a]
	if !ok {
		var err error
		name, err = t.inv.LookupAddr(ctx, a.WithZone("").String())
		if err != nil || name == "" {
			name = "???"
		}
		if len(t.names) < maxNames && ctx.Err() == nil {
			t.names[a] = name
		}
	}
	switch {
	case t.o.numeric:
		return fmt.Sprintf("%s (%s)", addr, name)
	case t.o.both:
		return fmt.Sprintf("%s (%s)", name, addr)
	}
	return name
}
