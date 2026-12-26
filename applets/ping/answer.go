package ping

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// answer counts the answer a and writes its line.
func (p *pinger) answer(ctx context.Context, a applet.PingAnswer) {
	if a.Kind != applet.PingReply {
		p.failure(ctx, a)
		return
	}
	p.received++
	p.acknowledge(a.Seq)
	timed := p.timing && len(a.Data) >= stampSize && a.RTT >= 0
	if timed {
		p.time(a.RTT)
		if p.o.adaptive {
			p.adapt()
		}
	}
	repeat := p.got.has(a.Seq)
	if repeat {
		p.repeats++
		p.received--
	}
	p.got.add(a.Seq)
	if p.o.quiet {
		return
	}
	bell := ""
	if p.o.audible {
		bell = "\a"
	}
	if p.o.flood {
		p.printf("\b \b%s", bell)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d bytes from %s: icmp_seq=%d", len(a.Data)+headerSize, p.name(ctx, a.From), a.Seq)
	if p.o.verbose && p.o.id != 0 {
		fmt.Fprintf(&b, " ident=%d", p.sock.ID)
	}
	if a.TTL >= 0 {
		fmt.Fprintf(&b, " ttl=%d", a.TTL)
	}
	if len(a.Data) < p.o.size {
		p.stamp()
		p.printf("%s (truncated)\n", b.String())
		return
	}
	if timed {
		fmt.Fprintf(&b, " time=%s ms", p.rtt(a.RTT))
	}
	if repeat && (!p.limited || p.o.verbose) {
		b.WriteString(" (DUP!)")
	}
	b.WriteString(p.wrongData(a.Data))
	p.stamp()
	p.printf("%s%s\n", b.String(), bell)
}

// adapt sets the interval of -A from the average time of the answers, so
// that about one request is on its way.
func (p *pinger) adapt() {
	p.interval = time.Duration(p.average) * time.Microsecond
	if !p.root {
		p.interval = max(p.interval, minInterval)
	}
	p.interval = p.interval.Round(time.Millisecond)
}

// rtt returns the time d in milliseconds with three digits that count, or
// with three digits after the point with -3 and below ten milliseconds.
func (p *pinger) rtt(d time.Duration) string {
	n := int64(d / time.Microsecond)
	switch {
	case p.o.precise || n < 1000:
		return fmt.Sprintf("%d.%03d", n/1000, n%1000)
	case n >= 100000-50:
		return fmt.Sprintf("%d", (n+500)/1000)
	case n >= 10000-5:
		n = (n + 50) / 100
		return fmt.Sprintf("%d.%d", n/10, n%10)
	}
	n = (n + 5) / 10
	return fmt.Sprintf("%d.%02d", n/100, n%100)
}

// wrongData returns the text that shows the first byte of the data b that is
// not the one that ping sent, and all of the data after it.
func (p *pinger) wrongData(b []byte) string {
	for i := stampSize; i < p.o.size; i++ {
		if b[i] == p.data[i] {
			continue
		}
		var s strings.Builder
		fmt.Fprintf(&s, "\nwrong data byte #%d should be 0x%x but was 0x%x", i, p.data[i], b[i])
		for j := stampSize; j < p.o.size; j++ {
			if j%32 == stampSize {
				fmt.Fprintf(&s, "\n#%d\t", j)
			}
			fmt.Fprintf(&s, "%x ", b[j])
		}
		return s.String()
	}
	return ""
}

// failure counts and writes an answer that is no reply. A redirect counts as
// an error too, as it does in iputils on a socket of datagrams.
func (p *pinger) failure(ctx context.Context, a applet.PingAnswer) {
	p.errors++
	p.acknowledge(a.Seq)
	switch {
	case p.o.quiet:
		return
	case p.o.flood:
		p.printf("\bE")
		return
	}
	text := errorText6(a)
	if p.dst.Is4() {
		text = errorText4(a)
	}
	name := p.name(ctx, a.From)
	p.stamp()
	p.printf("From %s icmp_seq=%d %s\n", name, a.Seq, text)
}

// stamp writes the time of -D.
func (p *pinger) stamp() {
	if p.o.stamps {
		now := p.inv.Now()
		p.printf("[%d.%06d] ", now.Unix(), now.Nanosecond()/1000)
	}
}

// maxNames is the most names that ping keeps.
const maxNames = 1024

// name returns the address a as the output names it: with its name in DNS
// first, unless -n is given.
func (p *pinger) name(ctx context.Context, a netip.Addr) string {
	if s, ok := p.names[a]; ok {
		return s
	}
	text := a.String()
	if !p.o.numeric {
		if name, err := p.inv.LookupAddr(ctx, a.WithZone("").String()); err == nil && name != "" {
			text = fmt.Sprintf("%s (%s)", name, text)
		}
	}
	if len(p.names) < maxNames && ctx.Err() == nil {
		p.names[a] = text
	}
	return text
}

// The types of ICMP that errorText4 names.
const (
	unreachable = 3
	quench      = 4
	redirect    = 5
	exceeded    = 11
	parameter   = 12

	unreachable6 = 1
	tooBig6      = 2
	exceeded6    = 3
	parameter6   = 4
)

// unreachable4 holds the text of each code of a destination of IPv4 that
// cannot be reached.
var unreachable4 = [...]string{
	"Destination Net Unreachable",
	"Destination Host Unreachable",
	"Destination Protocol Unreachable",
	"Destination Port Unreachable",
	"Frag needed and DF set (mtu = %d)",
	"Source Route Failed",
	"Destination Net Unknown",
	"Destination Host Unknown",
	"Source Host Isolated",
	"Destination Net Prohibited",
	"Destination Host Prohibited",
	"Destination Net Unreachable for Type of Service",
	"Destination Host Unreachable for Type of Service",
	"Packet filtered",
	"Precedence Violation",
	"Precedence Cutoff",
}

// errorText4 returns the text of the message a of ICMP.
func errorText4(a applet.PingAnswer) string {
	switch {
	case a.Type == unreachable && a.Code == 4:
		return fmt.Sprintf(unreachable4[4], a.Info)
	case a.Type == unreachable && a.Code < len(unreachable4):
		return unreachable4[a.Code]
	case a.Type == unreachable:
		return fmt.Sprintf("Dest Unreachable, Bad Code: %d", a.Code)
	case a.Type == exceeded && a.Code == 0:
		return "Time to live exceeded"
	case a.Type == exceeded && a.Code == 1:
		return "Frag reassembly time exceeded"
	case a.Type == exceeded:
		return fmt.Sprintf("Time exceeded, Bad Code: %d", a.Code)
	case a.Type == parameter:
		return fmt.Sprintf("Parameter problem: pointer = %d", a.Info)
	case a.Type == quench:
		return "Source Quench"
	case a.Type == redirect:
		text := fmt.Sprintf("Redirect, Bad Code: %d", a.Code)
		if names := [...]string{"Network", "Host", "Type of Service and Network", "Type of Service and Host"}; a.Code < len(names) {
			text = "Redirect " + names[a.Code]
		}
		if a.NextHop.IsValid() {
			text += fmt.Sprintf("(New nexthop: %s)", a.NextHop)
		}
		return text
	}
	return fmt.Sprintf("Bad ICMP type: %d", a.Type)
}

// errorText6 returns the text of the message a of ICMPv6.
func errorText6(a applet.PingAnswer) string {
	code := func(names []string, other string) string {
		if a.Code < len(names) {
			return names[a.Code]
		}
		return fmt.Sprintf(other, a.Code)
	}
	switch a.Type {
	case unreachable6:
		return "Destination unreachable: " + code([]string{
			"No route", "Administratively prohibited", "Beyond scope of source address", "Address unreachable",
			"Port unreachable", "Source address failed ingress/egress policy", "Reject route to destination",
		}, "Unknown code %d")
	case tooBig6:
		return fmt.Sprintf("Packet too big: mtu=%d", a.Info)
	case exceeded6:
		return "Time exceeded: " + code([]string{"Hop limit", "Defragmentation failure"}, "code %d")
	case parameter6:
		return "Parameter problem: " + code([]string{"Wrong header field ", "Unknown header ", "Unknown option "}, "code %d ") +
			fmt.Sprintf("at %d", a.Info)
	}
	return fmt.Sprintf("unknown icmp type: %d", a.Type)
}
