//go:build !tinygo && !js && !wasip1

package dig

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"

	"codeberg.org/miekg/dns"

	"github.com/xo/hail/applets/internal/dnsclient"
)

// The codes of the options of EDNS that dig prints in a form of their own.
const (
	optLLQ       = 1
	optLease     = 2
	optNSID      = 3
	optSubnet    = 8
	optExpire    = 9
	optCookie    = 10
	optKeepAlive = 11
	optPadding   = 12
	optChain     = 13
	optKeyTag    = 14
	optEDE       = 15
	optReport    = 18
)

// optionNames holds the names of the options in the output of dig.
var optionNames = map[uint16]string{
	optLLQ: "LLQ", optLease: "UPDATE-LEASE", optNSID: "NSID", 5: "DAU", 6: "DHU", 7: "N3U",
	optSubnet: "CLIENT-SUBNET", optExpire: "EXPIRE", optCookie: "COOKIE",
	optKeepAlive: "TCP-KEEPALIVE", optPadding: "PADDING", optChain: "CHAIN",
	optKeyTag: "KEY-TAG", optEDE: "EDE", 16: "CLIENT-TAG", 17: "SERVER-TAG",
	optReport: "Report-Channel", 19: "ZONEVERSION",
}

// greet prints the greeting of l, once.
func (d *dig) greet(l *lookup) {
	if d.cmd && !d.yaml {
		d.printf("%s", l.greeting)
	}
	if !l.showSearch {
		l.greeting = ""
	}
}

// message prints the answer r, or the query r that dig sent.
func (d *dig) message(l *lookup, r *reply, query bool) {
	switch {
	case d.yaml:
		d.yamlMessage(l, r, query)
		if (l.nsSearch || d.short) && !query {
			d.shortAnswer(l, r)
		}
		return
	case !query && (d.short || l.nsSearch):
		d.shortAnswer(l, r)
		return
	}
	m := r.m
	d.greet(l)
	d.body(l, m, query)
	switch {
	case query && l.stats:
		d.printf(";; QUERY SIZE: %d\n\n", m.Size)
	case query:
	case l.stats:
		d.statistics(l, r)
		d.printf(";; MSG SIZE  rcvd: %d\n\n", m.Size)
	case l.identify:
		d.printf(";; Received %d bytes from %s(%s) in %s\n\n", m.Size,
			place(d.addrPort(r.from, r.via)), dnsclient.Printable(r.from.name), elapsed(l, r, "ms", "us"))
	}
}

// body prints the parts of the message m, without the lines about its way.
func (d *dig) body(l *lookup, m *dnsclient.Message, query bool) {
	if l.comments {
		d.header(l, m, query)
	}
	if m.EDNS != nil && l.comments {
		d.pseudo(l, m)
	}
	if l.question && (query || len(m.Question) > 0) {
		if l.comments {
			d.printf(";; QUESTION SECTION:\n")
		}
		for _, q := range m.Question {
			d.printf("%s\n", questionLine(l, q))
		}
		if l.comments {
			d.printf("\n")
		}
	}
	d.section(l, "ANSWER", m.Answer, l.answer)
	d.section(l, "AUTHORITY", m.Authority, l.authority)
	d.section(l, "ADDITIONAL", m.Additional, l.additional)
}

// elapsed returns the time that the answer r took, in the unit that l asks
// for.
func elapsed(l *lookup, r *reply, ms, us string) string {
	t := max(r.got.Sub(r.sent), 0)
	if l.usec {
		return fmt.Sprintf("%d %s", t.Microseconds(), us)
	}
	return fmt.Sprintf("%d %s", t.Milliseconds(), ms)
}

// statistics prints the lines about the answer r, without its size.
func (d *dig) statistics(l *lookup, r *reply) {
	via := r.via.String()
	if l.get && (r.via == dnsclient.HTTPS || r.via == dnsclient.HTTP) {
		via += "-GET"
	}
	d.printf(";; Query time: %s\n;; SERVER: %s(%s) (%s)\n;; WHEN: %s\n",
		elapsed(l, r, "msec", "usec"), place(d.addrPort(r.from, r.via)), dnsclient.Printable(r.from.name), via,
		d.inv.Now().In(d.inv.Zone()).Format("Mon Jan 02 15:04:05 MST 2006"))
}

