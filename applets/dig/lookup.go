//go:build !tinygo && !js && !wasip1

package dig

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/rdata"

	"github.com/xo/hail/applets/internal/dnsclient"
)

// The defaults of dig.
const (
	defaultSize  = 1232
	defaultTries = 3
	udpTimeout   = 5 * time.Second
	tcpTimeout   = 10 * time.Second
	// maxReferrals bounds the steps of a trace.
	maxReferrals = 40
	// maxFile bounds what dig reads of a file of certificates.
	maxFile = 16 << 20
)

// server is a server to ask. name is the text that named it.
type server struct {
	addr netip.Addr
	name string
}

// lookup is a name to ask for, with its options.
type lookup struct {
	name     string
	greeting string
	servers  []server
	resolved int // the number of the addresses of the last @server

	typ, class        uint16
	typeSet, classSet bool
	serial            uint32

	// the query
	aa, ad, cd, ra, recurse, tc, z bool
	opcode                         int
	id                             uint16
	idSet, headerOnly, idn         bool

	// EDNS. The version is -1 without EDNS.
	edns, size, padding                       int
	ednsFlags                                 uint16
	options                                   []dnsclient.Option
	subnet, cookieData                        []byte
	dnssec, compact, nsid, expire, keepAlive  bool
	cookie, badCookie, ednsNeg                bool
	showBadCookie, showBadVers, seenBadCookie bool

	// the transport
	tcp, tcpSet, tls, http, get bool
	httpVia                     dnsclient.Transport
	path, hostname              string
	verify                      bool
	roots                       []byte

	// how to ask
	tries                                      int
	ignore, fail, bestEffort                   bool
	search, showSearch, trace, nsSearch, dns64 bool

	// the output
	question, answer, authority, additional bool
	comments, stats, qr, identify, usec     bool
	rrcomments                              int // 1 for on, -1 for off
	multiline, noCrypto, unknown            bool
	expandAAAA, noTTL, noClass, ttlUnits    bool
	oneSOA                                  bool
}

// newLookup returns the lookup with the defaults of dig.
func newLookup() lookup {
	return lookup{
		typ: dnsclient.TypeA, class: dnsclient.ClassIN,
		ad: true, recurse: true, idn: true,
		size: defaultSize, cookie: true, badCookie: true, ednsNeg: true,
		path: "/dns-query", tries: defaultTries, fail: true, bestEffort: true,
		question: true, answer: true, authority: true, additional: true,
		comments: true, stats: true,
	}
}

// clone returns a copy of l that shares nothing that changes.
func (l *lookup) clone() lookup {
	c := *l
	c.options = slices.Clip(c.options)
	return c
}

// quiet turns off every part of the output but the answers.
func (l *lookup) quiet() {
	l.question, l.authority, l.additional = false, false, false
	l.comments, l.stats, l.answer = false, false, true
	l.rrcomments = -1
}

// wantEDNS turns EDNS on for an option that needs it.
func (l *lookup) wantEDNS(on bool) {
	if on && l.edns < 0 {
		l.edns = 0
	}
}

// reply is an answer to a query.
type reply struct {
	m         *dnsclient.Message
	raw       []byte
	from      server
	via       dnsclient.Transport
	sent, got time.Time
}

// errNoReply says that no server gave an answer. dig has told it.
var errNoReply = errors.New("no servers could be reached")

// setupError is a fault of a connection before a query was sent.
type setupError struct {
	err error
}

func (e *setupError) Error() string { return e.err.Error() }

func (e *setupError) Unwrap() error { return e.err }

