//go:build !tinygo && !js && !wasip1

package nslookup

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/xo/hail/applets/internal/dnsclient"
)

// style is the form of the records.
var style = dnsclient.Style{Split: 56}

// reply is an answer to a query.
type reply struct {
	m    *dnsclient.Message
	from server
}

// request is a name to ask for, with what the lookup said about it.
type request struct {
	names []dnsclient.Name
	typ   uint16
	// both says to ask for the addresses of IPv6 too.
	both bool
	// bare leaves the lines about the server out, for the name of an address.
	bare bool
	tcp  bool
	// headed says that the lines about the server are printed.
	headed bool
}

// The faults that end a lookup. nslookup has told them.
var (
	errNoReply   = errors.New("no servers could be reached")
	errBadPacket = errors.New("bad packet")
)

// lookup asks for the name or the address host.
func (s *session) lookup(host string) error {
	q, err := s.request(host)
	if err != nil {
		return err
	}
	if q.typ == dnsclient.TypeAXFR {
		err = s.transfer(q)
	} else {
		err = s.names(q)
	}
	switch {
	case errors.Is(err, errNoReply):
		s.printf(";; no servers could be reached\n")
		s.failed = true
	case errors.Is(err, errBadPacket):
		// BIND leaves the status as it was.
	case err != nil:
		return err
	default:
		s.answered = true
	}
	return s.out.Flush()
}

// request returns what to ask for host.
func (s *session) request(host string) (*request, error) {
	if a, err := netip.ParseAddr(host); err == nil && a.Zone() == "" {
		return &request{
			names: []dnsclient.Name{dnsclient.ReverseName(a)}, typ: dnsclient.TypePTR,
			tcp: s.tcp, bare: !s.typeSet,
		}, nil
	}
	idn := dnsclient.WantsIDN(s.inv)
	n, absolute, err := dnsclient.ParseTyped(host, idn)
	if err != nil {
		return nil, fatalf(statusFatal, "nslookup: '%s' is not a legal name (%s)", dnsclient.Printable(host), dnsclient.NameFault(err))
	}
	q := &request{names: []dnsclient.Name{n}, typ: s.typ, both: !s.typeSet, tcp: s.tcp || s.typ == dnsclient.TypeAXFR}
	if absolute || !s.search || strings.Count(host, ".") >= s.ndots {
		return q, nil
	}
	if q.names, err = dnsclient.WithDomains(n, s.domains, idn); err != nil {
		return nil, fatalf(statusFailed, "nslookup: %s", err)
	}
	return q, nil
}

// names asks for the names of q until a server knows one of them.
func (s *session) names(q *request) error {
	for i, n := range q.names {
		r, err := s.ask(q, n, q.typ)
		if err != nil {
			return err
		}
		missing := r.m.Rcode() == dnsclient.RcodeNXDomain
		if missing && i+1 < len(q.names) && !s.debug {
			continue
		}
		q.headed = false
		if !s.show(q, r, n, q.typ, false) {
			if missing {
				continue
			}
			return nil
		}
		if !q.both {
			return nil
		}
		end, found := target(r.m, n)
		if r, err = s.ask(q, end, dnsclient.TypeAAAA); err != nil {
			return err
		}
		s.show(q, r, end, dnsclient.TypeAAAA, found)
		return nil
	}
	return nil
}

// target returns the name at the end of the aliases of n in m. found says that
// m holds a record in answer to the question.
func target(m *dnsclient.Message, n dnsclient.Name) (end dnsclient.Name, found bool) {
	for range m.Answer {
		alias := dnsclient.Set(m.Answer, n, dnsclient.TypeCNAME)
		if len(alias) == 0 {
			break
		}
		to, ok := alias[0].Target()
		if !ok {
			break
		}
		n = to
	}
	return n, len(m.Answer) > 0
}

