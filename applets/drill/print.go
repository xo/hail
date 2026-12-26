//go:build !tinygo && !js && !wasip1

package drill

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"codeberg.org/miekg/dns"

	"github.com/xo/hail/applets/internal/dnsclient"
)

// style is the form of the records.
var style = dnsclient.Style{LDNS: true}

// recordText returns the line of the record r.
func recordText(r *dnsclient.Record) string {
	return fmt.Sprintf("%s\t%d\t%s\t%s\t%s", r.Name.LDNS(), r.TTL, dnsclient.Class(r.Class),
		dnsclient.LDNS.Type(r.Type), r.Text(dnsclient.LDNS, style))
}

// records prints the lines of rs.
func (d *drill) records(rs []dnsclient.Record) {
	for i := range rs {
		d.printf("%s\n", recordText(&rs[i]))
	}
}

// ctime is the form of a time in the output.
const ctime = "Mon Jan _2 15:04:05 2006"

// rcodeName returns the name that ldns gives the response code rc.
func rcodeName(rc int) string {
	switch {
	case rc == dnsclient.RcodeNotImp:
		return "NOTIMPL"
	case rc > 10:
		return fmt.Sprintf("?? (%d)", rc)
	}
	return dnsclient.Rcode(rc)
}

// opcodeName returns the name that ldns gives the opcode op.
func opcodeName(op int) string {
	switch op {
	case 0, 1, 2, 4, 5:
		return dnsclient.Opcode(op)
	}
	return fmt.Sprintf("?? (%d)", op)
}

// answer prints the answer r, or its data alone for -Q.
func (d *drill) answer(r *reply) {
	if d.verbose == quiet {
		for i := range r.m.Answer {
			d.printf("%s\n", r.m.Answer[i].Text(dnsclient.LDNS, style))
		}
		return
	}
	d.message(r)
	if r.m.Has(dnsclient.FlagTC) {
		d.printf("\n;; WARNING: The answer packet was truncated; you might want to\n" +
			";; query again with TCP (-t argument), or EDNS0 (-b for buffer size)\n")
	}
}

// showQuery prints the query q, as -V 5 does. ldns prints it before it has an
// ID and a size.
func (d *drill) showQuery(q *dnsclient.Query) {
	b, err := q.Pack()
	if err != nil {
		return
	}
	m, err := dnsclient.Read(b)
	if err != nil {
		return
	}
	m.ID, m.Size = 0, 0
	now := d.inv.Now()
	d.message(&reply{m: m, sent: now, got: now})
}

// message prints the message of r.
func (d *drill) message(r *reply) {
	m := r.m
	var flags strings.Builder
	for _, f := range flagNames {
		if m.Has(f.bit) {
			flags.WriteString(" " + f.name)
		}
	}
	d.printf(";; ->>HEADER<<- opcode: %s, rcode: %s, id: %d\n;; flags:%s ; QUERY: %d, ANSWER: %d, AUTHORITY: %d, ADDITIONAL: %d \n",
		opcodeName(m.Opcode()), rcodeName(int(m.Flags&0xf)), m.ID, flags.String(),
		len(m.Question), len(m.Answer), len(m.Authority), len(m.Additional))
	d.printf(";; QUESTION SECTION:\n")
	for _, q := range m.Question {
		d.printf(";; %s\t%s\t%s\n", q.Name.LDNS(), dnsclient.Class(q.Class), dnsclient.LDNS.Type(q.Type))
	}
	d.printf("\n;; ANSWER SECTION:\n")
	d.records(m.Answer)
	d.printf("\n;; AUTHORITY SECTION:\n")
	d.records(m.Authority)
	d.printf("\n;; ADDITIONAL SECTION:\n")
	d.records(m.Additional)
	d.printf("\n;; Query time: %d msec\n", max(r.got.Sub(r.sent), 0).Milliseconds())
	if m.EDNS != nil {
		d.edns(m)
	}
	if r.from.IsValid() {
		d.printf(";; SERVER: %s\n", r.from)
	}
	d.printf(";; WHEN: %s\n;; MSG SIZE  rcvd: %d\n", r.sent.In(d.inv.Zone()).Format(ctime), m.Size)
}

// edns prints the record OPT of m.
func (d *drill) edns(m *dnsclient.Message) {
	e := m.EDNS
	d.printf(";; EDNS: version %d; flags:", e.Version)
	if e.Flags&dnsclient.FlagDO != 0 {
		d.printf(" do")
	}
	d.printf(" ;")
	if rc := m.Rcode() &^ 0xf; rc != 0 {
		d.printf(" ext-rcode: %d ;", rc)
	}
	d.printf(" udp: %d\n", e.Size)
	for _, o := range e.Options {
		d.printf("; %s\n", optionText(o))
	}
}

// hexBytes returns b in hexadecimal, with a space between two bytes.
func hexBytes(b []byte) string {
	s := hex.EncodeToString(b)
	var out strings.Builder
	for i := 0; i < len(s); i += 2 {
		if i > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(s[i : i+2])
	}
	return out.String()
}

// optionText returns the text of the option o. ldns has names for the options
// up to 17. This drill also prints the ones that ldns reads wrong.
func optionText(o dnsclient.Option) string {
	b := o.Data
	switch {
	case o.Code == 3:
		var text strings.Builder
		for _, c := range b {
			if c >= ' ' && c <= '~' {
				text.WriteByte(c)
			}
		}
		return "NSID: " + hexBytes(b) + " (" + text.String() + ")"
	case o.Code == 8:
		if s, ok := dnsclient.SubnetText(b); ok {
			host, scope := s[:strings.LastIndexByte(s, '/')], s[strings.LastIndexByte(s, '/'):]
			return "CLIENT SUBNET: " + host + " scope " + scope
		}
		return "CLIENT SUBNET: " + hexBytes(b)
	case o.Code == 9 && len(b) == 4:
		return fmt.Sprintf("EXPIRE: %d", binary.BigEndian.Uint32(b))
	case o.Code == 9 && len(b) == 0:
		return "EXPIRE:"
	case o.Code == 11 && len(b) == 0:
		return "KEEPALIVE:no timeout value (only valid for client option)"
	case o.Code == 10:
		return "COOKIE: " + hexBytes(b)
	case o.Code == 11 && len(b) == 2:
		return fmt.Sprintf("KEEPALIVE:timeout value in units of 100ms %d", binary.BigEndian.Uint16(b))
	case o.Code == 12:
		return "PADDING: " + hexBytes(b)
	case o.Code == 14 && len(b)%2 == 0:
		s := "KEY TAG:"
		for ; len(b) > 0; b = b[2:] {
			s += fmt.Sprintf(" %d", binary.BigEndian.Uint16(b))
		}
		return s
	case o.Code == 15 && len(b) >= 2:
		c := binary.BigEndian.Uint16(b)
		s := "EDE: " + hexBytes(b[:2])
		if name, ok := dns.ExtendedErrorToString[c]; ok {
			s = fmt.Sprintf("EDE: %d (%s)", c, name)
		}
		if len(b) > 2 {
			s += ": " + hexBytes(b[2:]) + " (" + dnsclient.Printable(string(b[2:])) + ")"
		}
		return s
	}
	return fmt.Sprintf("OPT=%d: %s", o.Code, hexBytes(b))
}