// lookup runs the lookup l.
func (d *dig) lookup(l *lookup) error {
	names, err := d.names(l)
	if err != nil {
		return err
	}
	if len(l.servers) == 0 {
		if l.servers, err = d.systemServers(); err != nil {
			return err
		}
	}
	d.status = 0
	for _, s := range l.servers {
		if !d.fits(s.addr) {
			d.printf(";; Skipping mapped address '::ffff:%s'\n;; No acceptable nameservers\n", s.addr)
			return nil
		}
	}
	switch {
	case l.trace:
		err = d.trace(l, names[len(names)-1])
	case l.nsSearch:
		err = d.nsSearch(l, names[len(names)-1])
	case l.dns64:
		err = d.dns64(l)
	case l.typ == dnsclient.TypeAXFR || l.typ == dnsclient.TypeIXFR:
		err = d.transfer(l, names[len(names)-1])
	default:
		for i, n := range names {
			var r *reply
			r, err = d.ask(l, l.servers, d.query(l, n, l.typ, l.recurse), l.via())
			if err != nil {
				break
			}
			last := i == len(names)-1
			if last || r.m.Rcode() != dnsclient.RcodeNXDomain || l.showSearch {
				d.message(l, r, false)
			}
			if r.m.Rcode() != dnsclient.RcodeNXDomain {
				break
			}
		}
	}
	switch {
	case errors.Is(err, errNoReply):
		d.status = statusNoReply
		return nil
	case errors.Is(err, errBadPacket):
		return nil
	}
	return err
}

// readFile reads a file of the command line.
func (d *dig) readFile(name string) ([]byte, error) {
	f, err := d.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFile))
}

// names returns the names to ask for, in order. More than one comes from the
// search list.
func (d *dig) names(l *lookup) ([]dnsclient.Name, error) {
	idn := l.idn && dnsclient.WantsIDN(d.inv)
	n, abs, err := dnsclient.ParseTyped(l.name, idn)
	if err != nil {
		return nil, fatalf(statusFatal, "'%s' is not a legal name (%s)", dnsclient.Printable(l.name), dnsclient.NameFault(err))
	}
	names := []dnsclient.Name{n}
	if abs || !l.search && d.domain == "" {
		return names, nil
	}
	c, err := d.config()
	if err != nil {
		return nil, err
	}
	ndots, search := c.Ndots, c.Search
	if d.ndots >= 0 {
		ndots = d.ndots
	}
	if d.domain != "" {
		search = []string{d.domain}
	}
	if strings.Count(l.name, ".") >= ndots {
		return names, nil
	}
	out, err := dnsclient.WithDomains(n, search, idn)
	if err != nil {
		return nil, fatalf(statusUsage, "%s", err)
	}
	return out, nil
}

// config returns what the system says about its servers.
func (d *dig) config() (*dnsclient.Conf, error) {
	if d.conf == nil {
		c, err := dnsclient.ReadConf(d.inv)
		if err != nil {
			return nil, fatalf(statusUsage, "%s", err)
		}
		d.conf = c
	}
	return d.conf, nil
}

// systemServers returns the servers of the system, or the host itself when it
// names none.
func (d *dig) systemServers() ([]server, error) {
	c, err := d.config()
	if err != nil {
		return nil, err
	}
	var out []server
	for _, a := range c.OrLocal() {
		if d.fits(a) {
			out = append(out, server{a, a.String()})
		}
	}
	if len(out) == 0 {
		return nil, fatalf(statusUsage, "no server of %s has an address of the family that you asked for", dnsclient.ConfPath)
	}
	return out, nil
}

// fits reports whether -4 and -6 allow the address a.
func (d *dig) fits(a netip.Addr) bool {
	return d.family == 0 || a.Is4() == (d.family == 4)
}

// resolve returns the addresses of the server s. Its error has the text of
// BIND.
func (d *dig) resolve(s string) ([]netip.Addr, error) {
	return dnsclient.Resolve(d.ctx, d.inv, s, d.family)
}

// via returns the transport of the lookup.
func (l *lookup) via() dnsclient.Transport {
	switch {
	case l.http:
		return l.httpVia
	case l.tls:
		return dnsclient.TLS
	case l.tcp, l.typ == dnsclient.TypeANY && !l.tcpSet, l.typ == dnsclient.TypeAXFR:
		return dnsclient.TCP
	}
	return dnsclient.UDP
}