// show prints the answer r for the type typ at the name n. It reports whether
// the server knows the name. found says that an earlier answer of the lookup
// had records.
func (s *session) show(q *request, r *reply, n dnsclient.Name, typ uint16, found bool) bool {
	m := r.m
	second := q.headed
	if !q.headed && !q.bare {
		s.printf("Server:\t\t%s\nAddress:\t%s\n\n", dnsclient.Printable(r.from.name), s.place(r.from))
	}
	q.headed = true
	if s.debug {
		s.details(m)
	}
	if rc := m.Rcode(); rc != dnsclient.RcodeSuccess {
		s.printf("** server can't find %s: %s\n", n.Host(), dnsclient.Rcode(rc))
		s.failed = true
		return false
	}
	own := m.Has(dnsclient.FlagAA)
	if !own && !second && !q.bare {
		s.printf("Non-authoritative answer:\n")
	}
	if len(m.Answer) == 0 && !found && !(q.both && !second) {
		s.printf("*** Can't find %s: No answer\n", n.Host())
	}
	for i := range m.Answer {
		s.answer(&m.Answer[i])
	}
	if !own && typ != dnsclient.TypeA && typ != dnsclient.TypeAAAA {
		s.printf("\nAuthoritative answers can be found from:\n")
		for _, rs := range [][]dnsclient.Record{m.Authority, m.Additional} {
			for i := range rs {
				s.printf("%s%s", rs[i].Name.Host(), recordText(&rs[i]))
			}
		}
	}
	return true
}

// answer prints the record r of the section of answers.
func (s *session) answer(r *dnsclient.Record) {
	if r.Class == dnsclient.ClassIN && (r.Type == dnsclient.TypeA || r.Type == dnsclient.TypeAAAA) {
		s.printf("Name:\t%s\nAddress: %s\n", r.Name.Host(), r.Text(dnsclient.BIND, style))
		return
	}
	s.printf("%s%s", r.Name.Host(), recordText(r))
}

// details prints the whole message m, for the option debug.
func (s *session) details(m *dnsclient.Message) {
	s.printf("------------\n    QUESTIONS:\n")
	for _, q := range m.Question {
		s.printf("\t%s, type = %s, class = %s\n", q.Name.Host(), dnsclient.BIND.Type(q.Type), dnsclient.Class(q.Class))
	}
	for _, p := range []struct {
		title string
		rs    []dnsclient.Record
	}{{"ANSWERS", m.Answer}, {"AUTHORITY RECORDS", m.Authority}, {"ADDITIONAL RECORDS", m.Additional}} {
		s.printf("    %s:\n", p.title)
		for i := range p.rs {
			r := &p.rs[i]
			text := recordText(r)
			if text[0] != '\n' {
				text = "\n" + text
			}
			s.printf("    ->  %s%s\tttl = %d\n", r.Name.Host(), text, r.TTL)
		}
	}
	s.printf("------------\n")
}

// labels holds the words in front of the data of a record.
var labels = map[uint16]string{
	1: "internet address", 2: "nameserver", 5: "canonical name", 7: "mb", 8: "mg", 9: "mr", 12: "name",
	13: "hinfo", 14: "minfo", 15: "mail exchanger", 16: "text", 17: "rp", 18: "afsdb", 19: "x25 address",
	20: "isdn address", 21: "rt", 25: "key", 26: "px", 27: "gpos", 29: "loc",
	33: "service", 35: "naptr", 36: "kx", 37: "cert", 39: "dname",
}

// recordText returns the text of the data of the record r, which follows its
// name.
func recordText(r *dnsclient.Record) string {
	if r.Type == dnsclient.TypeSOA {
		if t, ok := soaText(r.Data()); ok {
			return t
		}
	}
	text := r.Text(dnsclient.BIND, style)
	if r.Type == dnsclient.TypeAAAA {
		return "\thas AAAA address " + text + "\n"
	}
	label, ok := labels[r.Type]
	if !ok {
		label = fmt.Sprintf("rdata_%d", r.Type)
	}
	return fmt.Sprintf("\t%s = %s\n", label, text)
}

