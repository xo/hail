//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Style says how the text of the data of a record looks.
type Style struct {
	// LDNS asks for the form of ldns, which drill prints, and not for the
	// form of BIND. The other fields matter only for BIND.
	LDNS bool
	// Multiline spreads a long record over lines, with parentheses.
	Multiline bool
	// Comments adds the comments of a key and of a SOA.
	Comments bool
	// NoCrypto leaves out keys and signatures.
	NoCrypto bool
	// Unknown gives the data in the form of RFC 3597.
	Unknown bool
	// ExpandAAAA writes each digit of an IPv6 address.
	ExpandAAAA bool
	// Split is the width of a piece of a long value, or 0 for one piece.
	Split int
}

// layouts holds the fields of the data of each type that the package prints.
// A letter stands for a field:
//
//	b h w  a number of 8, 16 or 32 bits
//	n      a name
//	t      a type
//	s S    a string, and all strings up to the end
//	r      the rest as one string
//	4 6    an address of IPv4 and of IPv6
//	i      64 bits as four groups of hexadecimal digits
//	e      the rest as octets with dashes
//	X Y Z  the rest in hexadecimal, in Base64, and in hexadecimal after 0x
//	T      the types of the bitmap up to the end
//
// Another letter is a form of one type, which rdata.special knows.
var layouts = map[uint16]string{
	1: "4", 2: "n", 3: "n", 4: "n", 5: "n", 6: "O", 7: "n", 8: "n", 9: "n",
	12: "n", 13: "ss", 14: "nn", 15: "hn", 16: "S", 17: "nn", 18: "hn", 19: "s",
	20: "S", 21: "hn", 22: "Z", 23: "n", 24: "R", 25: "K", 26: "hnn", 27: "GGG",
	28: "6", 29: "L", 33: "hhhn", 35: "hhsssn", 36: "hn", 37: "C", 39: "n",
	42: "A", 43: "D", 44: "F", 45: "I", 46: "R", 47: "nT", 48: "K", 49: "H",
	50: "3", 51: "P", 52: "U", 53: "U", 55: "J", 56: "S", 57: "K", 58: "nn",
	59: "D", 60: "K", 61: "Y", 62: "whT", 63: "M", 64: "V", 65: "V", 99: "S",
	66: "tbhn", 104: "hi", 105: "h4", 106: "hi", 107: "hn", 108: "e", 109: "e",
	256: "hhr", 257: "c", 258: "S", 260: "E", 261: "Q", 262: "S", 32768: "D", 32769: "D",
}

// ldnsLacks holds the types of layouts that ldns prints in the form of RFC
// 3597.
var ldnsLacks = map[uint16]bool{56: true, 57: true, 258: true, 32768: true}

// Data returns the data of the record in the form of the wire, with each name
// in full.
func (r *Record) Data() []byte {
	c := &rdata{msg: r.msg, off: r.off}
	for _, l := range layouts[r.Type] {
		switch l {
		case 'b':
			c.skip(1)
		case 'h', 't':
			c.skip(2)
		case 's':
			c.str()
		case 'n':
			c.full()
		case 'O':
			c.full()
			c.full()
		case 'R':
			c.skip(18)
			c.full()
		default:
			c.rest()
		}
	}
	c.rest()
	if c.bad {
		return r.msg[r.off:]
	}
	return c.wire
}

// Text returns the text of the data of the record in the style s. n holds the
// names of the types.
func (r *Record) Text(n *Names, s Style) string {
	if _, ok := layouts[r.Type]; !ok || s.Unknown || s.LDNS && ldnsLacks[r.Type] {
		return r.unknown(s)
	}
	if t, ok := r.known(n, s); ok {
		return t
	}
	return r.unknown(s)
}

// known returns the text of the data as its type gives it. ok is false when
// the data is wrong.
func (r *Record) known(n *Names, s Style) (text string, ok bool) {
	layout := layouts[r.Type]
	if r.Class != ClassIN && strings.ContainsAny(layout, "46") {
		return "", false
	}
	d := r.parse(n, s)
	return d.String(), !d.bad && d.off == len(d.msg)
}

