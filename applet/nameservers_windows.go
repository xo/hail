package applet

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// systemNameServers returns the part NameServers of Windows, which has no
// /etc/resolv.conf.
func systemNameServers() NameServers {
	return windowsNameServers{}
}

type windowsNameServers struct{}

// NameServers returns the servers of each adapter that is up.
func (windowsNameServers) NameServers() ([]netip.Addr, error) {
	const flags = windows.GAA_FLAG_SKIP_UNICAST | windows.GAA_FLAG_SKIP_ANYCAST |
		windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_FRIENDLY_NAME
	// The first size is the one that Microsoft advises. The size can grow
	// between two calls, so the loop tries a few times.
	size := uint32(15000)
	var buf []byte
	err := error(windows.ERROR_BUFFER_OVERFLOW)
	for i := 0; i < 8 && errors.Is(err, windows.ERROR_BUFFER_OVERFLOW); i++ {
		buf = make([]byte, size)
		err = windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
	}
	if err != nil {
		return nil, fmt.Errorf("GetAdaptersAddresses: %w", err)
	}
	// Windows gives these addresses to an adapter that has no server.
	unset := netip.MustParsePrefix("fec0:0:0:ffff::/64")
	var out []netip.Addr
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		for s := a.FirstDnsServerAddress; s != nil; s = s.Next {
			ip, ok := netip.AddrFromSlice(s.Address.IP())
			if ip = ip.Unmap(); ok && !unset.Contains(ip) && !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	return out, nil
}