// soaText returns the lines of the record SOA with the data b.
func soaText(b []byte) (string, bool) {
	origin, b, ok := dnsclient.CutName(b)
	if !ok {
		return "", false
	}
	mail, b, ok := dnsclient.CutName(b)
	if !ok || len(b) != 5*4 {
		return "", false
	}
	var s strings.Builder
	fmt.Fprintf(&s, "\n\torigin = %s\n\tmail addr = %s\n", origin.Host(), mail.Host())
	for i, name := range []string{"serial", "refresh", "retry", "expire", "minimum"} {
		fmt.Fprintf(&s, "\t%s = %d\n", name, binary.BigEndian.Uint32(b[4*i:]))
	}
	return s.String(), true
}

// transfer runs a transfer of a zone, and prints each message as an answer.
func (s *session) transfer(q *request) error {
	n := q.names[len(q.names)-1]
	query := s.query(n, q.typ)
	c, sent, err := s.start(s.servers[0], query, dnsclient.TCP)
	if err != nil {
		return s.fault(s.servers[0], n, dnsclient.TCP, err)
	}
	defer c.Close()
	x := new(dnsclient.Transfer)
	for {
		m, err := s.receive(c, query, dnsclient.TCP, sent)
		if err != nil {
			return s.fault(s.servers[0], n, dnsclient.TCP, err)
		}
		sent = s.inv.Now()
		q.headed = false
		if !s.show(q, &reply{m, s.servers[0]}, n, q.typ, false) ||
			x.Records == 0 && (len(m.Answer) == 0 || m.Answer[0].Type != dnsclient.TypeSOA) {
			s.printf("; Transfer failed.\n")
			s.failed = true
			return nil
		}
		if x.Add(m) {
			return nil
		}
		if err := s.out.Flush(); err != nil {
			return err
		}
	}
}

// query returns the query for the type t at the name n.
func (s *session) query(n dnsclient.Name, t uint16) *dnsclient.Query {
	q := &dnsclient.Query{ID: dnsclient.RandomID(), Question: &dnsclient.Question{Name: n, Type: t, Class: s.class}}
	if s.recurse {
		q.Flags = dnsclient.FlagRD
	}
	return q
}

// wait returns the time that nslookup waits for an answer over via.
func (s *session) wait(via dnsclient.Transport) time.Duration {
	switch {
	case s.timeout > 0:
		return time.Duration(s.timeout) * time.Second
	case via == dnsclient.UDP:
		return udpTimeout
	}
	return tcpTimeout
}

// setupError is a fault of a connection before a query was sent.
type setupError struct {
	err error
}

func (e *setupError) Error() string { return e.err.Error() }

func (e *setupError) Unwrap() error { return e.err }

// fault tells why the server v gave no answer over via. It returns the error
// that ends the lookup when nslookup does not ask again.
func (s *session) fault(v server, n dnsclient.Name, via dnsclient.Transport, err error) error {
	var se *setupError
	switch {
	case s.ctx.Err() != nil:
		return s.ctx.Err()
	case errors.Is(err, errBadPacket):
		return err
	case errors.As(err, &se):
		what := "Connection to"
		if via == dnsclient.UDP {
			what = "UDP setup with"
		}
		s.printf(";; %s %s(%s) for %s failed: %s.\n", what, s.place(v), dnsclient.Printable(v.name), n.Host(), dnsclient.Reason(err))
	default:
		s.printf(";; communications error to %s: %s\n", s.place(v), dnsclient.Reason(err))
	}
	return errNoReply
}