// query returns the query for the type t at the name n.
func (d *dig) query(l *lookup, n dnsclient.Name, t uint16, recurse bool) *dnsclient.Query {
	q := &dnsclient.Query{ID: l.id}
	if !l.idSet {
		q.ID = dnsclient.RandomID()
	}
	q.Flags = uint16(l.opcode) << 11
	for _, f := range []struct {
		on  bool
		bit uint16
	}{
		{l.aa, dnsclient.FlagAA}, {l.tc, dnsclient.FlagTC}, {recurse, dnsclient.FlagRD},
		{l.ra, dnsclient.FlagRA}, {l.z, dnsclient.FlagZ}, {l.ad, dnsclient.FlagAD}, {l.cd, dnsclient.FlagCD},
	} {
		if f.on {
			q.Flags |= f.bit
		}
	}
	if !l.headerOnly {
		q.Question = &dnsclient.Question{Name: n, Type: t, Class: l.class}
	}
	if t == dnsclient.TypeIXFR {
		q.Authority = []dns.RR{&dns.SOA{
			Hdr: dns.Header{Name: n.String(), Class: l.class},
			SOA: rdata.SOA{Ns: ".", Mbox: ".", Serial: l.serial},
		}}
	}
	if l.edns < 0 {
		return q
	}
	e := &dnsclient.EDNS{Size: l.size, Version: l.edns, Flags: l.ednsFlags}
	if l.dnssec {
		e.Flags |= dnsclient.FlagDO
	}
	if l.compact {
		e.Flags |= dnsclient.FlagCO
	}
	add := func(on bool, code uint16, data []byte) {
		if on {
			e.Options = append(e.Options, dnsclient.Option{Code: code, Data: data})
		}
	}
	add(l.nsid, optNSID, nil)
	add(l.subnet != nil, optSubnet, l.subnet)
	if l.cookie {
		c := l.cookieData
		if c == nil {
			if d.cookie == nil {
				d.cookie = dnsclient.Random(8)
			}
			c = d.cookie
		}
		add(true, optCookie, c)
	}
	add(l.expire, optExpire, nil)
	add(l.keepAlive, optKeepAlive, nil)
	e.Options = append(e.Options, l.options...)
	q.EDNS = e
	if l.padding > 0 {
		e.Options = append(e.Options, dnsclient.Option{Code: optPadding})
		if b, err := q.Pack(); err == nil {
			pad := (l.padding - len(b)%l.padding) % l.padding
			e.Options[len(e.Options)-1].Data = make([]byte, pad)
		}
	}
	return q
}

// wait returns the time that dig waits for an answer over via.
func (d *dig) wait(via dnsclient.Transport) time.Duration {
	switch {
	case d.timeout > 0:
		return d.timeout
	case d.conf != nil && d.conf.Timeout > 0:
		return time.Duration(d.conf.Timeout) * time.Second
	case via == dnsclient.UDP:
		return udpTimeout
	}
	return tcpTimeout
}

// addrPort returns the address of the server s with the port that dig asks
// over via.
func (d *dig) addrPort(s server, via dnsclient.Transport) netip.AddrPort {
	p := d.port
	if p < 0 {
		p = map[dnsclient.Transport]int{dnsclient.TLS: 853, dnsclient.HTTPS: 443, dnsclient.HTTP: 80}[via]
		if p == 0 {
			p = 53
		}
	}
	return netip.AddrPortFrom(s.addr, uint16(p))
}

// place returns the address a as BIND writes it, such as "192.0.2.1#53".
func place(a netip.AddrPort) string {
	return fmt.Sprintf("%s#%d", a.Addr(), a.Port())
}