// flagNames holds the flags of a header in the order of dig.
var flagNames = []struct {
	bit  uint16
	name string
}{
	{dnsclient.FlagQR, "qr"}, {dnsclient.FlagAA, "aa"}, {dnsclient.FlagTC, "tc"}, {dnsclient.FlagRD, "rd"},
	{dnsclient.FlagRA, "ra"}, {dnsclient.FlagAD, "ad"}, {dnsclient.FlagCD, "cd"},
}

// flags returns the names of the flags of m, each after a space.
func flags(m *dnsclient.Message) string {
	var s strings.Builder
	for _, f := range flagNames {
		if m.Has(f.bit) {
			s.WriteString(" " + f.name)
		}
	}
	return s.String()
}

// ednsFlags returns the names of the flags of the record OPT e, and the bits
// without a name.
func ednsFlags(e *dnsclient.EDNS) (names string, rest uint16) {
	rest = e.Flags
	if rest&dnsclient.FlagDO != 0 {
		names += " do"
	}
	if rest&dnsclient.FlagCO != 0 {
		names += " co"
	}
	return names, rest &^ (dnsclient.FlagDO | dnsclient.FlagCO)
}

// header prints the header of m.
func (d *dig) header(l *lookup, m *dnsclient.Message, query bool) {
	title := "Got answer"
	if query {
		title = "Sending"
	}
	d.printf(";; %s:\n;; ->>HEADER<<- opcode: %s, status: %s, id: %d\n;; flags:%s;",
		title, dnsclient.Opcode(m.Opcode()), dnsclient.Rcode(m.Rcode()), m.ID, flags(m))
	if m.Has(dnsclient.FlagZ) {
		d.printf(" MBZ: 0x4;")
	}
	d.printf(" QUERY: %d, ANSWER: %d, AUTHORITY: %d, ADDITIONAL: %d\n",
		m.Count(0), m.Count(1), m.Count(2), m.Count(3))
	if !query {
		if m.Has(dnsclient.FlagRD) && !m.Has(dnsclient.FlagRA) {
			d.printf(";; WARNING: recursion requested but not available\n")
		}
		if m.Extra > 0 {
			plural := "s"
			if m.Extra == 1 {
				plural = ""
			}
			d.printf(";; WARNING: Message has %d extra byte%s at end\n", m.Extra, plural)
		}
		if rc := m.Rcode(); l.edns >= 0 && m.EDNS == nil && (rc == dnsclient.RcodeFormErr || rc == dnsclient.RcodeNotImp) {
			without := ""
			if l.dnssec {
				without = "+nodnssec "
			}
			d.printf("\n;; WARNING: EDNS query returned status %s - retry with '%s+noedns'\n", dnsclient.Rcode(rc), without)
		}
	}
	d.printf("\n")
}

// printable returns c, or a dot when it is not a printable character.
func printable(c byte) byte {
	if c < ' ' || c > '~' {
		return '.'
	}
	return c
}

// hexText returns b in hexadecimal, and as text in parentheses.
func hexText(b []byte) string {
	var h, a strings.Builder
	for _, c := range b {
		h.WriteString(hex.EncodeToString([]byte{c}) + " ")
		a.WriteByte(printable(c))
	}
	return h.String() + `("` + a.String() + `")`
}

// pseudo prints the record OPT of m.
func (d *dig) pseudo(l *lookup, m *dnsclient.Message) {
	e := m.EDNS
	names, rest := ednsFlags(e)
	d.printf(";; OPT PSEUDOSECTION:\n; EDNS: version: %d, flags:%s;", e.Version, names)
	if rest != 0 {
		d.printf(" MBZ: 0x%04x,", rest)
	}
	d.printf(" udp: %d\n", e.Size)
	for _, o := range e.Options {
		name, ok := optionNames[o.Code]
		if !ok {
			name = fmt.Sprintf("OPT=%d", o.Code)
		}
		s := d.optionText(l, m, o)
		if s != "" {
			s = " " + s
		}
		d.printf("; %s:%s\n", name, s)
	}
}

