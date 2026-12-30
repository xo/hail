//go:build darwin || freebsd || netbsd || openbsd || dragonfly || (windows && !tinygo)

package applet

import (
	"math"
	"net"
	"net/netip"
)

// linkMTU returns the MTU of the interface with the address local, or 0 when
// no interface has it. The length in a header of IPv4 has 16 bits, so a link
// without a limit has the MTU 65535, as the loopback interface of Windows.
func linkMTU(local netip.Addr) int {
	ifs, err := net.Interfaces()
	if err != nil {
		return 0
	}
	for _, i := range ifs {
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || p.Addr().Unmap().WithZone("") != local.WithZone("") {
				continue
			}
			if i.MTU < 0 || i.MTU > math.MaxUint16 {
				return math.MaxUint16
			}
			return i.MTU
		}
	}
	return 0
}