// ask sends the query q to the servers in their order and returns the first
// answer. It tells about each server that gives none.
func (d *dig) ask(l *lookup, servers []server, q *dnsclient.Query, via dnsclient.Transport) (*reply, error) {
	tries := l.tries
	if d.conf != nil && d.conf.Attempts > 0 && l.tries == defaultTries {
		tries = d.conf.Attempts
	}
	for i := 0; i < len(servers); {
		r, err := d.attempt(l, servers[i], q, via)
		if d.ctx.Err() != nil {
			return nil, d.ctx.Err()
		}
		if ce := (*dnsclient.CertError)(nil); errors.As(err, &ce) {
			d.warn(fmt.Sprintf(";; TLS peer certificate verification for %s failed: %s", place(d.addrPort(servers[i], via)), ce))
			err = errBadPacket
		}
		if errors.Is(err, errBadPacket) {
			return nil, err
		}
		var se *setupError
		switch {
		case err == nil:
			next, again, ok := d.follow(l, r, q, via, i+1 < len(servers))
			if ok {
				return r, nil
			}
			if again {
				q, via = next, d.nextVia(l, via)
				continue
			}
			i++
			continue
		case errors.As(err, &se):
			d.setupFailed(l, servers[i], q, via, se)
			if tries > 1 || i+1 == len(servers) {
				d.noServers(l, true)
			}
		case !d.yaml:
			d.printf(";; communications error to %s: %s\n", place(d.addrPort(servers[i], via)), dnsclient.Reason(err))
		}
		if tries > 1 {
			tries--
			continue
		}
		if i++; i == len(servers) && se == nil {
			d.noServers(l, false)
		}
	}
	return nil, errNoReply
}

// setupFailed tells that no connection to the server s came about.
func (d *dig) setupFailed(l *lookup, s server, q *dnsclient.Query, via dnsclient.Transport, err *setupError) {
	if d.yaml {
		return
	}
	what := "Connection to"
	if via == dnsclient.UDP {
		what = "UDP setup with"
	}
	name := "."
	if q.Question != nil {
		name = q.Question.Name.Host()
	}
	d.printf(";; %s %s(%s) for %s failed: %s.\n", what, place(d.addrPort(s, via)),
		dnsclient.Printable(s.name), name, dnsclient.Reason(err.err))
}

// noServers tells that no server gave an answer. bare leaves out the
// greeting.
func (d *dig) noServers(l *lookup, bare bool) {
	if l.nsSearch {
		return
	}
	if !bare {
		d.greet(l)
	}
	d.noAnswer("no servers could be reached")
}

// noAnswer writes the line s about servers that gave no answer.
func (d *dig) noAnswer(s string) {
	if d.yaml {
		d.printf("- type: DIG_ERROR\n  message: |\n    %s\n", s)
		return
	}
	d.printf(";; %s\n", s)
}

// nextVia returns the transport of the query that follow asks for.
func (d *dig) nextVia(l *lookup, via dnsclient.Transport) dnsclient.Transport {
	if l.tcp && via == dnsclient.UDP {
		return dnsclient.TCP
	}
	return via
}