// optionText returns the text of the option o of the message m.
func (d *dig) optionText(l *lookup, m *dnsclient.Message, o dnsclient.Option) string {
	b := o.Data
	if len(b) == 0 {
		return ""
	}
	switch {
	case o.Code == optLLQ && len(b) == 18:
		return fmt.Sprintf("Version: %d, Opcode: %d, Error: %d, Identifier: %d, Lifetime: %d",
			binary.BigEndian.Uint16(b), binary.BigEndian.Uint16(b[2:]), binary.BigEndian.Uint16(b[4:]),
			binary.BigEndian.Uint64(b[6:]), binary.BigEndian.Uint32(b[14:]))
	case o.Code == optLease && len(b) == 4:
		v := binary.BigEndian.Uint32(b)
		return fmt.Sprintf("%d (%s)", v, dnsclient.LongDuration(v))
	case o.Code == optLease && len(b) == 8:
		v, k := binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:])
		return fmt.Sprintf("%d/%d (%s/%s)", v, k, dnsclient.LongDuration(v), dnsclient.LongDuration(k))
	case o.Code == optSubnet:
		if s, ok := dnsclient.SubnetText(b); ok {
			return s
		}
		s, _, _ := strings.Cut(hexText(b), "(")
		return s
	case o.Code == optExpire && len(b) == 4:
		v := binary.BigEndian.Uint32(b)
		return fmt.Sprintf("%d (%s)", v, dnsclient.LongDuration(v))
	case o.Code == optCookie:
		s := hex.EncodeToString(b)
		if state := d.cookieState(l, m, b); state != "" {
			s += " (" + state + ")"
		}
		return s
	case o.Code == optKeepAlive && len(b) == 2:
		v := binary.BigEndian.Uint16(b)
		return fmt.Sprintf("%d.%d secs", v/10, v%10)
	case o.Code == optPadding:
		return fmt.Sprintf("(%d bytes)", len(b))
	case o.Code == optChain, o.Code == optReport:
		if n, ok := dnsclient.WireName(b); ok {
			return `"` + n.String() + `"`
		}
	case o.Code == optKeyTag && len(b)%2 == 0:
		var s []string
		for ; len(b) > 0; b = b[2:] {
			s = append(s, fmt.Sprint(binary.BigEndian.Uint16(b)))
		}
		return strings.Join(s, ", ")
	case o.Code == optEDE && len(b) >= 2:
		s := edeText(b)
		if len(b) > 2 {
			s += ": (" + plain(b[2:]) + ")"
		}
		return s
	}
	return hexText(b)
}

// plain returns b with a dot for each byte that is not a printable character.
func plain(b []byte) string {
	s := make([]byte, len(b))
	for i, c := range b {
		s[i] = printable(c)
	}
	return string(s)
}

// edeText returns the code of an extended error of RFC 8914, with its name.
func edeText(b []byte) string {
	c := binary.BigEndian.Uint16(b)
	if s, ok := dns.ExtendedErrorToString[c]; ok {
		return fmt.Sprintf("%d (%s)", c, s)
	}
	return fmt.Sprint(c)
}

// cookieState says what the cookie b of the answer m means.
func (d *dig) cookieState(l *lookup, m *dnsclient.Message, b []byte) string {
	if !m.Has(dnsclient.FlagQR) || !l.cookie {
		return ""
	}
	own := d.clientCookie(l)
	switch {
	case len(b) >= 8 && len(own) == 8 && string(b[:8]) == string(own):
		if len(b) == 8 {
			return "echoed"
		}
		return "good"
	}
	return "bad"
}

// style returns the form of the records of l.
func (d *dig) style(l *lookup) dnsclient.Style {
	s := dnsclient.Style{
		Multiline: l.multiline,
		Comments:  l.rrcomments > 0 || l.rrcomments == 0 && l.multiline,
		NoCrypto:  l.noCrypto, Unknown: l.unknown, ExpandAAAA: l.expandAAAA,
		Split: d.split,
	}
	if s.Split < 0 {
		s.Split = 56
		if l.multiline {
			s.Split = 44
		}
	}
	return s
}

