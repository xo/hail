//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// The functions of this file are the parts that dig and nslookup share.

// Resolve returns the addresses of the server s, which the resolver of the
// host knows. family is 4 or 6, or 0 for both. The error has the text of BIND.
func Resolve(ctx context.Context, inv *applet.Invocation, s string, family int) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		if family == 4 && a.Is6() {
			return nil, errors.New("address family not supported")
		}
		// An address of IPv4 with -6 fails later, as dig does it.
		return []netip.Addr{a}, nil
	}
	if s == "" {
		return nil, errors.New("not found")
	}
	network := "ip"
	if family != 0 {
		network += strconv.Itoa(family)
	}
	hosts, err := inv.ResolverOf().Lookup(ctx, network, s)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, err
	}
	var out []netip.Addr
	for _, h := range hosts {
		if a, err := netip.ParseAddr(h); err == nil {
			out = append(out, a.Unmap())
		}
	}
	var de *net.DNSError
	if err != nil && !(errors.As(err, &de) && de.IsNotFound) {
		return nil, errors.New("failure")
	}
	if len(out) == 0 {
		return nil, errors.New("not found")
	}
	return out, nil
}

// OrLocal returns the servers of c, or the host itself when c has none.
func (c *Conf) OrLocal() []netip.Addr {
	if len(c.Servers) > 0 {
		return c.Servers
	}
	return []netip.Addr{netip.IPv6Loopback(), netip.AddrFrom4([4]byte{127, 0, 0, 1})}
}

// WantsIDN reports whether the environment lets a program turn a name with
// other letters into its form of ASCII.
func WantsIDN(inv *applet.Invocation) bool {
	_, off := inv.Env.Lookup("IDN_DISABLE")
	return !off
}

// ParseTyped is [ParseName] for a name of a command line. With idn it turns
// other letters into the form of ASCII first.
func ParseTyped(s string, idn bool) (n Name, absolute bool, err error) {
	if idn {
		if a, err := ASCIIName(s); err == nil {
			s = a
		}
	}
	return ParseName(s)
}

// WithDomains returns the names to ask for n: n in each of the domains, and
// then n. The error has the text of BIND.
func WithDomains(n Name, domains []string, idn bool) ([]Name, error) {
	var out []Name
	for _, s := range domains {
		suffix, _, err := ParseTyped(s, idn)
		if err != nil {
			return nil, fmt.Errorf("'%s' is not in legal name syntax (%s)", Printable(s), NameFault(err))
		}
		// A name that is too long with a domain is not asked with it.
		if full, err := n.Join(suffix); err == nil {
			out = append(out, full)
		}
	}
	return append(out, n), nil
}

// BadPacketText returns what dig and nslookup print for the message b, which
// they cannot read for the reason err.
func BadPacketText(b []byte, err error) string {
	var s strings.Builder
	fmt.Fprintf(&s, ";; Got bad packet: %s\n%d bytes\n", FaultText(err), len(b))
	for i := 0; i < len(b); i += 16 {
		row := b[i:min(i+16, len(b))]
		var h, a strings.Builder
		for _, c := range row {
			h.WriteString(hex.EncodeToString([]byte{c}) + " ")
			if c <= ' ' || c > '~' {
				c = '.'
			}
			a.WriteByte(c)
		}
		fmt.Fprintf(&s, "%-57s%s\n", h.String(), a.String())
	}
	return s.String()
}
