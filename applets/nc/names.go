package nc

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// service is a line of /etc/services: a name, a port and a protocol.
type service struct {
	names []string
	port  int
	proto string
}

// readServices reads /etc/services once, through the files of the
// invocation. A system without the file has no names of ports.
func (n *nc) readServices() []service {
	if n.read {
		return n.services
	}
	n.read = true
	f, err := n.inv.Open("/etc/services")
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		num, proto, ok := strings.Cut(fields[1], "/")
		if !ok {
			continue
		}
		p, err := strconv.Atoi(num)
		if err != nil {
			continue
		}
		names := append([]string{fields[0]}, fields[2:]...)
		n.services = append(n.services, service{names: names, port: p, proto: proto})
	}
	return n.services
}

// serviceName returns the name of port in /etc/services for the protocol
// of nc, or "*".
func (n *nc) serviceName(port int) string {
	for _, s := range n.readServices() {
		if s.port == port && s.proto == n.proto() {
			return s.names[0]
		}
	}
	return "*"
}

// servicePort returns the port of the service name for the protocol of nc.
func (n *nc) servicePort(name string) (int, bool) {
	for _, s := range n.readServices() {
		if s.proto != n.proto() {
			continue
		}
		for _, x := range s.names {
			if x == name {
				return s.port, true
			}
		}
	}
	return 0, false
}

// port reads one port, a number from 1 to 65535 or the name of a service,
// as strtoport of netcat reads it.
func (n *nc) port(s string) (int, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	switch {
	case err == nil && v < 1:
		return 0, fmt.Errorf("port number too small: %s", s)
	case err == nil && v > 65535:
		return 0, fmt.Errorf("port number too large: %s", s)
	case err == nil:
		return int(v), nil
	case errors.Is(err, strconv.ErrRange):
		if strings.HasPrefix(s, "-") {
			return 0, fmt.Errorf("port number too small: %s", s)
		}
		return 0, fmt.Errorf("port number too large: %s", s)
	}
	if p, ok := n.servicePort(s); ok {
		return p, nil
	}
	return 0, fmt.Errorf("port number invalid: %s", s)
}

// ports reads a port or a range of ports, lo-hi, as build_ports of netcat
// reads it. A range starts with a digit. Its ends can come in either
// order.
func (n *nc) ports(s string) ([]int, error) {
	lo, hi, isRange := strings.Cut(s, "-")
	if !isRange || s == "" || s[0] < '0' || s[0] > '9' {
		p, err := n.port(s)
		if err != nil {
			return nil, err
		}
		return []int{p}, nil
	}
	h, err := n.port(hi)
	if err != nil {
		return nil, err
	}
	l, err := n.port(lo)
	if err != nil {
		return nil, err
	}
	if l > h {
		l, h = h, l
	}
	ports := make([]int, 0, h-l+1)
	for p := l; p <= h; p++ {
		ports = append(ports, p)
	}
	return ports, nil
}

// listenPort reads the port to listen on, which netcat hands to
// getaddrinfo: a number, where 0 asks the system for a port, or the name
// of a service.
func (n *nc) listenPort(s string) (int, error) {
	if v, err := strconv.ParseUint(s, 10, 16); err == nil {
		return int(v), nil
	}
	if p, ok := n.servicePort(s); ok {
		return p, nil
	}
	return 0, errors.New("getaddrinfo: Servname not supported for ai_socktype")
}

// lookup returns the addresses of host, as getaddrinfo of netcat finds
// them. With -n, host must be an address. port is only for the message.
func (n *nc) lookup(host, port string) ([]string, error) {
	fail := func(text string) error {
		return fmt.Errorf("getaddrinfo for host \"%s\" port %s: %s", host, port, text)
	}
	if a, err := netip.ParseAddr(host); err == nil {
		a = a.Unmap()
		if (n.o.family == "4" && !a.Is4()) || (n.o.family == "6" && !a.Is6()) {
			return nil, fail("Address family for hostname not supported")
		}
		return []string{a.String()}, nil
	}
	if n.o.numeric {
		return nil, fail("Name or service not known")
	}
	addrs, err := n.inv.ResolverOf().Lookup(n.ctx, "ip"+n.o.family, host)
	if err != nil || len(addrs) == 0 {
		return nil, fail("Name or service not known")
	}
	return addrs, nil
}

// hostPort returns the host and the port of addr for the lines of -v. The
// host is the name that /etc/hosts gives the address, unless -n is given,
// as getnameinfo of netcat finds it without DNS.
func (n *nc) hostPort(addr net.Addr) (string, string) {
	if addr == nil {
		return "", ""
	}
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String(), ""
	}
	a, err := netip.ParseAddr(host)
	if err != nil || n.o.numeric || a.IsUnspecified() {
		return host, port
	}
	if name, ok := n.hostName(a.Unmap()); ok {
		return name, port
	}
	if a.IsLoopback() && (a.Unmap() == netip.AddrFrom4([4]byte{127, 0, 0, 1}) || a == netip.IPv6Loopback()) {
		// nss-myhostname and systemd-resolved name the loopback address
		// localhost when /etc/hosts does not.
		return "localhost", port
	}
	return host, port
}

// hostName returns the first name of the address a in /etc/hosts.
func (n *nc) hostName(a netip.Addr) (string, bool) {
	f, err := n.inv.Open("/etc/hosts")
	if err != nil {
		return "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if b, err := netip.ParseAddr(fields[0]); err == nil && b.Unmap() == a {
			return fields[1], true
		}
	}
	return "", false
}

// removeFile removes the file name of fsys, which is not a directory.
func removeFile(fsys fs.FS, name string) error {
	return vfs.Remove(fsys, name)
}