// line builds a line of fields that start at columns.
type line struct {
	s   strings.Builder
	col int
}

// add writes s.
func (w *line) add(s string) {
	w.s.WriteString(s)
	w.col += len(s)
}

// to moves to the column col with tabs, or writes one space when the line is
// already there.
func (w *line) to(col int) {
	if w.col >= col {
		// BIND writes the one blank before a multiple of 8 as a tab.
		if col = w.col + 1; col%8 != 0 {
			w.add(" ")
			return
		}
	}
	for w.col < col {
		w.s.WriteByte('\t')
		w.col = w.col/8*8 + 8
	}
}

// columns returns the columns of the class, the type and the data.
func columns(l *lookup) (class, typ, data int) {
	switch {
	case l.multiline || l.noTTL && l.noClass:
		return 24, 24, 32
	case l.noTTL:
		return 24, 32, 40
	case l.noClass:
		return 32, 32, 40
	}
	return 32, 40, 48
}

// questionLine returns the line of the question q.
func questionLine(l *lookup, q dnsclient.Question) string {
	var w line
	class, typ, _ := columns(l)
	if l.noClass && !l.noTTL && !l.multiline {
		class = 24
	}
	w.s.WriteByte(';')
	w.add(q.Name.String())
	w.to(class)
	w.add(dnsclient.Class(q.Class))
	w.to(typ)
	w.add(dnsclient.BIND.Type(q.Type))
	return w.s.String()
}

// recordLine returns the line of the record r.
func (d *dig) recordLine(l *lookup, r *dnsclient.Record) string {
	var w line
	class, typ, data := columns(l)
	w.add(r.Name.String())
	ttl, cl, t := fmt.Sprint(r.TTL), dnsclient.Class(r.Class), dnsclient.BIND.Type(r.Type)
	if l.ttlUnits {
		ttl = dnsclient.ShortDuration(r.TTL)
	}
	if l.unknown {
		cl, t = fmt.Sprintf("CLASS%d", r.Class), fmt.Sprintf("TYPE%d", r.Type)
	}
	if !l.noTTL {
		w.to(24)
		w.add(ttl)
	}
	if !l.noClass {
		w.to(class)
		w.add(cl)
	}
	w.to(typ)
	w.add(t)
	w.to(data)
	w.add(r.Text(dnsclient.BIND, d.style(l)))
	return w.s.String()
}

// section prints the records rs under the name name, when on is true.
func (d *dig) section(l *lookup, name string, rs []dnsclient.Record, on bool) {
	if !on || len(rs) == 0 {
		return
	}
	if l.comments {
		d.printf(";; %s SECTION:\n", name)
	}
	for i := range rs {
		d.printf("%s\n", d.recordLine(l, &rs[i]))
	}
	if l.comments {
		d.printf("\n")
	}
}

// shortAnswer prints the data of the answers of r.
func (d *dig) shortAnswer(l *lookup, r *reply) {
	st := d.style(l)
	st.Multiline = false
	if d.split < 0 {
		st.Split = 56
	}
	st.Comments = l.rrcomments > 0
	for i := range r.m.Answer {
		rec := &r.m.Answer[i]
		if l.trace || l.nsSearch {
			d.printf("%s ", dnsclient.BIND.Type(rec.Type))
		}
		d.printf("%s", rec.Text(dnsclient.BIND, st))
		if l.identify {
			d.printf(" from server %s in %s.", r.from.addr, elapsed(l, r, "ms", "us"))
		}
		d.printf("\n")
	}
}

