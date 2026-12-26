package mtr

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

const (
	// noInfo is the value of options.info when mtr shows no field of the
	// owner of an address.
	noInfo = -1
	// networkInfo is the field of -z, the number of the network.
	networkInfo = 0
	// maxInfo is the most characters of a field, with the letters AS.
	maxInfo = 31
	// infoWait is how long mtr waits for the owner of an address.
	infoWait = 10 * time.Second
	// provider4 and provider6 are the zones of DNS that mtr asks. Both
	// belong to the company Team Cymru.
	provider4, provider6 = "origin.asn.cymru.com", "origin6.asn.cymru.com"
)

// infos holds the fields of an answer, in the order in which they come, with
// the width of the column of each one.
var infos = []struct {
	about string
	width int
}{
	{"the number of the network", 14},
	{"the prefix of the network", 19},
	{"the country of the network", 4},
	{"the registry that gave the prefix", 8},
	{"the date when it gave the prefix", 11},
}

// showsInfo reports whether the output shows the field of -y. The other
// forms have no place for it, so mtr asks for nothing then, as the
// reference does.
func (o *options) showsInfo() bool {
	switch o.output {
	case outScreen, outReport:
		return o.info != noInfo
	case outJSON, outCSV:
		return o.info == networkInfo
	}
	return false
}

// infoKey returns the address that stands for a in the lookups. The service
// knows the first 64 bits of an address of IPv6 only, so mtr does not send
// the others.
func infoKey(a netip.Addr) netip.Addr {
	if a.Is4() {
		return a
	}
	p, err := a.Prefix(64)
	if err != nil {
		return a
	}
	return p.Addr()
}

// infoName returns the name in DNS that holds the owner of the address a.
func (o *options) infoName(a netip.Addr) string {
	raw := a.AsSlice()
	var b strings.Builder
	if a.Is4() {
		for i := len(raw) - 1; i >= 0; i-- {
			fmt.Fprintf(&b, "%d.", raw[i])
		}
		return b.String() + o.provider4 + "."
	}
	for i := 7; i >= 0; i-- {
		fmt.Fprintf(&b, "%x.%x.", raw[i]&0xf, raw[i]>>4)
	}
	return b.String() + o.provider6 + "."
}

// newInfo returns the lookups of the owners of addresses. They send nothing
// before the first call of ask.
func (t *tracer) newInfo() *names {
	return &names{wake: t.wake, found: make(map[netip.Addr]string), limit: infoWait, look: func(ctx context.Context, a netip.Addr) (string, error) {
		texts, err := t.inv.LookupTXT(ctx, t.o.infoName(a))
		if err != nil {
			return "", err
		}
		if len(texts) == 0 {
			return "", errors.New("no record")
		}
		return texts[0], nil
	}}
}

// askInfo looks for the owner of a, when the output shows it.
func (t *tracer) askInfo(ctx context.Context, a netip.Addr) {
	if t.o.showsInfo() {
		t.info.ask(ctx, infoKey(a))
	}
}

// showInfo makes the screen show the field n, or noInfo. It looks for the
// owner of each address that mtr knows.
func (t *tracer) showInfo(ctx context.Context, n int) {
	if !canInfo(t.inv) {
		return
	}
	t.o.info = n
	for i := range t.hops {
		for _, a := range t.hops[i].addrs {
			t.askInfo(ctx, a)
		}
	}
}

// canInfo reports whether the host can look for the owner of an address.
func canInfo(inv *applet.Invocation) bool {
	_, ok := inv.ResolverOf().(applet.TXTResolver)
	return ok
}

// infoText returns the field of -y of the address a, which is ??? when mtr
// does not know it.
func (t *tracer) infoText(a netip.Addr) string {
	s := "???"
	if a.IsValid() {
		if v, ok := infoField(t.info.get(infoKey(a)), t.o.info); ok {
			s = v
		}
	}
	if t.o.info == networkInfo {
		s = "AS" + s
	}
	return s[:min(len(s), maxInfo)]
}

// infoField returns the field n of the answer text, whose fields have the
// character | between them. An answer with one field can only be a number.
func infoField(text string, n int) (string, bool) {
	fields := strings.Split(text, "|")
	if n >= len(fields) || len(fields) == 1 && (text == "" || strings.Trim(text, "0123456789 ") != "") {
		return "", false
	}
	return strings.TrimSpace(fields[n]), true
}

// infoCell returns the field of -y of the address a as a column, or "" when
// mtr shows none.
func (t *tracer) infoCell(a netip.Addr) string {
	if t.o.info == noInfo {
		return ""
	}
	return fmt.Sprintf("%-*s", infos[t.o.info].width, t.infoText(a))
}

// provider returns the zone of DNS that mtr asks about the addresses on the
// way to the host.
func (t *tracer) provider() string {
	if t.dst.Is6() {
		return applet.SafeName(t.o.provider6)
	}
	return applet.SafeName(t.o.provider4)
}
