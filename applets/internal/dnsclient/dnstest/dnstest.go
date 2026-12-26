//go:build !tinygo && !js && !wasip1

// Package dnstest is a server of DNS for the tests of dig, drill and nslookup
// (W258, W259). It listens on 127.0.0.1 and on ::1, on one port for UDP and
// TCP, and gives a fixed answer to each question. The references and the
// applets ask the same server, and so they must print the same.
package dnstest

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"

	"github.com/xo/hail/applet"
)

// Server is a server that runs.
type Server struct {
	// Port is the port of both addresses.
	Port int

	zone map[string][]dns.RR
	keys []*signer
	wg   sync.WaitGroup

	mu sync.Mutex
	// seen counts the questions for a name whose answer changes, such as
	// those of a trace.
	seen map[string]int
	log  []string
}

// New returns a server that does not listen. Answer gives its answers.
func New() (*Server, error) {
	s := &Server{seen: make(map[string]int)}
	return s, s.load()
}

// Question is a name and a type that the server knows.
type Question struct {
	Name string
	Type uint16
}

// Questions returns a question for each set of records and for each odd name
// of the server, in a fixed order.
func (s *Server) Questions() []Question {
	seen := make(map[Question]bool)
	var out []Question
	add := func(q Question) {
		if !seen[q] {
			seen[q] = true
			out = append(out, q)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(s.zone)) {
		for _, rr := range s.zone[n] {
			add(Question{n, dns.RRToType(rr)})
		}
	}
	for _, n := range slices.Sorted(maps.Keys(odd)) {
		add(Question{n, dns.TypeA})
	}
	add(Question{"axfr.test.", dns.TypeAXFR})
	return out
}

// Start starts a server on the sockets sock, on the port port, or on a free
// port when it is 0. It ends when ctx ends, and Wait waits for that.
func Start(ctx context.Context, sock applet.Sockets, port int) (*Server, error) {
	s, err := New()
	if err != nil {
		return nil, err
	}
	// The port must be free four times, so another program can take one of
	// them. Try again then. Windows also reserves ranges of ports for TCP or
	// for UDP alone, and gives the free ports of TCP in order, so every try
	// can end in a range of UDP. Every second try asks UDP for the port.
	for i := range 20 {
		if err = s.listen(ctx, sock, port, i%2 == 1); err == nil {
			return s, nil
		}
	}
	return nil, err
}

// listen opens the four sockets on one port. When want is 0, the first socket
// chooses the port, which is one of UDP when udpFirst is true.
func (s *Server) listen(ctx context.Context, sock applet.Sockets, want int, udpFirst bool) error {
	ctx, cancel := context.WithCancel(ctx)
	var pcs []net.PacketConn
	var ls []net.Listener
	port := strconv.Itoa(want)
	tcp := func(host, family string) (net.Addr, error) {
		l, err := sock.Listen(ctx, "tcp"+family, net.JoinHostPort(host, port))
		if err != nil {
			return nil, err
		}
		ls = append(ls, l)
		return l.Addr(), nil
	}
	udp := func(host, family string) (net.Addr, error) {
		pc, err := sock.ListenPacket(ctx, "udp"+family, net.JoinHostPort(host, port))
		if err != nil {
			return nil, err
		}
		pcs = append(pcs, pc)
		return pc.LocalAddr(), nil
	}
	open := []func(host, family string) (net.Addr, error){tcp, udp}
	if udpFirst {
		slices.Reverse(open)
	}
	for i, host := range []string{"127.0.0.1", "::1"} {
		for _, f := range open {
			addr, err := f(host, []string{"4", "6"}[i])
			if err == nil {
				_, port, err = net.SplitHostPort(addr.String())
			}
			if err != nil {
				cancel()
				return err
			}
		}
	}
	s.Port, _ = strconv.Atoi(port)
	for i := range ls {
		s.wg.Add(2)
		go s.serveUDP(pcs[i])
		go s.serveTCP(ls[i])
	}
	context.AfterFunc(ctx, cancel)
	return nil
}

// Wait waits until the server ended, after the end of its context.
func (s *Server) Wait() {
	s.wg.Wait()
}

// Log returns the questions that the server got, such as "a.test. A rd" or
// "tcp a.test. A", and forgets them.
func (s *Server) Log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.log
	s.log = nil
	return l
}

func (s *Server) serveUDP(pc net.PacketConn) {
	defer s.wg.Done()
	buf := make([]byte, 65535)
	for {
		n, from, err := pc.ReadFrom(buf)
		if errors.Is(err, net.ErrClosed) || (err != nil && from == nil) {
			return
		}
		for _, r := range s.answer(buf[:n], false) {
			_, _ = pc.WriteTo(r, from)
		}
	}
}