// follow looks at the answer r to the query q. ok reports whether it is the
// answer to print. Otherwise again reports whether next is a query for the
// same server, in place of one for the next server.
func (d *dig) follow(l *lookup, r *reply, q *dnsclient.Query, via dnsclient.Transport, more bool) (next *dnsclient.Query, again, ok bool) {
	m := r.m
	rebuild := func() *dnsclient.Query {
		if q.Question == nil {
			return d.query(l, dnsclient.Root, l.typ, q.Flags&dnsclient.FlagRD != 0)
		}
		return d.query(l, q.Question.Name, q.Question.Type, q.Flags&dnsclient.FlagRD != 0)
	}
	switch {
	case m.Has(dnsclient.FlagTC) && !l.ignore && via == dnsclient.UDP:
		if !d.yaml {
			d.printf(";; Truncated, retrying in TCP mode.\n")
		}
		l.tcp = true
		return rebuild(), true, false
	case m.Rcode() == dnsclient.RcodeBadVers && m.EDNS != nil && l.ednsNeg && l.edns > m.EDNS.Version:
		if l.showBadVers {
			d.message(l, r, false)
		}
		l.edns = m.EDNS.Version
		if !d.yaml {
			d.printf(";; BADVERS, retrying with EDNS version %d.\n", l.edns)
		}
		return rebuild(), true, false
	case m.Rcode() == dnsclient.RcodeBadCookie && l.badCookie && via == dnsclient.UDP && d.goodCookie(l, m) != nil:
		if l.showBadCookie {
			d.message(l, r, false)
		}
		mode := ""
		if l.seenBadCookie {
			mode = " in TCP mode"
			l.tcp = true
		}
		if !d.yaml && l.comments {
			d.printf(";; BADCOOKIE, retrying%s.\n", mode)
		}
		l.cookieData, l.seenBadCookie = d.goodCookie(l, m), true
		return rebuild(), true, false
	case m.Rcode() == dnsclient.RcodeServFail && !l.fail:
		what := ""
		if more {
			what = ", trying next server"
		}
		if !d.yaml {
			d.printf(";; Got SERVFAIL reply from %s%s\n", r.from.addr, what)
		}
		return nil, false, !more
	}
	return nil, false, true
}

// clientCookie returns the first part of the cookie that l sends.
func (d *dig) clientCookie(l *lookup) []byte {
	c := l.cookieData
	if c == nil {
		c = d.cookie
	}
	return c[:min(len(c), 8)]
}

// goodCookie returns the cookie of the message m, or nil when it has none
// that belongs to the cookie of dig.
func (d *dig) goodCookie(l *lookup, m *dnsclient.Message) []byte {
	if m.EDNS == nil || !l.cookie {
		return nil
	}
	own := d.clientCookie(l)
	for _, o := range m.EDNS.Options {
		if o.Code == optCookie && len(o.Data) >= 16 && len(own) == 8 && string(o.Data[:8]) == string(own) {
			return o.Data
		}
	}
	return nil
}

// dial returns a connection to the address to. It keeps a connection of a
// stream for the next query when +keepopen asks for that.
func (d *dig) dial(l *lookup, to netip.AddrPort, via dnsclient.Transport) (*dnsclient.Conn, error) {
	if c := d.conn; c != nil {
		if d.keepOpen && c.To == to && d.connVia == via {
			return c, nil
		}
		_ = c.Close()
		d.conn = nil
	}
	cl := &dnsclient.Client{
		Inv: d.inv, Source: d.source, Verify: l.verify, Roots: l.roots,
		Hostname: l.hostname, Path: l.path, Get: l.get,
	}
	c, err := cl.Dial(d.ctx, to, via, d.wait(via))
	if err != nil {
		return nil, &setupError{err}
	}
	d.conn, d.connVia = c, via
	return c, nil
}

// drop closes the connection, unless the next query can use it.
func (d *dig) drop(via dnsclient.Transport, fault bool) {
	if d.conn != nil && (fault || !d.keepOpen || via == dnsclient.UDP) {
		_ = d.conn.Close()
		d.conn = nil
	}
}

// start connects to the server s and sends the query q.
func (d *dig) start(l *lookup, s server, q *dnsclient.Query, via dnsclient.Transport) (*dnsclient.Conn, time.Time, error) {
	b, err := q.Pack()
	if err != nil {
		return nil, time.Time{}, &setupError{err}
	}
	c, err := d.dial(l, d.addrPort(s, via), via)
	if err != nil {
		return nil, time.Time{}, err
	}
	sent := d.inv.Now()
	if err := c.Send(d.ctx, b, d.wait(via)); err != nil {
		d.drop(via, true)
		return nil, time.Time{}, err
	}
	if l.qr {
		// The query is a message that dig made, so it reads well.
		if m, err := dnsclient.Read(b); err == nil {
			if m.EDNS != nil && l.padding > 0 {
				m.EDNS.Options[len(m.EDNS.Options)-1].Data = nil
			}
			d.message(l, &reply{m: m, raw: b, from: s, via: via, sent: sent}, true)
		}
	}
	return c, sent, nil
}

