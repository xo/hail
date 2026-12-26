//go:build !tinygo && !js && !wasip1

package dnstest

import (
	"encoding/binary"
	"encoding/hex"
	"strings"

	"codeberg.org/miekg/dns"
)

// respond is an answer that the zone cannot give. r is the start of the
// answer to q.
type respond func(s *Server, r, q *dns.Msg, tcp bool) [][]byte

// rcode returns an answer with the response code rc.
func rcode(rc uint16) respond {
	return func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		r.Rcode = rc
		return pack(r)
	}
}

// good adds the address that each odd name has when its answer is right.
func good(r *dns.Msg) *dns.Msg {
	r.Answer = rrs(r.Question[0].Header().Name + " 60 IN A 192.0.2.99")
	return r
}

// noEDNS takes the record OPT out of r.
func noEDNS(r *dns.Msg) *dns.Msg {
	r.UDPSize, r.Security, r.CompactAnswers, r.Pseudo = 0, false, false, nil
	return r
}

// raw returns r with one record more, whose data is data. Its owner is the
// name of the question.
func raw(r *dns.Msg, t uint16, data string) [][]byte {
	b := pack(noEDNS(r))[0]
	b[7]++
	b = append(b, 0xc0, 12)
	b = binary.BigEndian.AppendUint16(b, t)
	b = append(b, 0, 1, 0, 0, 0, 60)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)))
	return [][]byte{append(b, data...)}
}

// withOptions returns r with a record OPT whose data is data.
func withOptions(r *dns.Msg, data string) [][]byte {
	b := pack(good(noEDNS(r)))[0]
	b[11]++
	b = append(b, 0, 0, 41, 4, 208, 0, 0, 0, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)))
	return [][]byte{append(b, data...)}
}

