package sockets

import (
	"bufio"
	"context"
	"io"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
)

// The limits of the files that a Names reads.
const (
	maxNameFile = 16 << 20
	maxNameLine = 64 << 10
)

// Names finds the names of ports, protocols, hosts and links. It reads each
// file and asks for each host once.
type Names struct {
	inv *applet.Invocation

	// services holds the first name of each port, and last the last one.
	services  map[servicePort]string
	last      map[servicePort]string
	ports     map[serviceName]int
	protocols map[int]string
	hosts     map[netip.Addr]string
	links     map[int]string
	linksRead bool
	low, high int
}

// servicePort is a port of a protocol, and serviceName the name of one.
type servicePort struct {
	port  int
	proto string
}

type serviceName struct {
	name, proto string
}

// NewNames returns the names of the system of inv.
func NewNames(inv *applet.Invocation) *Names {
	return &Names{inv: inv, hosts: make(map[netip.Addr]string)}
}

// lines calls line with the words of each line of the file name, without
// what follows a #. A file that is not there has no lines.
func (n *Names) lines(name string, line func(words []string)) {
	f, err := n.inv.Open(name)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, maxNameFile))
	sc.Buffer(nil, maxNameLine)
	for sc.Scan() {
		text, _, _ := strings.Cut(sc.Text(), "#")
		if words := strings.Fields(text); len(words) > 1 {
			line(words)
		}
	}
}

// readServices reads /etc/services. The first line of a port gives its name.
func (n *Names) readServices() {
	if n.services != nil {
		return
	}
	n.services, n.last, n.ports = make(map[servicePort]string), make(map[servicePort]string), make(map[serviceName]int)
	n.lines("/etc/services", func(words []string) {
		num, proto, ok := strings.Cut(words[1], "/")
		port, err := strconv.ParseUint(num, 10, 16)
		if !ok || err != nil {
			return
		}
		key := servicePort{int(port), proto}
		for _, key := range []servicePort{key, {int(port), ""}} {
			if _, ok := n.services[key]; !ok {
				n.services[key] = words[0]
			}
		}
		n.last[key] = words[0]
		for i, name := range words {
			if i == 1 {
				continue
			}
			if _, ok := n.ports[serviceName{name, proto}]; !ok {
				n.ports[serviceName{name, proto}] = int(port)
			}
		}
	})
}

// Service returns the name of the port port of the protocol proto, such as
// "tcp", from /etc/services. An empty proto takes the first line with the
// port.
func (n *Names) Service(port int, proto string) (string, bool) {
	n.readServices()
	name, ok := n.services[servicePort{port, proto}]
	return Clean(name, false), ok
}

// LastService returns the name of the port port of the protocol proto from the
// last line of /etc/services with the port, as netstat takes it.
func (n *Names) LastService(port int, proto string) (string, bool) {
	n.readServices()
	name, ok := n.last[servicePort{port, proto}]
	return Clean(name, false), ok
}

// ServicePort returns the port of the service name of the protocol proto.
func (n *Names) ServicePort(name, proto string) (int, bool) {
	n.readServices()
	port, ok := n.ports[serviceName{name, proto}]
	return port, ok
}

// Protocol returns the name of the protocol number num, from /etc/protocols.
func (n *Names) Protocol(num int) (string, bool) {
	if n.protocols == nil {
		n.protocols = make(map[int]string)
		n.lines("/etc/protocols", func(words []string) {
			if v, err := strconv.ParseUint(words[1], 10, 16); err == nil {
				if _, ok := n.protocols[int(v)]; !ok {
					n.protocols[int(v)] = words[0]
				}
			}
		})
	}
	name, ok := n.protocols[num]
	return Clean(name, false), ok
}

// LocalPorts returns the range of the ports that Linux gives to a socket that
// asks for none, or the range of its documentation.
func (n *Names) LocalPorts() (low, high int) {
	if n.high != 0 {
		return n.low, n.high
	}
	n.low, n.high = 32768, 60999
	if n.inv.Host.Procs == nil {
		return n.low, n.high
	}
	b, err := n.inv.Host.Procs.ReadFile(0, "sys/net/ipv4/ip_local_port_range")
	if err != nil {
		return n.low, n.high
	}
	if f := strings.Fields(string(b)); len(f) == 2 {
		lo, err1 := strconv.ParseUint(f[0], 10, 16)
		hi, err2 := strconv.ParseUint(f[1], 10, 16)
		if err1 == nil && err2 == nil && hi > 0 {
			n.low, n.high = int(lo), int(hi)
		}
	}
	return n.low, n.high
}

// Host returns the name of the address a, from /etc/hosts or DNS. ok is false
// when it has none.
func (n *Names) Host(ctx context.Context, a netip.Addr) (name string, ok bool) {
	if name, ok = n.hosts[a]; ok {
		return name, name != ""
	}
	name, err := n.inv.LookupAddr(ctx, a.String())
	if err != nil {
		name = ""
	}
	n.hosts[a] = name
	return name, name != ""
}

// readLinks reads the links once. A system without the part NetConfig has no
// names of links.
func (n *Names) readLinks() {
	if n.linksRead {
		return
	}
	n.linksRead, n.links = true, make(map[int]string)
	objs, err := n.inv.NetConfigOf().Dump(applet.NetLinks, 0)
	if err != nil {
		return
	}
	for _, l := range objs.Links {
		n.links[l.Index] = l.Name
	}
}

// Link returns the name of the link with the index index, or if and the
// index.
func (n *Names) Link(index int) string {
	n.readLinks()
	if name, ok := n.links[index]; ok {
		return Clean(name, false)
	}
	return "if" + strconv.Itoa(index)
}

// LinkIndex returns the index of the link name.
func (n *Names) LinkIndex(name string) (int, bool) {
	n.readLinks()
	for index, s := range n.links {
		if s == name {
			return index, true
		}
	}
	return 0, false
}

// AddrText returns the text of the address a as inet_ntop of glibc writes it.
// An address of IPv6 that holds one of IPv4 in its last 4 bytes, after zeros,
// has that part with dots.
func AddrText(a netip.Addr) string {
	if a.Is6() && !a.Is4In6() {
		b := a.As16()
		if [12]byte(b[:12]) == [12]byte{} && (b[12] != 0 || b[13] != 0) {
			return "::" + netip.AddrFrom4([4]byte(b[12:])).String()
		}
	}
	return a.String()
}

// Clean returns s with ? for each byte that a terminal does not print (D82).
// With utf8Text, it keeps the printable characters of UTF-8.
func Clean(s string, utf8Text bool) string {
	ok := true
	for i := range len(s) {
		ok = ok && s[i] >= ' ' && s[i] < 0x7f
	}
	if ok {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := rune(s[i]), 1
		if r >= utf8.RuneSelf {
			if r, size = utf8.DecodeRuneInString(s[i:]); !utf8Text || size == 1 || !unicode.IsPrint(r) {
				b.WriteString(strings.Repeat("?", size))
				i += size
				continue
			}
		} else if r < ' ' || r == 0x7f {
			r = '?'
		}
		b.WriteRune(r)
		i += size
	}
	return b.String()
}