// yamlMessage prints the message r as YAML.
func (d *dig) yamlMessage(l *lookup, r *reply, query bool) {
	const stamp = "2006-01-02T15:04:05.000Z"
	m := r.m
	kind, data := "AUTH", "response"
	if m.Has(dnsclient.FlagRD) {
		kind = "RECURSIVE"
	}
	if query {
		data = "query"
	}
	d.printf("- type: MESSAGE\n  message:\n    type: %s_%s\n    query_time: !!timestamp %s\n",
		kind, strings.ToUpper(data), r.sent.UTC().Format(stamp))
	if !query {
		d.printf("    response_time: !!timestamp %s\n", r.got.UTC().Format(stamp))
	}
	to := d.addrPort(r.from, r.via)
	family, from := "INET", "0.0.0.0"
	if to.Addr().Is6() {
		family, from = "INET6", "::0"
	}
	if a := d.source.Addr(); a.IsValid() {
		from = a.String()
	}
	protocol := "TCP"
	if r.via == dnsclient.UDP {
		protocol = "UDP"
	}
	d.printf("    message_size: %db\n    socket_family: %s\n    socket_protocol: %s\n"+
		"    response_address: \"%s\"\n    response_port: %d\n    query_address: \"%s\"\n    query_port: %d\n",
		m.Size, family, protocol, to.Addr(), to.Port(), from, d.source.Port())
	d.printf("    %s_message_data:\n      opcode: %s\n      status: %s\n      id: %d\n      flags:%s\n"+
		"      QUESTION: %d\n      ANSWER: %d\n      AUTHORITY: %d\n      ADDITIONAL: %d\n",
		data, dnsclient.Opcode(m.Opcode()), dnsclient.Rcode(m.Rcode()), m.ID, flags(m),
		m.Count(0), m.Count(1), m.Count(2), m.Count(3))
	if m.EDNS != nil && l.comments {
		d.yamlPseudo(l, m)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	if l.question && len(m.Question) > 0 {
		d.printf("      QUESTION_SECTION:\n")
		for _, q := range m.Question {
			d.printf("        - %s\n", quote(fmt.Sprintf("%s %s %s", q.Name, dnsclient.Class(q.Class), dnsclient.BIND.Type(q.Type))))
		}
	}
	st := d.style(l)
	st.Multiline, st.Comments = false, false
	for _, s := range []struct {
		name string
		rs   []dnsclient.Record
		on   bool
	}{{"ANSWER", m.Answer, l.answer && !l.nsSearch && !d.short}, {"AUTHORITY", m.Authority, l.authority}, {"ADDITIONAL", m.Additional, l.additional}} {
		if !s.on || len(s.rs) == 0 {
			continue
		}
		d.printf("      %s_SECTION:\n", s.name)
		for i := range s.rs {
			r := &s.rs[i]
			d.printf("        - %s\n", quote(fmt.Sprintf("%s %d %s %s %s", r.Name, r.TTL,
				dnsclient.Class(r.Class), dnsclient.BIND.Type(r.Type), r.Text(dnsclient.BIND, st))))
		}
	}
}

// yamlPseudo prints the record OPT of m as YAML.
func (d *dig) yamlPseudo(l *lookup, m *dnsclient.Message) {
	e := m.EDNS
	names, rest := ednsFlags(e)
	d.printf("      OPT_PSEUDOSECTION:\n        EDNS:\n          version: %d\n          flags:%s\n", e.Version, names)
	if rest != 0 {
		d.printf("          MBZ: 0x%04x\n", rest)
	}
	d.printf("          udp: %d\n", e.Size)
	for _, o := range e.Options {
		name, ok := optionNames[o.Code]
		if !ok {
			name = fmt.Sprintf("OPT=%d", o.Code)
		}
		switch {
		case o.Code == optCookie && len(o.Data) >= 8:
			d.printf("          COOKIE:\n            CLIENT: %x\n", o.Data[:8])
			if len(o.Data) > 8 {
				d.printf("            SERVER: %x\n", o.Data[8:])
			}
			if state := d.cookieState(l, m, o.Data); state != "" {
				d.printf("            STATUS: %s\n", state)
			}
		case o.Code == optEDE && len(o.Data) >= 2:
			d.printf("          EDE:\n            INFO-CODE: %s\n", edeText(o.Data))
			// dig ends a code without a text with an empty line.
			text := "\n"
			if len(o.Data) > 2 {
				text = fmt.Sprintf("            EXTRA-TEXT: %q\n", plain(o.Data[2:]))
			}
			d.printf("%s", text)
		default:
			s := d.optionText(l, m, o)
			if s != "" {
				s = " " + s
			}
			d.printf("          %s:%s\n", name, s)
		}
	}
}