// attempt asks the server s once.
func (d *dig) attempt(l *lookup, s server, q *dnsclient.Query, via dnsclient.Transport) (*reply, error) {
	c, sent, err := d.start(l, s, q, via)
	if err != nil {
		return nil, err
	}
	r, err := d.receive(l, c, q, sent)
	d.drop(via, err != nil)
	if err != nil {
		return nil, err
	}
	r.from, r.via = s, via
	return r, nil
}

// receive waits for the answer to q, which was sent at the time sent. It
// passes over a message that is not that answer.
func (d *dig) receive(l *lookup, c *dnsclient.Conn, q *dnsclient.Query, sent time.Time) (*reply, error) {
	via := d.connVia
	for {
		b, err := c.Receive(d.ctx, d.wait(via)-d.inv.Now().Sub(sent))
		if err != nil {
			return nil, err
		}
		got := d.inv.Now()
		m, err := dnsclient.Read(b)
		switch dnsclient.Check(q, m) {
		case dnsclient.ShortMessage:
			if via != dnsclient.UDP {
				d.warn(";; ERROR: short (< header size) message")
				return nil, errBadPacket
			}
			d.warn(";; Warning: short (< header size) message received")
			continue
		case dnsclient.OtherID:
			d.warn(fmt.Sprintf(";; Warning: ID mismatch: expected ID %d, got %d", q.ID, m.ID))
			continue
		case dnsclient.OtherQuestion:
			g := m.Question[0]
			d.warn(fmt.Sprintf(";; ;; Question section mismatch: got %s/%s/%s",
				g.Name.Host(), dnsclient.BIND.Type(g.Type), dnsclient.Class(g.Class)))
			continue
		}
		if !m.Has(dnsclient.FlagQR) {
			d.warn(";; Warning: query response not set")
		}
		if err == nil {
			err = m.ClassFault()
		}
		if err != nil {
			if !l.bestEffort || dnsclient.IsPointerFault(err) {
				d.printf("%s", dnsclient.BadPacketText(b, err))
				return nil, errBadPacket
			}
			d.warn(";; Warning: Message parser reports malformed message packet.")
		} else if len(m.Question) == 0 && q.Question != nil && m.Rcode() == dnsclient.RcodeSuccess {
			d.warn(";; missing question section")
		}
		return &reply{m: m, raw: b, sent: sent, got: got}, nil
	}
}

// errBadPacket ends a lookup whose answer dig cannot read or trust. dig has
// told why, and its status stays 0.
var errBadPacket = errors.New("bad packet")

// warn writes a warning about a message.
func (d *dig) warn(s string) {
	if !d.yaml {
		d.printf("%s\n", s)
	}
}

// trace follows the referrals from the root to the name n.
func (d *dig) trace(l *lookup, n dnsclient.Name) error {
	r, err := d.ask(l, l.servers, d.query(l, dnsclient.Root, dnsclient.TypeNS, l.recurse), l.via())
	if err != nil {
		return err
	}
	d.message(l, r, false)
	zone := dnsclient.Root
	hosts, _ := servants(r.m.Answer, dnsclient.Root)
	for range maxReferrals {
		if len(hosts) == 0 {
			return nil
		}
		if r, err = d.askHosts(l, hosts, n); err != nil {
			return err
		}
		d.message(l, r, false)
		if r.m.Rcode() != dnsclient.RcodeSuccess || len(r.m.Answer) > 0 {
			return nil
		}
		var below dnsclient.Name
		hosts, below = servants(r.m.Authority, n)
		if len(hosts) == 0 {
			return nil
		}
		switch {
		case below.Equal(zone):
			d.warn(";; BAD (HORIZONTAL) REFERRAL")
		case !below.Within(zone):
			d.warn(";; BAD REFERRAL")
			return nil
		}
		zone = below
	}
	return fatalf(statusFatal, "too many lookups")
}

