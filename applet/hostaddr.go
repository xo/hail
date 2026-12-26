package applet

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// ParseHostAddr reads an address of IPv4 or IPv6. It takes the short and the
// other forms of IPv4 that inet_aton of C takes, such as 127.1 and
// 0x7f000001.
func ParseHostAddr(s string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap(), nil
	}
	parts := strings.Split(s, ".")
	bad := &net.AddrError{Err: "invalid address", Addr: s}
	if len(parts) > 4 {
		return netip.Addr{}, bad
	}
	var v uint64
	for i, part := range parts {
		// 0x starts a number of base 16, and 0 one of base 8.
		base, digits := 10, part
		if h, ok := strings.CutPrefix(strings.ToLower(part), "0x"); ok {
			base, digits = 16, h
		} else if len(part) > 1 && part[0] == '0' {
			base = 8
		}
		n, err := strconv.ParseUint(digits, base, 32)
		if err != nil {
			return netip.Addr{}, bad
		}
		// The last part fills all the bytes that are left.
		bits := 8
		if i == len(parts)-1 {
			bits = 8 * (4 - i)
		}
		if n >= 1<<bits {
			return netip.Addr{}, bad
		}
		v = v<<bits | n
	}
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), nil
}

// HostError is the text of an error of [Invocation.FindHost], as
// getaddrinfo of glibc words it.
type HostError string

// Error returns the text.
func (e HostError) Error() string { return string(e) }

// unknownHost is the error of a name that nothing knows.
const unknownHost = HostError("Name or service not known")

// FindHost finds the address of the host host, for ping and mtr. The host
// is an address or a name, and family is 4, 6 or 0 for either one. isName
// is true for a name. The address of every host, such as 0.0.0.0, stands
// for this host. The error is a [HostError].
func (inv *Invocation) FindHost(ctx context.Context, host string, family int) (a netip.Addr, isName bool, err error) {
	if a, err = ParseHostAddr(host); err == nil {
		if family == 4 && !a.Is4() || family == 6 && a.Is4() {
			return netip.Addr{}, false, HostError("Address family for hostname not supported")
		}
	} else {
		network := "ip"
		if family != 0 {
			network += strconv.Itoa(family)
		}
		if host == "" || strings.ContainsAny(host, " %") {
			return netip.Addr{}, true, unknownHost
		}
		isName = true
		addrs, err := inv.ResolverOf().Lookup(ctx, network, host)
		if err != nil || len(addrs) == 0 {
			return netip.Addr{}, true, lookupError(err)
		}
		if a, err = netip.ParseAddr(addrs[0]); err != nil {
			return netip.Addr{}, true, unknownHost
		}
		a = a.Unmap()
	}
	switch {
	case !a.IsUnspecified():
	case a.Is4():
		a = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	default:
		a = netip.IPv6Loopback()
	}
	return a, isName, nil
}

// lookupError returns the error that glibc gives for the error err of a
// lookup.
func lookupError(err error) HostError {
	var de *net.DNSError
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return "this system gives hail no names of hosts"
	case errors.As(err, &de) && !de.IsNotFound && (de.IsTimeout || de.IsTemporary):
		return "Temporary failure in name resolution"
	}
	return unknownHost
}
