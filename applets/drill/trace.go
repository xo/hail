//go:build !tinygo && !js && !wasip1

package drill

import (
	"net/netip"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/dnsclient"
)

// The bounds of a trace.
const (
	// maxServers bounds the servers of one zone.
	maxServers = 16
	// maxResolved bounds the names of servers that drill looks up for a zone.
	maxResolved = 4
)

// follow asks for the name n from the servers of the root down.
func (d *drill) follow(n dnsclient.Name) (int, error) {
	local := d.servers
	at, err := d.rootServers(local)
	if err != nil {
		return 0, err
	}
	r, err := d.ask(at, d.query(dnsclient.Root, dnsclient.TypeNS, d.flags&^dnsclient.FlagRD))
	if err != nil {
		return 0, sendError(err)
	}
	d.step(r.m.Answer)
	if found := d.addresses(local, r.m, dnsclient.Set(r.m.Answer, dnsclient.Root, dnsclient.TypeNS)); len(found) > 0 {
		at = found
	}
	zone := dnsclient.Root
	for {
		r, err := d.ask(at, d.query(n, d.typ, d.flags&^dnsclient.FlagRD))
		if err != nil {
			return 0, sendError(err)
		}
		next, ok := referral(r.m, zone, n)
		if !ok {
			d.step(r.m.Answer)
			d.step(r.m.Authority)
			return 0, nil
		}
		set := dnsclient.Set(r.m.Authority, next, dnsclient.TypeNS)
		d.step(set)
		if at = d.addresses(local, r.m, set); len(at) == 0 {
			return 0, fatalf("Error: no address for the servers of %s", next.LDNS())
		}
		zone = next
		if err := d.out.Flush(); err != nil {
			return 0, err
		}
	}
}

// step prints the records of a step of a trace, and nothing for -Q.
func (d *drill) step(rs []dnsclient.Record) {
	if d.verbose != quiet {
		d.records(rs)
	}
}

// referral returns the zone that the answer m sends the question for n to. The
// zone lies below the zone that answered, so a trace has an end.
func referral(m *dnsclient.Message, zone, n dnsclient.Name) (dnsclient.Name, bool) {
	if len(m.Answer) > 0 || m.Rcode() != dnsclient.RcodeSuccess {
		return "", false
	}
	for i := range m.Authority {
		r := &m.Authority[i]
		if r.Type == dnsclient.TypeNS && n.Within(r.Name) && r.Name.Within(zone) && !r.Name.Equal(zone) {
			return r.Name, true
		}
	}
	return "", false
}

// addresses returns the addresses of the servers that the records set name.
// They come from the message m, or from the servers local.
func (d *drill) addresses(local []netip.Addr, m *dnsclient.Message, set []dnsclient.Record) []netip.Addr {
	var out []netip.Addr
	var left []dnsclient.Name
	for i := range set {
		host, ok := set[i].Target()
		if !ok {
			continue
		}
		found := d.hostAddresses(m.Additional, host)
		if len(found) == 0 {
			left = append(left, host)
		}
		out = append(out, found...)
	}
	for i := 0; i < len(left) && i < maxResolved && len(out) == 0; i++ {
		for _, t := range []uint16{dnsclient.TypeA, dnsclient.TypeAAAA} {
			if d.family == 6 && t == dnsclient.TypeA || d.family == 4 && t == dnsclient.TypeAAAA {
				continue
			}
			if r, err := d.ask(local, plain(left[i], t)); err == nil {
				out = append(out, d.hostAddresses(r.m.Answer, "")...)
			}
		}
	}
	return out[:min(len(out), maxServers)]
}

// plain returns a query for the type t at the name n that asks a server of the
// system to do the work.
func plain(n dnsclient.Name, t uint16) *dnsclient.Query {
	return &dnsclient.Query{
		ID: dnsclient.RandomID(), Flags: dnsclient.FlagRD,
		Question: &dnsclient.Question{Name: n, Type: t, Class: dnsclient.ClassIN},
	}
}

// hostAddresses returns the addresses in rs of host, or of every name when
// host is empty.
func (d *drill) hostAddresses(rs []dnsclient.Record, host dnsclient.Name) []netip.Addr {
	var out []netip.Addr
	for i := range rs {
		r := &rs[i]
		if r.Type != dnsclient.TypeA && r.Type != dnsclient.TypeAAAA || host != "" && !r.Name.Equal(host) {
			continue
		}
		if a, ok := netip.AddrFromSlice(r.Data()); ok && (d.family == 0 || a.Is4() == (d.family == 4)) {
			out = append(out, a)
		}
	}
	return out
}

// rootServers returns the servers of the root, from the file of -r or from the
// servers local.
func (d *drill) rootServers(local []netip.Addr) ([]netip.Addr, error) {
	if d.hints == "" {
		r, err := d.ask(local, plain(dnsclient.Root, dnsclient.TypeNS))
		if err != nil {
			return nil, sendError(err)
		}
		out := d.addresses(local, r.m, dnsclient.Set(r.m.Answer, dnsclient.Root, dnsclient.TypeNS))
		if len(out) == 0 {
			return nil, fatalf("Warning: No root server information received\nError: cannot use local resolver")
		}
		return out, nil
	}
	b, err := d.readFile(d.hints)
	if err != nil {
		return nil, fatalf("Unable to open %s for reading: %s\nUnable to read root hints file %[1]s, aborting", d.hints, applet.ErrorText(err))
	}
	var out []netip.Addr
	for l := range strings.Lines(string(b)) {
		// A line holds a name, a time, a class, a type and the data.
		l, _, _ = strings.Cut(l, ";")
		f := strings.Fields(l)
		if len(f) < 3 || !strings.EqualFold(f[len(f)-2], "A") && !strings.EqualFold(f[len(f)-2], "AAAA") {
			continue
		}
		a, err := netip.ParseAddr(f[len(f)-1])
		if err == nil && a.Zone() == "" && (d.family == 0 || a.Is4() == (d.family == 4)) && len(out) < maxServers {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, fatalf("Error: %s names no address of a server of the root", d.hints)
	}
	return out, nil
}