// servants returns the servers that the records NS of rs name, and the zone
// that they serve. The zone must hold the name n, and the order is random, when
// n is a name.
func servants(rs []dnsclient.Record, n dnsclient.Name) (hosts []dnsclient.Name, zone dnsclient.Name) {
	for i := range rs {
		r := &rs[i]
		t, ok := r.Target()
		if r.Type != dnsclient.TypeNS || !ok || n != "" && !n.Within(r.Name) {
			continue
		}
		hosts, zone = append(hosts, t), r.Name
	}
	for i := len(hosts) - 1; i > 0 && n != ""; i-- {
		j := int(dnsclient.RandomID()) % (i + 1)
		hosts[i], hosts[j] = hosts[j], hosts[i]
	}
	return hosts, zone
}

// addresses returns the addresses of the host n as servers.
func (d *dig) addresses(n dnsclient.Name) []server {
	addrs, err := d.resolve(n.Host())
	if err != nil {
		if d.ctx.Err() == nil {
			d.printf("couldn't get address for '%s': %s\n", n.Host(), err)
		}
		return nil
	}
	var out []server
	for _, a := range addrs {
		out = append(out, server{a, n.Host()})
	}
	return out
}

// askHosts asks the first of hosts that answers for the name n.
func (d *dig) askHosts(l *lookup, hosts []dnsclient.Name, n dnsclient.Name) (*reply, error) {
	found := false
	for _, h := range hosts {
		s := d.addresses(h)
		if len(s) == 0 {
			continue
		}
		found = true
		r, err := d.ask(l, s, d.query(l, n, l.typ, false), l.via())
		if !errors.Is(err, errNoReply) {
			return r, err
		}
	}
	if !found && d.ctx.Err() == nil {
		return nil, fatalf(statusUsage, "couldn't get address for '%s': no more", hosts[0].Host())
	}
	return nil, errors.Join(d.ctx.Err(), errNoReply)
}

// nsSearch asks each server of the zone n for the SOA of the zone.
func (d *dig) nsSearch(l *lookup, n dnsclient.Name) error {
	r, err := d.ask(l, l.servers, d.query(l, n, dnsclient.TypeNS, l.recurse), l.via())
	if errors.Is(err, errNoReply) {
		if !d.yaml {
			d.greet(l)
		}
		d.noAnswer("no servers could be reached")
	}
	if err != nil {
		return err
	}
	hosts, _ := servants(r.m.Answer, "")
	if len(hosts) == 0 {
		// a server that serves only the zone above
		hosts, _ = servants(r.m.Authority, "")
	}
	if len(hosts) == 0 {
		return nil
	}
	found, told := false, false
	for _, h := range hosts {
		for _, s := range d.addresses(h) {
			found = true
			r, err := d.ask(l, []server{s}, d.query(l, n, dnsclient.TypeSOA, false), l.via())
			switch {
			case err == nil:
				d.message(l, r, false)
				told = true
			case !errors.Is(err, errNoReply):
				return err
			}
		}
	}
	if !found && d.ctx.Err() == nil {
		return fatalf(statusUsage, "couldn't get address for '%s': no more", hosts[0].Host())
	}
	if !told && d.ctx.Err() == nil {
		d.noAnswer("NS servers could not be reached")
		return errNoReply
	}
	return d.ctx.Err()
}

// dns64 prints the prefixes that a resolver of DNS64 uses, from RFC 7050.
func (d *dig) dns64(l *lookup) error {
	n, _, err := dnsclient.ParseName("ipv4only.arpa.")
	if err != nil {
		return err
	}
	r, err := d.ask(l, l.servers, d.query(l, n, dnsclient.TypeAAAA, l.recurse), l.via())
	if err != nil {
		return err
	}
	var seen []netip.Prefix
	for i := range r.m.Answer {
		b := r.m.Answer[i].Data()
		if r.m.Answer[i].Type != dnsclient.TypeAAAA || len(b) != 16 {
			continue
		}
		for _, bits := range []int{32, 40, 48, 56, 64, 96} {
			if p, ok := prefix64([16]byte(b), bits); ok && !slices.Contains(seen, p) {
				seen = append(seen, p)
				d.printf("%s\n", p)
			}
		}
	}
	return nil
}