// parse reads the data as its type gives it.
func (r *Record) parse(n *Names, s Style) *rdata {
	d := &rdata{msg: r.msg, off: r.off, style: s, names: n, typ: r.Type}
	for _, l := range layouts[r.Type] {
		d.field(l)
	}
	return d
}

// Target returns the name that the data of the record holds alone, as for NS,
// CNAME and PTR.
func (r *Record) Target() (Name, bool) {
	if layouts[r.Type] != "n" {
		return "", false
	}
	n, end, err := readName(r.msg, r.off)
	return n, err == nil && end == len(r.msg)
}

// Printable returns s with an escape for each byte that is not a printable
// character of ASCII, for text that goes to a terminal.
func Printable(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; c < ' ' || c > '~' {
			fmt.Fprintf(&b, `\%03d`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// valid reports whether the data of the record is right for its type.
func (r *Record) valid() bool {
	if _, ok := layouts[r.Type]; !ok || r.Class != ClassIN {
		return true
	}
	_, ok := r.known(BIND, Style{})
	return ok
}

// unknown returns the data in the form of RFC 3597.
func (r *Record) unknown(s Style) string {
	b := r.Data()
	d := &rdata{style: s}
	d.word(`\#`)
	d.word(strconv.Itoa(len(b)))
	if len(b) > 0 {
		d.open()
		d.blob(d.hex(b))
		d.close()
	}
	return d.String()
}

// rdata reads the data of a record and writes its text.
type rdata struct {
	msg   []byte
	off   int
	wire  []byte
	bad   bool
	style Style
	names *Names
	typ   uint16
	// short says that the data ends too early.
	short bool

	out   strings.Builder
	fresh bool // whether the output is at the start of a line
}

// String returns the text that d wrote.
func (d *rdata) String() string {
	return d.out.String()
}

// take returns the next n bytes of the data, or bytes of zero and marks d as
// bad when there are fewer.
func (d *rdata) take(n int) []byte {
	if n < 0 || d.off+n > len(d.msg) {
		d.bad, d.short = true, true
		d.off = len(d.msg)
		return make([]byte, min(max(n, 0), 16))
	}
	b := d.msg[d.off : d.off+n]
	d.off += n
	return b
}

func (d *rdata) u8() byte    { return d.take(1)[0] }
func (d *rdata) u16() uint16 { return binary.BigEndian.Uint16(d.take(2)) }
func (d *rdata) u32() uint32 { return binary.BigEndian.Uint32(d.take(4)) }

// left returns the rest of the data.
func (d *rdata) left() []byte { return d.take(len(d.msg) - d.off) }

// name reads a name.
func (d *rdata) name() Name {
	n, off, err := readName(d.msg, d.off)
	if err != nil {
		d.bad = true
		d.off = len(d.msg)
		return Root
	}
	d.off = off
	return n
}

// skip copies n bytes to the form of the wire.
func (d *rdata) skip(n int) { d.wire = append(d.wire, d.take(n)...) }

// str copies a string to the form of the wire.
func (d *rdata) str() {
	n := d.u8()
	d.wire = append(append(d.wire, n), d.take(int(n))...)
}

// full copies a name to the form of the wire, in full.
func (d *rdata) full() { d.wire = append(d.wire, d.name()...) }

// rest copies the rest to the form of the wire.
func (d *rdata) rest() { d.wire = append(d.wire, d.left()...) }

// word writes s after a space.
func (d *rdata) word(s string) {
	if d.out.Len() > 0 && !d.fresh {
		d.out.WriteByte(' ')
	}
	d.fresh = false
	d.out.WriteString(s)
}

// num writes a number.
func (d *rdata) num(v uint64) { d.word(strconv.FormatUint(v, 10)) }

// open writes the parenthesis that starts the lines of a record.
func (d *rdata) open() {
	if d.style.Multiline {
		d.word("(")
	}
}

// close writes the parenthesis that ends the lines of a record.
func (d *rdata) close() {
	if d.style.Multiline {
		d.word(")")
	}
}

// lineIndent starts each further line of a record.
const lineIndent = "\n\t\t\t\t"

// line starts a new line of the record.
func (d *rdata) line() {
	if d.style.Multiline {
		d.out.WriteString(lineIndent)
		d.fresh = true
	}
}

// blob writes a long value in pieces of the width of the style.
func (d *rdata) blob(s string) {
	w := d.style.Split
	if w <= 0 || d.style.LDNS {
		d.word(s)
		return
	}
	for i := 0; i < len(s); i += w {
		if i > 0 {
			d.line()
		}
		d.word(s[i:min(i+w, len(s))])
	}
}

// secret writes the value s, or omitted when the style leaves out keys.
func (d *rdata) secret(s, omitted string) {
	if d.style.NoCrypto {
		d.word(omitted)
		return
	}
	d.blob(s)
}

// hex returns b in hexadecimal, in the case that the program uses.
func (d *rdata) hex(b []byte) string {
	s := hex.EncodeToString(b)
	if d.style.LDNS {
		return s
	}
	return strings.ToUpper(s)
}

// nameWord reads a name and writes it.
func (d *rdata) nameWord() { d.wordOf(d.name()) }

// wordOf writes the name n.
func (d *rdata) wordOf(n Name) {
	if d.style.LDNS {
		d.word(n.LDNS())
		return
	}
	d.word(n.String())
}

// quoted returns b as a string in quotes, with an escape for each byte that
// is not a printable character.
func quoted(b []byte) string {
	var s strings.Builder
	s.WriteByte('"')
	for _, c := range b {
		switch {
		case c == '"' || c == '\\':
			s.WriteByte('\\')
			s.WriteByte(c)
		case c < ' ' || c > '~':
			fmt.Fprintf(&s, `\%03d`, c)
		default:
			s.WriteByte(c)
		}
	}
	s.WriteByte('"')
	return s.String()
}

// bare returns b as quoted does, without the quotes when it holds no space.
func bare(b []byte) string {
	s := quoted(b)
	if len(b) == 0 || strings.Contains(s, " ") {
		return s
	}
	return s[1 : len(s)-1]
}

// field reads the field of the letter l and writes it.
func (d *rdata) field(l rune) {
	switch l {
	case 'b':
		d.num(uint64(d.u8()))
	case 'h':
		d.num(uint64(d.u16()))
	case 'w':
		d.num(uint64(d.u32()))
	case 'n':
		d.nameWord()
	case 't':
		d.word(d.names.Type(d.u16()))
	case 's':
		d.word(quoted(d.take(int(d.u8()))))
	case 'S':
		d.strings(quoted)
	case 'r':
		d.word(quoted(d.left()))
	case '4':
		d.word(netip.AddrFrom4([4]byte(d.take(4))).String())
	case '6':
		d.word(d.ip6([16]byte(d.take(16)), d.style.ExpandAAAA))
	case 'i':
		d.groups(d.take(8))
	case 'e':
		b := d.left()
		if len(b) != 6 && len(b) != 8 {
			d.bad = true
		}
		s := make([]string, len(b))
		for i, c := range b {
			s[i] = fmt.Sprintf("%02x", c)
		}
		d.word(strings.Join(s, "-"))
	case 'Y':
		d.open()
		d.secret(base64.StdEncoding.EncodeToString(d.left()), "[omitted]")
		d.close()
	case 'Z':
		d.word("0x" + d.hex(d.left()))
	case 'T':
		d.types()
	default:
		d.special(l)
	}
}

// strings writes all strings up to the end, in the form of the function form.
func (d *rdata) strings(form func([]byte) string) {
	if d.off == len(d.msg) {
		d.bad = true
	}
	for d.off < len(d.msg) {
		d.word(form(d.take(int(d.u8()))))
	}
}

// ip6 returns the text of an address of IPv6.
func (d *rdata) ip6(b [16]byte, expand bool) string {
	a := netip.AddrFrom16(b)
	if expand {
		return a.StringExpanded()
	}
	// The programs write the last 32 bits of an address that is compatible
	// with IPv4 as an address of IPv4.
	for _, c := range b[:12] {
		if c != 0 {
			return a.String()
		}
	}
	if b[12] == 0 && b[13] == 0 {
		return a.String()
	}
	return "::" + netip.AddrFrom4([4]byte(b[12:])).String()
}

// groups writes the 64 bits b as four groups.
func (d *rdata) groups(b []byte) {
	form := "%x:%x:%x:%x"
	if d.style.LDNS {
		form = "%04x:%04x:%04x:%04x"
	}
	u := binary.BigEndian.Uint16
	d.word(fmt.Sprintf(form, u(b), u(b[2:]), u(b[4:]), u(b[6:])))
}

// types writes the names of the types of a bitmap of RFC 4034.
func (d *rdata) types() {
	for d.off < len(d.msg) {
		window, n := int(d.u8()), int(d.u8())
		if n < 1 || n > 32 {
			d.bad = true
			return
		}
		for i, c := range d.take(n) {
			for bit := range 8 {
				if c&(0x80>>bit) != 0 {
					d.word(d.names.Type(uint16(window<<8 | i<<3 | bit)))
				}
			}
		}
	}
	if d.style.LDNS {
		d.out.WriteByte(' ')
	}
}

// special reads the data that the letter l stands for and writes it.
func (d *rdata) special(l rune) {
	switch l {
	case 'O':
		d.soa()
	case 'R':
		d.signature()
	case 'K':
		d.key()
	case 'G':
		b := d.take(int(d.u8()))
		if d.style.LDNS {
			d.word(bare(b))
		} else {
			d.word(quoted(b))
		}
	case 'L':
		d.location()
	case 'C':
		d.certificate()
	case 'A':
		d.prefixes()
	case 'D', 'U':
		// DS and its kin have a key tag of 16 bits, and TLSA a usage of 8.
		if l == 'D' {
			d.field('h')
		} else {
			d.field('b')
		}
		d.field('b')
		d.field('b')
		d.digest(l == 'D')
	case 'F':
		d.field('b')
		d.field('b')
		d.digest(false)
	case 'M':
		d.field('w')
		d.field('b')
		d.field('b')
		d.digest(true)
	case 'I':
		d.gateway()
	case 'E':
		d.relay()
	case 'H':
		d.dhcid()
	case '3':
		d.nsec3()
	case 'P':
		d.field('b')
		d.field('b')
		d.field('h')
		d.salt()
		if d.style.LDNS {
			d.out.WriteByte(' ')
		}
	case 'J':
		d.hip()
	case 'V':
		d.service()
	case 'c':
		d.field('b')
		d.word(bare(d.take(int(d.u8()))))
		d.field('r')
	case 'Q':
		if d.style.LDNS {
			d.strings(bare)
		} else {
			d.strings(quoted)
		}
	default:
		d.bad = true
	}
}

// digest writes the rest in hexadecimal on lines of its own. omit reports
// whether the style can leave it out.
func (d *rdata) digest(omit bool) {
	s := d.hex(d.left())
	d.open()
	d.line()
	if omit {
		d.secret(s, "[omitted]")
	} else {
		d.blob(s)
	}
	d.close()
}

// soa writes a SOA.
func (d *rdata) soa() {
	d.nameWord()
	d.nameWord()
	d.open()
	for i, name := range []string{"serial", "refresh", "retry", "expire", "minimum"} {
		v := d.u32()
		d.line()
		d.num(uint64(v))
		if d.style.Multiline && d.style.Comments {
			fmt.Fprintf(&d.out, "%*s ; %s", len(strconv.FormatUint(uint64(v), 10))-10, "", name)
			if i > 0 {
				d.out.WriteString(" (" + LongDuration(v) + ")")
			}
		}
	}
	switch {
	case d.style.Multiline && d.style.Comments:
		d.line()
		d.word(")")
	case d.style.Multiline:
		d.out.WriteByte(')')
	}
}

// LongDuration returns the seconds v in words, such as "1 day 2 hours".
func LongDuration(v uint32) string {
	units := []struct {
		name string
		n    uint32
	}{{"week", 604800}, {"day", 86400}, {"hour", 3600}, {"minute", 60}, {"second", 1}}
	var s []string
	for _, u := range units {
		n := v / u.n
		v %= u.n
		switch {
		case n == 1:
			s = append(s, "1 "+u.name)
		case n > 1:
			s = append(s, fmt.Sprintf("%d %ss", n, u.name))
		}
	}
	if len(s) == 0 {
		return "0 seconds"
	}
	return strings.Join(s, " ")
}

// ShortDuration returns the seconds v with units, such as "1d2h".
func ShortDuration(v uint32) string {
	var s strings.Builder
	for _, u := range []struct {
		name byte
		n    uint32
	}{{'w', 604800}, {'d', 86400}, {'h', 3600}, {'m', 60}, {'s', 1}} {
		if n := v / u.n; n > 0 {
			fmt.Fprintf(&s, "%d%c", n, u.name)
		}
		v %= u.n
	}
	if s.Len() == 0 {
		return "0s"
	}
	return s.String()
}

// signature writes a RRSIG.
func (d *rdata) signature() {
	d.field('t')
	d.field('b')
	d.field('b')
	d.field('w')
	d.open()
	d.line()
	for range 2 {
		// The time is a number of 32 bits that wraps. Until 2106 it is the
		// seconds since 1970.
		d.word(time.Unix(int64(d.u32()), 0).UTC().Format("20060102150405"))
	}
	d.field('h')
	d.nameWord()
	d.line()
	d.secret(base64.StdEncoding.EncodeToString(d.left()), "[omitted]")
	d.close()
}

// keyTag returns the tag of the key with the data b, from appendix B of RFC
// 4034.
func keyTag(b []byte) int {
	if len(b) > 4 && b[3] == 1 {
		return int(binary.BigEndian.Uint16(b[len(b)-3:]))
	}
	var sum uint32
	for i, c := range b {
		if i&1 == 0 {
			sum += uint32(c) << 8
		} else {
			sum += uint32(c)
		}
	}
	return int((sum + sum>>16) & 0xffff)
}

// key writes a DNSKEY, a KEY or a CDNSKEY.
func (d *rdata) key() {
	data := d.msg[d.off:]
	flags, proto, alg := d.u16(), d.u8(), d.u8()
	if d.bad {
		return
	}
	pub := d.left()
	d.num(uint64(flags))
	d.num(uint64(proto))
	d.num(uint64(alg))
	d.open()
	d.line()
	tag := keyTag(data)
	d.secret(base64.StdEncoding.EncodeToString(pub), fmt.Sprintf("[key id = %d]", tag))
	const dnskey, key = 48, 25
	kind := "ZSK"
	if flags&1 != 0 {
		kind = "KSK"
	}
	if d.style.LDNS {
		if d.typ == dnskey {
			fmt.Fprintf(&d.out, " ;{id = %d (%s), size = %db}", tag, strings.ToLower(kind), keySize(alg, pub))
		}
		return
	}
	if d.style.Multiline && d.style.Comments {
		d.line()
	}
	d.close()
	if !d.style.Comments {
		return
	}
	if flags&0x80 != 0 {
		kind = "revoked " + kind
	}
	switch {
	case d.typ != key && d.style.Multiline:
		fmt.Fprintf(&d.out, " ; %s;", kind)
	case d.typ != key:
		fmt.Fprintf(&d.out, "  ; %s;", kind)
	case d.style.Multiline:
		d.out.WriteByte(';')
	default:
		d.out.WriteString(" ;")
	}
	fmt.Fprintf(&d.out, " alg = %s ; key id = %d", algorithm(alg), tag)
}

// keySize returns the size in bits of the public key pub of the algorithm
// alg.
func keySize(alg byte, pub []byte) int {
	switch alg {
	case 1, 5, 7, 8, 10:
		if len(pub) == 0 {
			return 0
		}
		n, off := int(pub[0]), 1
		if n == 0 && len(pub) > 2 {
			n, off = int(binary.BigEndian.Uint16(pub[1:])), 3
		}
		if off+n > len(pub) {
			return 0
		}
		mod := pub[off+n:]
		for len(mod) > 0 && mod[0] == 0 {
			mod = mod[1:]
		}
		return 8 * len(mod)
	case 3, 6:
		if len(pub) == 0 {
			return 0
		}
		return 512 + 64*int(pub[0])
	case 13, 14:
		return 4 * len(pub)
	}
	return 8 * len(pub)
}

// location writes a LOC, from RFC 1876.
func (d *rdata) location() {
	version, size, horiz, vert := d.u8(), d.u8(), d.u8(), d.u8()
	lat, long, alt := d.u32(), d.u32(), d.u32()
	if version != 0 {
		d.bad = true
		return
	}
	d.angle(lat, "N", "S")
	d.angle(long, "E", "W")
	cm := int64(alt) - 10000000
	sign := ""
	if cm < 0 {
		sign, cm = "-", -cm
	}
	if d.style.LDNS && cm%100 == 0 {
		d.word(fmt.Sprintf("%s%dm", sign, cm/100))
	} else {
		d.word(fmt.Sprintf("%s%d.%02dm", sign, cm/100, cm%100))
	}
	for _, p := range []byte{size, horiz, vert} {
		m, e := int64(p>>4), int(p&0xf)
		if m > 9 || e > 9 {
			d.bad = true
			return
		}
		cm := m * int64(math.Pow10(e))
		if cm < 100 {
			d.word(fmt.Sprintf("0.%02dm", cm))
		} else {
			d.word(fmt.Sprintf("%dm", cm/100))
		}
	}
}

// angle writes the angle v of a LOC in degrees, minutes and seconds.
func (d *rdata) angle(v uint32, pos, neg string) {
	t, dir := int64(v)-1<<31, pos
	if t < 0 {
		t, dir = -t, neg
	}
	form := "%d %d %d.%03d %s"
	if d.style.LDNS {
		form = "%02d %02d %d.%03d %s"
	}
	d.word(fmt.Sprintf(form, t/3600000, t/60000%60, t/1000%60, t%1000, dir))
}

// certificate writes a CERT.
func (d *rdata) certificate() {
	typ := d.u16()
	if s, ok := certTypes[typ]; ok {
		d.word(s)
	} else {
		d.num(uint64(typ))
	}
	d.field('h')
	alg := d.u8()
	if d.style.LDNS {
		d.num(uint64(alg))
	} else {
		d.word(algorithm(alg))
	}
	d.open()
	d.line()
	d.blob(base64.StdEncoding.EncodeToString(d.left()))
	d.close()
}

// prefixes writes an APL, from RFC 3123.
func (d *rdata) prefixes() {
	for d.off < len(d.msg) {
		family, bits, n := d.u16(), d.u8(), d.u8()
		not := ""
		if n&0x80 != 0 {
			not = "!"
		}
		b := d.take(int(n & 0x7f))
		var a string
		switch {
		case family == 1 && len(b) <= 4:
			var ip [4]byte
			copy(ip[:], b)
			a = netip.AddrFrom4(ip).String()
		case family == 2 && len(b) <= 16:
			var ip [16]byte
			copy(ip[:], b)
			a = d.ip6(ip, d.style.LDNS)
		default:
			d.bad = true
			return
		}
		d.word(fmt.Sprintf("%s%d:%s/%d", not, family, a, bits))
	}
	if d.style.LDNS {
		d.out.WriteByte(' ')
	}
}

// host writes the gateway of the kind kind: none, an address or a name.
func (d *rdata) host(kind byte) {
	switch kind {
	case 0:
		d.word(".")
	case 1:
		d.field('4')
	case 2:
		d.word(d.ip6([16]byte(d.take(16)), false))
	case 3:
		d.nameWord()
	default:
		d.bad = true
	}
}

// gateway writes an IPSECKEY, from RFC 4025.
func (d *rdata) gateway() {
	d.open()
	d.field('b')
	kind := d.u8()
	d.num(uint64(kind))
	d.field('b')
	d.host(kind)
	if b := d.left(); len(b) > 0 {
		d.line()
		d.blob(base64.StdEncoding.EncodeToString(b))
	}
	d.close()
}

// relay writes an AMTRELAY, from RFC 8777.
func (d *rdata) relay() {
	d.field('b')
	kind := d.u8()
	d.num(uint64(kind >> 7))
	d.num(uint64(kind & 0x7f))
	d.host(kind & 0x7f)
}

// dhcid writes a DHCID, from RFC 4701.
func (d *rdata) dhcid() {
	b := d.left()
	d.open()
	d.blob(base64.StdEncoding.EncodeToString(b))
	d.close()
	if d.style.Multiline && d.style.Comments && len(b) >= 3 {
		fmt.Fprintf(&d.out, " ; %d %d %d", binary.BigEndian.Uint16(b), b[2], len(b)-3)
	}
}

// salt writes the salt of NSEC3.
func (d *rdata) salt() {
	if b := d.take(int(d.u8())); len(b) > 0 {
		d.word(d.hex(b))
		return
	}
	d.word("-")
}

// nsec3 writes an NSEC3, from RFC 5155.
func (d *rdata) nsec3() {
	d.field('b')
	d.field('b')
	d.field('h')
	d.salt()
	d.open()
	d.line()
	next := base32.HexEncoding.WithPadding(base32.NoPadding).EncodeToString(d.take(int(d.u8())))
	if d.style.LDNS {
		// ldns writes two spaces before the name.
		d.out.WriteByte(' ')
		next = strings.ToLower(next)
	}
	d.word(next)
	if d.off < len(d.msg) {
		d.line()
		d.types()
	}
	d.close()
}

// hip writes a HIP, from RFC 8005.
func (d *rdata) hip() {
	n, alg, size := d.u8(), d.u8(), d.u16()
	d.open()
	d.num(uint64(alg))
	d.word(d.hex(d.take(int(n))))
	d.line()
	d.word(base64.StdEncoding.EncodeToString(d.take(int(size))))
	for d.off < len(d.msg) && !d.bad {
		d.line()
		// RFC 8005 allows no compression here. A list of pointers to one long
		// name makes 32 MB of text from one message.
		start := d.off
		n := d.name()
		if d.off != start+len(n) {
			d.bad = true
			break
		}
		d.wordOf(n)
	}
	d.close()
}

// The keys of the parameters of SVCB, from RFC 9460.
var serviceKeys = [...]string{"mandatory", "alpn", "no-default-alpn", "port", "ipv4hint", "ech", "ipv6hint", "dohpath"}

// serviceKey returns the name of the key k.
func (d *rdata) serviceKey(k uint16) string {
	// BIND 9.20 writes dohpath as a key without a name.
	if int(k) < len(serviceKeys) && (d.style.LDNS || k != 7) {
		return serviceKeys[k]
	}
	return "key" + strconv.Itoa(int(k))
}

// service writes a SVCB or an HTTPS, from RFC 9460.
func (d *rdata) service() {
	d.field('h')
	d.nameWord()
	for d.off < len(d.msg) && !d.bad {
		k := d.u16()
		v := &rdata{msg: d.take(int(d.u16()))}
		var s string
		switch {
		case k == 0:
			var keys []string
			for v.off < len(v.msg) {
				keys = append(keys, d.serviceKey(v.u16()))
			}
			s = strings.Join(keys, ",")
		case k == 1:
			var ids []string
			for v.off < len(v.msg) {
				id := string(v.take(int(v.u8())))
				ids = append(ids, strings.NewReplacer(`\`, `\\`, ",", `\,`).Replace(id))
			}
			s = d.value([]byte(strings.Join(ids, ",")))
		case k == 2:
			v.bad = len(v.msg) > 0
		case k == 3:
			s = strconv.Itoa(int(v.u16()))
		case k == 4 || k == 6:
			var hints []string
			for v.off < len(v.msg) {
				if k == 4 {
					hints = append(hints, netip.AddrFrom4([4]byte(v.take(4))).String())
				} else {
					hints = append(hints, d.ip6([16]byte(v.take(16)), false))
				}
			}
			s = strings.Join(hints, ",")
		case k == 5:
			s = base64.StdEncoding.EncodeToString(v.left())
		default:
			if len(v.msg) > 0 {
				s = d.value(v.msg)
			}
		}
		if v.bad {
			d.bad = true
			return
		}
		if s != "" {
			s = "=" + s
		}
		d.word(d.serviceKey(k) + s)
	}
}

// value returns the value b of a parameter of SVCB. ldns writes quotes only
// where the value needs them.
func (d *rdata) value(b []byte) string {
	if d.style.LDNS {
		return bare(b)
	}
	return quoted(b)
}