func (s *Server) serveTCP(l net.Listener) {
	defer s.wg.Done()
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer c.Close()
			s.ServeStream(c)
		}()
	}
}

// ServeStream answers the questions that come over the stream c, with the
// length of two bytes before each message, until c ends.
func (s *Server) ServeStream(c net.Conn) {
	for {
		_ = c.SetDeadline(time.Now().Add(20 * time.Second))
		var l [2]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(l[:]))
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		rs := s.answer(q, true)
		if len(rs) == 0 {
			return
		}
		for _, r := range rs {
			b := binary.BigEndian.AppendUint16(nil, uint16(len(r)))
			if _, err := c.Write(append(b, r...)); err != nil {
				return
			}
		}
	}
}

// Answer returns the messages that answer the message q over a stream.
func (s *Server) Answer(q []byte) [][]byte {
	return s.answer(q, true)
}

// count returns how often it was called for key before, and starts again
// after n calls.
func (s *Server) count(key string, n int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.seen[key]
	s.seen[key] = (c + 1) % n
	return c
}

// step is [Server.count] that stays at last.
func (s *Server) step(key string, last int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.seen[key]
	s.seen[key] = min(c+1, last)
	return c
}

// msg returns the message b, or nil when it is not a message.
func msg(b []byte) *dns.Msg {
	m := &dns.Msg{Data: append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)}
	if m.Unpack() != nil {
		return nil
	}
	return m
}

// pack returns r as one message.
func pack(r *dns.Msg) [][]byte {
	if err := r.Pack(); err != nil {
		panic(err)
	}
	return [][]byte{append([]byte(nil), r.Data[dns.MsgPrefixSize:]...)}
}

// hasEDNS reports whether the message q in the form of the wire has a record
// OPT, which is always the last record of a query of the tests.
func hasEDNS(b []byte) bool {
	return len(b) > 11 && b[11] > 0
}

// answer returns the messages that answer the message b.
func (s *Server) answer(b []byte, tcp bool) [][]byte {
	q := msg(b)
	if q == nil && hasEDNS(b) {
		// The module refuses a query for an odd option of EDNS.
		end := 12
		for end < len(b) && b[end] > 0 {
			end += 1 + int(b[end])
		}
		if end+5 > len(b) {
			return nil
		}
		short := append([]byte(nil), b[:end+5]...)
		short[11] = 0
		q = msg(short)
	}
	if q == nil {
		return nil
	}
	r := &dns.Msg{Question: q.Question}
	r.ID, r.Opcode = q.ID, q.Opcode
	r.Response, r.RecursionAvailable = true, true
	r.RecursionDesired, r.CheckingDisabled = q.RecursionDesired, q.CheckingDisabled
	if hasEDNS(b) {
		r.UDPSize, r.Security, r.CompactAnswers = 1232, q.Security, q.CompactAnswers
	}
	if len(q.Question) == 0 {
		return pack(r)
	}
	name, t := strings.ToLower(q.Question[0].Header().Name), dns.RRToType(q.Question[0])
	line := name + " " + dnsutil.TypeToString(t)
	if tcp {
		line = "tcp " + line
	}
	if q.RecursionDesired {
		line += " rd"
	}
	s.mu.Lock()
	s.log = append(s.log, line)
	s.mu.Unlock()
	options(name, r, q)
	if f, ok := odd[name]; ok {
		return f(s, r, q, tcp)
	}
	if t == dns.TypeAXFR || t == dns.TypeIXFR {
		return transfer(r, name, t)
	}
	if name == "." && t == dns.TypeNS || strings.HasSuffix(name, "trace.test.") {
		return s.trace(r, name, t)
	}
	s.lookup(r, name, t, q.Security)
	return pack(r)
}

// options answers the options of EDNS that the client sent.
func options(name string, r, q *dns.Msg) {
	for _, e := range q.Pseudo {
		switch e := e.(type) {
		case *dns.NSID:
			r.Pseudo = append(r.Pseudo, &dns.NSID{Nsid: hex.EncodeToString([]byte("ns1.test"))})
		case *dns.SUBNET:
			a := *e
			a.Scope = a.Netmask
			r.Pseudo = append(r.Pseudo, &a)
		case *dns.EXPIRE:
			r.Pseudo = append(r.Pseudo, &dns.EXPIRE{Expire: 86400})
		case *dns.COOKIE:
			if strings.HasPrefix(name, "cookie.") {
				r.Pseudo = append(r.Pseudo, &dns.COOKIE{Cookie: e.Cookie[:16] + serverCookie})
			}
		}
	}
}