// prefix64 returns the first bits of b when b holds an address of
// ipv4only.arpa after them, as RFC 6052 lays it out.
func prefix64(b [16]byte, bits int) (netip.Prefix, bool) {
	var v4 []byte
	for i := bits / 8; len(v4) < 4 && i < 16; i++ {
		// The byte 8 is always zero.
		if i != 8 || bits == 96 {
			v4 = append(v4, b[i])
		}
	}
	if len(v4) < 4 || v4[0] != 192 || v4[1] != 0 || v4[2] != 0 || v4[3] != 170 && v4[3] != 171 {
		return netip.Prefix{}, false
	}
	p, err := netip.AddrFrom16(b).Prefix(bits)
	return p, err == nil
}

// transfer runs a transfer of the zone n.
func (d *dig) transfer(l *lookup, n dnsclient.Name) error {
	q := d.query(l, n, l.typ, false)
	tries := l.tries
	for i := 0; i < len(l.servers); {
		s, via := l.servers[i], l.via()
		done, err := d.transferFrom(l, s, q, via)
		if d.ctx.Err() != nil {
			return d.ctx.Err()
		}
		if done {
			return err
		}
		var se *setupError
		if errors.As(err, &se) {
			d.setupFailed(l, s, q, via, se)
			if tries > 1 || i+1 == len(l.servers) {
				d.noServers(l, true)
			}
		} else if !d.yaml {
			d.printf(";; communications error to %s: %s\n", place(d.addrPort(s, via)), dnsclient.Reason(err))
		}
		if tries > 1 {
			tries--
			continue
		}
		if i++; i == len(l.servers) && se == nil {
			d.noServers(l, false)
		}
	}
	return errNoReply
}

// transferFrom runs the transfer of the query q from the server s. done
// reports whether the server sent a part of an answer.
func (d *dig) transferFrom(l *lookup, s server, q *dnsclient.Query, via dnsclient.Transport) (done bool, err error) {
	c, sent, err := d.start(l, s, q, via)
	if err != nil {
		return false, err
	}
	defer d.drop(via, true)
	x := &dnsclient.Transfer{IXFR: l.typ == dnsclient.TypeIXFR}
	last := sent
	for {
		r, err := d.receive(l, c, q, last)
		if err != nil {
			if x.Messages == 0 || errors.Is(err, errBadPacket) {
				return errors.Is(err, errBadPacket), err
			}
			d.printf(";; communications error to %s: %s\n", place(d.addrPort(s, via)), dnsclient.Reason(err))
			d.status = statusNoReply
			return true, nil
		}
		last = r.got
		r.from, r.via, r.sent = s, via, sent
		m := r.m
		if m.Rcode() != dnsclient.RcodeSuccess || x.Records == 0 && (len(m.Answer) == 0 || m.Answer[0].Type != dnsclient.TypeSOA) {
			if !d.yaml {
				d.greet(l)
				d.body(l, m, false)
			}
			d.printf("; Transfer failed.\n")
			return true, nil
		}
		end := x.Add(m)
		if end && l.oneSOA {
			m.Answer = m.Answer[:len(m.Answer)-1]
		}
		if d.yaml || d.short {
			d.message(l, r, false)
		} else {
			d.greet(l)
			d.body(l, m, false)
		}
		if err := d.out.Flush(); err != nil {
			return true, err
		}
		if end {
			if l.stats {
				d.statistics(l, r)
				d.printf(";; XFR size: %d records (messages %d, bytes %d)\n\n", x.Records, x.Messages, x.Bytes)
			}
			return true, nil
		}
	}
}