// ask asks the servers in their order for the type t at the name n, and
// returns the first answer. It tells about each server that gives none.
func (s *session) ask(q *request, n dnsclient.Name, t uint16) (*reply, error) {
	tries := s.tries
	for i := 0; i < len(s.servers); {
		v := s.servers[i]
		via := dnsclient.UDP
		if q.tcp {
			via = dnsclient.TCP
		}
		m, err := s.attempt(v, s.query(n, t), via)
		if err != nil {
			if err := s.fault(v, n, via, err); !errors.Is(err, errNoReply) {
				return nil, err
			}
			if tries > 1 {
				tries--
			} else {
				i++
			}
			continue
		}
		if m.Has(dnsclient.FlagTC) && via == dnsclient.UDP {
			s.printf(";; Truncated, retrying in TCP mode.\n")
			q.tcp = true
			continue
		}
		what := ""
		switch {
		case m.Rcode() == dnsclient.RcodeServFail:
			what = "SERVFAIL reply"
		case s.recurse && !m.Has(dnsclient.FlagRA):
			what = "recursion not available"
		default:
			return &reply{m, v}, nil
		}
		i++
		if i == len(s.servers) {
			s.printf(";; Got %s from %s\n", what, v.addr)
			return &reply{m, v}, nil
		}
		s.printf(";; Got %s from %s, trying next server\n", what, v.addr)
	}
	return nil, errNoReply
}

// start connects to the server v and sends the query q.
func (s *session) start(v server, q *dnsclient.Query, via dnsclient.Transport) (*dnsclient.Conn, time.Time, error) {
	b, err := q.Pack()
	if err != nil {
		return nil, time.Time{}, &setupError{err}
	}
	cl := &dnsclient.Client{Inv: s.inv}
	c, err := cl.Dial(s.ctx, netip.AddrPortFrom(v.addr, uint16(s.port)), via, s.wait(via))
	if err != nil {
		return nil, time.Time{}, &setupError{err}
	}
	sent := s.inv.Now()
	if err := c.Send(s.ctx, b, s.wait(via)); err != nil {
		_ = c.Close()
		return nil, time.Time{}, err
	}
	return c, sent, nil
}

// attempt asks the server v once.
func (s *session) attempt(v server, q *dnsclient.Query, via dnsclient.Transport) (*dnsclient.Message, error) {
	c, sent, err := s.start(v, q, via)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return s.receive(c, q, via, sent)
}

// receive waits for the answer to q, which was sent at the time sent. It
// passes over a message that is not that answer.
func (s *session) receive(c *dnsclient.Conn, q *dnsclient.Query, via dnsclient.Transport, sent time.Time) (*dnsclient.Message, error) {
	for {
		b, err := c.Receive(s.ctx, s.wait(via)-s.inv.Now().Sub(sent))
		if err != nil {
			return nil, err
		}
		m, err := dnsclient.Read(b)
		switch dnsclient.Check(q, m) {
		case dnsclient.ShortMessage:
			if via != dnsclient.UDP {
				s.printf(";; ERROR: short (< header size) message\n")
				return nil, errBadPacket
			}
			s.printf(";; Warning: short (< header size) message received\n")
			continue
		case dnsclient.OtherID:
			s.printf(";; Warning: ID mismatch: expected ID %d, got %d\n", q.ID, m.ID)
			continue
		case dnsclient.OtherQuestion:
			g := m.Question[0]
			s.printf(";; ;; Question section mismatch: got %s/%s/%s\n", g.Name.Host(), dnsclient.BIND.Type(g.Type), dnsclient.Class(g.Class))
			continue
		}
		if !m.Has(dnsclient.FlagQR) {
			s.printf(";; Warning: query response not set\n")
		}
		if err == nil {
			err = m.ClassFault()
		}
		if err != nil {
			s.printf("%s", dnsclient.BadPacketText(b, err))
			return nil, errBadPacket
		}
		if len(m.Question) == 0 && m.Rcode() == dnsclient.RcodeSuccess {
			s.printf(";; missing question section\n")
		}
		return m, nil
	}
}