// serverCookie is the part of a cookie that the server gives.
const serverCookie = "0100000066aabbcc0011223344556677"

// lookup answers the question for the type t at name from the zone.
func (s *Server) lookup(r *dns.Msg, name string, t uint16, do bool) {
	add := func(sec *[]dns.RR, set []dns.RR) {
		*sec = append(*sec, set...)
		if do {
			*sec = append(*sec, s.sign(set)...)
		}
	}
	soa := func() {
		for zone := name; ; {
			if set := s.find(zone, dns.TypeSOA); set != nil {
				add(&r.Ns, set)
				return
			}
			_, up, ok := strings.Cut(zone, ".")
			if !ok || zone == "." {
				return
			}
			if zone = up; zone == "" {
				zone = "."
			}
		}
	}
	for range 8 {
		all, ok := s.zone[name]
		if !ok {
			r.Rcode = dns.RcodeNameError
			soa()
			return
		}
		var got []dns.RR
		for _, rr := range all {
			if dns.RRToType(rr) == t || t == dns.TypeANY {
				got = append(got, rr)
			}
		}
		if len(got) > 0 {
			add(&r.Answer, got)
			for _, rr := range got {
				var target string
				switch rr := rr.(type) {
				case *dns.MX:
					target = rr.Mx
				case *dns.NS:
					target = rr.Ns
				}
				r.Extra = append(r.Extra, s.find(strings.ToLower(target), dns.TypeA)...)
			}
			return
		}
		c := s.find(name, dns.TypeCNAME)
		if c == nil {
			soa()
			return
		}
		add(&r.Answer, c)
		name = strings.ToLower(c[0].(*dns.CNAME).Target)
	}
}

// find returns the records of the type t at name.
func (s *Server) find(name string, t uint16) []dns.RR {
	var got []dns.RR
	for _, rr := range s.zone[name] {
		if dns.RRToType(rr) == t {
			got = append(got, rr)
		}
	}
	return got
}

// trace answers a question of a trace: the servers of the root, two
// referrals, and then the answer. Each server is localhost.
func (s *Server) trace(r *dns.Msg, name string, t uint16) [][]byte {
	if name == "." {
		r.Answer = rrs(". 518400 IN NS localhost.")
		return pack(r)
	}
	r.RecursionAvailable = false
	switch s.step(name+dnsutil.TypeToString(t), 2) {
	case 0:
		r.Ns = rrs("test. 172800 IN NS localhost.")
	case 1:
		r.Ns = rrs("trace.test. 86400 IN NS localhost.")
	default:
		r.Authoritative = true
		if strings.HasPrefix(name, "nx.") {
			r.Rcode = dns.RcodeNameError
			r.Ns = rrs("trace.test. 300 IN SOA ns1.test. admin.test. 1 2 3 4 5")
			break
		}
		r.Answer = rrs(name + " 300 IN A 192.0.2.77")
	}
	return pack(r)
}

// transfer answers a transfer of the zone axfr.test. A full transfer has two
// messages.
func transfer(r *dns.Msg, name string, t uint16) [][]byte {
	if name != "axfr.test." {
		r.Rcode = dns.RcodeRefused
		return pack(r)
	}
	soa := "axfr.test. 3600 IN SOA ns1.test. admin.test. 3 7200 3600 1209600 300"
	if t == dns.TypeIXFR {
		r.Answer = rrs(soa,
			"axfr.test. 3600 IN SOA ns1.test. admin.test. 2 7200 3600 1209600 300",
			"old.axfr.test. 300 IN A 192.0.2.1",
			soa,
			"new.axfr.test. 300 IN A 192.0.2.2",
			soa)
		return pack(r)
	}
	r.Answer = rrs(soa, "axfr.test. 3600 IN NS ns1.test.", "a.axfr.test. 300 IN A 192.0.2.1")
	first := pack(r)
	r.Answer = rrs(`b.axfr.test. 300 IN TXT "two words"`, soa)
	return append(first, pack(r)...)
}

// rrs returns the records of the lines of a zone.
func rrs(lines ...string) []dns.RR {
	var out []dns.RR
	for _, l := range lines {
		rr, err := dns.New(l)
		if err != nil {
			panic(l + ": " + err.Error())
		}
		out = append(out, rr)
	}
	return out
}