// odd holds the names whose answers are wrong or rare.
var odd = map[string]respond{
	"refused.odd.test.":  rcode(dns.RcodeRefused),
	"servfail.odd.test.": rcode(dns.RcodeServerFailure),
	"notimp.odd.test.":   rcode(dns.RcodeNotImplemented),
	"formerr.odd.test.":  rcode(dns.RcodeFormatError),
	"rcode11.odd.test.":  rcode(11),
	// a server that does not know EDNS
	"noedns.odd.test.": func(_ *Server, r, q *dns.Msg, _ bool) [][]byte {
		edns := r.UDPSize > 0
		noEDNS(r)
		if edns {
			r.Rcode = dns.RcodeFormatError
			return pack(r)
		}
		return pack(good(r))
	},
	"badvers.odd.test.": func(_ *Server, r, q *dns.Msg, _ bool) [][]byte {
		if q.Version != 0 {
			r.Rcode = dns.RcodeBadVers
			return pack(r)
		}
		return pack(good(r))
	},
	"badcookie.odd.test.": func(_ *Server, r, q *dns.Msg, _ bool) [][]byte {
		for _, e := range q.Pseudo {
			c, ok := e.(*dns.COOKIE)
			if !ok {
				continue
			}
			if len(c.Cookie) == 16 {
				r.Pseudo = []dns.RR{&dns.COOKIE{Cookie: c.Cookie + serverCookie}}
				r.Rcode = dns.RcodeBadCookie
				return pack(r)
			}
			r.Pseudo = []dns.RR{c}
		}
		return pack(good(r))
	},
	"ede.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		r.Rcode = dns.RcodeServerFailure
		if r.UDPSize > 0 {
			r.Pseudo = append(r.Pseudo,
				&dns.EDE{InfoCode: 6, ExtraText: "no \x1b[31mvalid key"},
				&dns.EDE{InfoCode: 22},
				&dns.ERFC3597{EDNS0Code: 65001, Code: hex.EncodeToString([]byte("ab\x01"))})
		}
		return pack(r)
	},
	// a long answer, which needs TCP
	"trunc.odd.test.": func(_ *Server, r, _ *dns.Msg, tcp bool) [][]byte {
		if !tcp {
			r.Truncated = true
			return pack(r)
		}
		return pack(good(r))
	},
	"norecurse.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		r.RecursionAvailable = false
		return pack(good(noEDNS(r)))
	},
	"flags.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		r.Authoritative, r.AuthenticatedData, r.CheckingDisabled, r.Zero = true, true, true, true
		return pack(good(r))
	},
	"empty.odd.test.":   func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte { return pack(r) },
	"timeout.odd.test.": func(*Server, *dns.Msg, *dns.Msg, bool) [][]byte { return nil },
	// the first answer is lost
	"late.odd.test.": func(s *Server, r, _ *dns.Msg, _ bool) [][]byte {
		if s.count("late", 2) == 0 {
			return nil
		}
		return pack(good(r))
	},
	// an answer with another ID comes first
	"badid.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		id := r.ID
		r.ID ^= 0x5555
		r.Answer = rrs(r.Question[0].Header().Name + " 60 IN A 203.0.113.66")
		wrong := pack(r)
		r.ID = id
		return append(wrong, pack(good(r))...)
	},
	// an answer to another question comes first
	"badq.odd.test.": func(_ *Server, r, q *dns.Msg, _ bool) [][]byte {
		r.Question = rrs("evil.test. 0 IN A 0.0.0.0")
		r.Answer = rrs("evil.test. 60 IN A 203.0.113.66")
		wrong := pack(r)
		r.Question = q.Question
		return append(wrong, pack(good(r))...)
	},
	// a message that ends inside its record
	"garbage.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		b := pack(good(noEDNS(r)))[0]
		return [][]byte{b[:len(b)-2]}
	},
	"short.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		return [][]byte{pack(r)[0][:7]}
	},
	"extra.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		return [][]byte{append(pack(good(r))[0], "extra"...)}
	},
	// the owner of the answer points to itself
	"loop.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		b := pack(good(noEDNS(r)))[0]
		at := len(b) - 16
		b[at], b[at+1] = 0xc0, byte(at)
		return [][]byte{b}
	},
	// an address of three bytes
	"badrdata.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		return raw(r, dns.TypeA, "\x01\x02\x03")
	},
	// a name with bytes that need an escape, and a dot inside a label
	"names.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		return raw(r, dns.TypeCNAME, "\x03a.b\x04\x1b[2J\x0a@;$\"\\() \xc3\xa9\x04test\x00")
	},
	"noquestion.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		good(r)
		r.Question = nil
		return pack(r)
	},
	// a query that comes back as it is
	"query.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		r.Response, r.RecursionAvailable = false, false
		return pack(r)
	},
	// a response code that needs the record OPT
	"extrcode.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		r.UDPSize = 1232
		r.Rcode = dns.RcodeBadVers
		return pack(r)
	},
	// options of EDNS that nobody asked for, and some that are not right
	"options.odd.test.": func(_ *Server, r, _ *dns.Msg, _ bool) [][]byte {
		return withOptions(r, "\x00\x01\x00\x12\x00\x01\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x07\x00\x00\x0e\x10"+
			"\x00\x02\x00\x04\x00\x00\x0e\x10"+
			"\x00\x03\x00\x05a b\x1b\xff"+
			"\x00\x05\x00\x03\x08\x0d\x0f"+"\x00\x06\x00\x02\x01\x02"+"\x00\x07\x00\x01\x01"+
			"\x00\x08\x00\x07\x00\x01\x18\x10\xc0\x00\x02"+"\x00\x08\x00\x0a\x00\x02\x30\x00\x20\x01\x0d\xb8\x00\x01"+
			"\x00\x09\x00\x04\x00\x01\x51\x80"+"\x00\x09\x00\x00"+
			"\x00\x0a\x00\x08abcdefgh"+
			"\x00\x0b\x00\x02\x00\x64"+"\x00\x0b\x00\x00"+
			"\x00\x0c\x00\x03\x00\x00\x00"+"\x00\x0c\x00\x00"+
			"\x00\x0d\x00\x0e\x07example\x04test\x00"+
			"\x00\x0e\x00\x04\x4f\x66\x20\xf1"+
			"\x00\x0f\x00\x02\x00\x12"+"\x00\x0f\x00\x05\xff\xffodd"+
			"\x00\x12\x00\x0c\x02er\x02ns\x04test\x00"+
			"\x00\x13\x00\x06\x02\x00\x00\x00\x00\x01"+
			"\x00\x10\x00\x02\x00\x01"+"\xff\xfe\x00\x01!")
	},
	"big.odd.test.": func(_ *Server, r, _ *dns.Msg, tcp bool) [][]byte {
		if !tcp {
			r.Truncated = true
			r.Answer = rrs(`big.odd.test. 60 IN TXT "part"`)
			return pack(r)
		}
		for range 12 {
			r.Answer = append(r.Answer, rrs(`big.odd.test. 60 IN TXT "`+strings.Repeat("x", 100)+`"`)...)
		}
		return pack(r)
	},
}
