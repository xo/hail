//go:build darwin || freebsd || windows

package applet

import (
	"net"
	"net/netip"
)

// listMulticast returns the multicast groups of the links through the Go
// library.
func listMulticast() ([]GroupMember, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var groups []GroupMember
	for i := range links {
		addrs, err := links[i].MulticastAddrs()
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			ip, ok := a.(*net.IPAddr)
			if !ok {
				continue
			}
			if g, ok := netip.AddrFromSlice(ip.IP); ok {
				groups = append(groups, GroupMember{Link: links[i].Name, Group: g.Unmap()})
			}
		}
	}
	return groups, nil
}
