package applet

import "net/netip"

// NameServers gives the servers of DNS that the system asks, for dig, drill
// and nslookup. The part is nil on a system that names them in
// /etc/resolv.conf, and the applet reads that file.
type NameServers interface {
	// NameServers returns the addresses of the servers, in the order in
	// which the system asks them.
	NameServers() ([]netip.Addr, error)
}
