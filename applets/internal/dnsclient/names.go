//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"maps"
	"strconv"
	"strings"

	"codeberg.org/miekg/dns"
)

// The types that the applets ask for or treat in a way of their own.
const (
	TypeA      = dns.TypeA
	TypeNS     = dns.TypeNS
	TypeCNAME  = dns.TypeCNAME
	TypeSOA    = dns.TypeSOA
	TypePTR    = dns.TypePTR
	TypeAAAA   = dns.TypeAAAA
	TypeDS     = dns.TypeDS
	TypeRRSIG  = dns.TypeRRSIG
	TypeDNSKEY = dns.TypeDNSKEY
	TypeNSEC   = dns.TypeNSEC
	TypeNSEC3  = dns.TypeNSEC3
	TypeIXFR   = dns.TypeIXFR
	TypeAXFR   = dns.TypeAXFR
	TypeANY    = dns.TypeANY
)

// The classes that the applets ask for.
const (
	ClassIN = dns.ClassINET
	ClassCH = dns.ClassCHAOS
	ClassHS = dns.ClassHESIOD
)

// The response codes that the applets act on.
const (
	RcodeSuccess   = dns.RcodeSuccess
	RcodeFormErr   = dns.RcodeFormatError
	RcodeServFail  = dns.RcodeServerFailure
	RcodeNXDomain  = dns.RcodeNameError
	RcodeNotImp    = dns.RcodeNotImplemented
	RcodeRefused   = dns.RcodeRefused
	RcodeBadVers   = dns.RcodeBadVers
	RcodeBadCookie = dns.RcodeBadCookie
)

// Names is the table of the types that a program knows. dig and drill do not
// know the same ones.
type Names struct {
	text  map[uint16]string
	value map[string]uint16
}

// BIND holds the names of BIND 9.20, and LDNS the names of ldns 1.9.
var (
	BIND = names(map[uint16]string{
		11: "WKS", 22: "NSAP", 34: "ATMA", 38: "A6", 40: "SINK", 42: "APL",
		45: "IPSECKEY", 67: "HHIT", 68: "BRID", 103: "UNSPEC", 253: "MAILB",
		254: "MAILA", 259: "DOA", 260: "AMTRELAY", 32768: "TA", 32769: "DLV",
	}, dns.TypeNXNAME, 263, 264)
	LDNS = names(map[uint16]string{
		11: "WKS", 22: "NSAP", 34: "ATMA", 38: "A6", 40: "SINK", 42: "APL",
		45: "IPSECKEY", 253: "MAILB", 254: "MAILA", 260: "AMTRELAY",
		32769: "DLV",
	}, dns.TypeNINFO, dns.TypeRKEY, dns.TypeUINFO, dns.TypeUID, dns.TypeGID, dns.TypeAVC, 263, 264)
)

// names returns the names of the module with those of extra, and without the
// types lacking.
func names(extra map[uint16]string, lacking ...uint16) *Names {
	n := &Names{text: maps.Clone(extra), value: make(map[string]uint16)}
	for t, s := range dns.TypeToString {
		if _, ok := n.text[t]; !ok && t != dns.TypeNone {
			n.text[t] = s
		}
	}
	for _, t := range lacking {
		delete(n.text, t)
	}
	for t, s := range n.text {
		n.value[s] = t
	}
	return n
}

// Type returns the name of the type t, or its form of RFC 3597, such as
// "TYPE1234".
func (n *Names) Type(t uint16) string {
	if s, ok := n.text[t]; ok {
		return s
	}
	return "TYPE" + strconv.Itoa(int(t))
}

// ParseType returns the type with the name s, in any case of its letters.
func (n *Names) ParseType(s string) (uint16, bool) {
	s = strings.ToUpper(s)
	if t, ok := n.value[s]; ok {
		return t, true
	}
	return numbered(s, "TYPE")
}

// numbered returns the number of s after prefix.
func numbered(s, prefix string) (uint16, bool) {
	d, ok := strings.CutPrefix(s, prefix)
	if !ok || d == "" || !isDigit(d[0]) {
		return 0, false
	}
	v, err := strconv.ParseUint(d, 10, 16)
	return uint16(v), err == nil
}

// Class returns the name of the class c, or its form of RFC 3597.
func Class(c uint16) string {
	switch c {
	case 0:
		return "RESERVED0"
	case ClassIN:
		return "IN"
	case ClassCH:
		return "CH"
	case ClassHS:
		return "HS"
	case dns.ClassNONE:
		return "NONE"
	case dns.ClassANY:
		return "ANY"
	}
	return "CLASS" + strconv.Itoa(int(c))
}

// ParseClass returns the class with the name s, in any case of its letters.
func ParseClass(s string) (uint16, bool) {
	s = strings.ToUpper(s)
	switch s {
	case "RESERVED0":
		return 0, true
	case "IN":
		return ClassIN, true
	case "CH", "CHAOS":
		return ClassCH, true
	case "HS", "HESIOD":
		return ClassHS, true
	case "NONE":
		return dns.ClassNONE, true
	case "ANY":
		return dns.ClassANY, true
	}
	return numbered(s, "CLASS")
}

// Rcode returns the name of the response code rc.
func Rcode(rc int) string {
	if rc == RcodeNotImp {
		return "NOTIMP"
	}
	// BIND has no name for 11, which the module names DSOTYPENI.
	if s, ok := dns.RcodeToString[uint16(rc)]; ok && rc != 11 {
		return s
	}
	if rc < 16 {
		return "RESERVED" + strconv.Itoa(rc)
	}
	return strconv.Itoa(rc)
}

// opcodes holds the names of the opcodes.
var opcodes = [...]string{0: "QUERY", 1: "IQUERY", 2: "STATUS", 3: "RESERVED3", 4: "NOTIFY", 5: "UPDATE"}

// Opcode returns the name of the opcode op.
func Opcode(op int) string {
	if op < len(opcodes) {
		return opcodes[op]
	}
	return "RESERVED" + strconv.Itoa(op)
}

// ParseOpcode returns the opcode with the name s, in any case of its letters.
func ParseOpcode(s string) (int, bool) {
	for op := range 16 {
		if strings.EqualFold(Opcode(op), s) {
			return op, true
		}
	}
	return 0, false
}

// algorithms holds the mnemonics of the algorithms of DNSSEC in BIND.
var algorithms = map[byte]string{
	1: "RSAMD5", 2: "DH", 3: "DSA", 5: "RSASHA1", 6: "NSEC3DSA",
	7: "NSEC3RSASHA1", 8: "RSASHA256", 10: "RSASHA512", 12: "ECCGOST",
	13: "ECDSAP256SHA256", 14: "ECDSAP384SHA384", 15: "ED25519", 16: "ED448",
	252: "INDIRECT", 253: "PRIVATEDNS", 254: "PRIVATEOID",
}

// algorithm returns the mnemonic of the algorithm a, or its number.
func algorithm(a byte) string {
	if s, ok := algorithms[a]; ok {
		return s
	}
	return strconv.Itoa(int(a))
}

// certTypes holds the names of the types of the record CERT, from RFC 4398.
var certTypes = map[uint16]string{
	1: "PKIX", 2: "SPKI", 3: "PGP", 4: "IPKIX", 5: "ISPKI", 6: "IPGP",
	7: "ACPKIX", 8: "IACPKIX", 253: "URI", 254: "OID",
}
