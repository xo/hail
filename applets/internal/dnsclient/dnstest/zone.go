//go:build !tinygo && !js && !wasip1

package dnstest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/dnsutil"
	"codeberg.org/miekg/dns/rdata"
)

// zone holds the records of the server.
const zone = `. 86400 IN SOA a.root.test. admin.test. 2026122600 1800 900 604800 86400
test. 86400 IN SOA ns1.test. admin.test. 1 3600 900 604800 300
test. 86400 IN NS ns1.test.
example.test. 3600 IN SOA ns1.example.test. host\.master.example.test. 2026122601 7200 3600 1209600 300
example.test. 3600 IN NS ns1.example.test.
example.test. 3600 IN NS ns2.example.test.
example.test. 300 IN A 192.0.2.10
example.test. 300 IN AAAA 2001:db8::10
example.test. 600 IN MX 10 mail.example.test.
example.test. 600 IN MX 20 backup.example.test.
example.test. 60 IN TXT "v=spf1 -all"
ns1.example.test. 3600 IN A 192.0.2.53
ns2.example.test. 3600 IN A 192.0.2.54
mail.example.test. 3600 IN A 192.0.2.25
www.example.test. 300 IN CNAME host.example.test.
host.example.test. 120 IN A 192.0.2.1
host.example.test. 120 IN A 192.0.2.2
host.example.test. 120 IN AAAA 2001:db8:0:1::1
four.example.test. 120 IN A 192.0.2.4
chain.example.test. 5 IN CNAME www.example.test.
dangling.example.test. 5 IN CNAME nothing.example.test.
longttl.example.test. 694861 IN A 192.0.2.3
zerottl.example.test. 0 IN A 192.0.2.4
a-very-long-name-that-passes-the-columns.example.test. 3600 IN A 192.0.2.5
xn--bcher-kva.example.test. 60 IN A 192.0.2.7
cookie.example.test. 60 IN A 192.0.2.9
local.example.test. 60 IN A 127.0.0.1
lame.test. 60 IN SOA localhost. admin.test. 5 6 7 8 9
lame.test. 60 IN NS localhost.
1.2.0.192.in-addr.arpa. 3600 IN PTR host.example.test.
2.2.0.192.in-addr.arpa. 3600 IN PTR host.example.test.
2.2.0.192.in-addr.arpa. 3600 IN PTR alias.example.test.
1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.1.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.ip6.arpa. 3600 IN PTR host.example.test.
localhost. 60 IN A 127.0.0.1
version.bind. 0 CH TXT "test server"
ipv4only.arpa. 60 IN AAAA 64:ff9b::c000:aa
ipv4only.arpa. 60 IN AAAA 64:ff9b::c000:ab
ns.types.test. 60 IN NS a.b.
mb.types.test. 60 IN MB a.b.
minfo.types.test. 60 IN MINFO a.b. c.d.
hinfo.types.test. 60 IN HINFO "Intel \"x\"" Linux
soa.types.test. 604800 IN SOA ns.test. admin.test. 4294967295 90061 3600 2419200 0
txt.types.test. 60 IN TXT "a b" "semi;colon" "quote\"back\\slash" "\001\200\195" ""
rp.types.test. 60 IN RP a.b. c.d.
afsdb.types.test. 60 IN AFSDB 1 a.b.
x25.types.test. 60 IN X25 311061700956
isdn.types.test. 60 IN ISDN "150862028003217" "004"
rt.types.test. 60 IN RT 2 a.b.
key.types.test. 60 IN KEY 256 3 8 AwEAAcw5QLr0IjC0wKbGoBPQv4qmeqHy9mvL5qGQTuaG5TSrNqEAR6b/
px.types.test. 60 IN PX 10 a.b. c.d.
gpos.types.test. 60 IN GPOS -22.6882 116.8652 250.0
aaaa.types.test. 60 IN AAAA ::ffff:1.2.3.4
aaaa.types.test. 60 IN AAAA ::1
aaaa.types.test. 60 IN AAAA 2001:db8::1:0:0:1
aaaa.types.test. 60 IN AAAA ::1.2.3.4
aaaa.types.test. 60 IN AAAA 1:0:2:3:4:5:6:7
loc.types.test. 60 IN LOC 52 22 23.000 N 4 53 32.000 E -2.00m 0.00m 10000m 10m
loc.types.test. 60 IN LOC 0 0 0.500 S 179 59 59.999 W 100000.55m 1m 1m 1m
srv.types.test. 60 IN SRV 10 60 5060 sip.example.test.
naptr.types.test. 60 IN NAPTR 100 50 "s" "SIP+D2U" "" _sip._udp.example.test.
naptr.types.test. 60 IN NAPTR 100 10 "u" "E2U+sip" "!^.*$!sip:x@y.z!" .
kx.types.test. 60 IN KX 10 a.b.
cert.types.test. 60 IN CERT PGP 0 0 AQIDBAUGBwg=
cert.types.test. 60 IN CERT 1 12345 8 AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyAhIiMkJSYnKCkqKywtLi8wMTIzNDU2Nzg5Og==
dname.types.test. 60 IN DNAME a.b.
apl.types.test. 60 IN TYPE42 \# 26 00011503c0a82000011c83c0a8260002200420010db800010000
ds.types.test. 60 IN DS 60485 5 1 2BB183AF5F22588179A53B0A98631FAD1A292118
ds.types.test. 60 IN DS 60485 13 2 2BB183AF5F22588179A53B0A98631FAD1A2921182BB183AF5F22588179A53B0A
sshfp.types.test. 60 IN SSHFP 4 2 2BB183AF5F22588179A53B0A98631FAD1A2921182BB183AF5F22588179A53B0A
ipseckey.types.test. 60 IN TYPE45 \# 41 0a0102c0000226010351537986ed35533b6064478eeeb27b5bd74dae149b6e81ba3a0521af82ab7801
ipseckey.types.test. 60 IN TYPE45 \# 37 0a0002010351537986ed35533b6064478eeeb27b5bd74dae149b6e81ba3a0521af82ab7801
ipseckey.types.test. 60 IN TYPE45 \# 54 0a0302026777076578616d706c65047465737400010351537986ed35533b6064478eeeb27b5bd74dae149b6e81ba3a0521af82ab7801
ipseckey.types.test. 60 IN TYPE45 \# 53 0a020220010db8000000000000000000000001010351537986ed35533b6064478eeeb27b5bd74dae149b6e81ba3a0521af82ab7801
rrsig.types.test. 60 IN RRSIG A 8 3 86400 20260322173103 20260220173103 2642 example.test. oJB1W6WNGv+ldvQ3WDG0MQkg5IEhjRip8WTrPYGv07h108dUKGMeDPKijVCHX3DDKdfb+v6oB9wfuh3DTJXUAfI/M0zmO/zz8bW0Rznl8O3tGNazPwQKkRN20XPXV6nwwfoXmJQbsLNrLfkGJ5D6fwFm8nN+6pBzeDQfsS3Ap3o=
nsec.types.test. 60 IN NSEC host.example.test. A MX RRSIG NSEC CAA TYPE1234
0p9mhaveqvm6t7vbl5lop2u3t2rp3tom.types.test. 60 IN NSEC3 1 1 12 AABBCCDD 2T7B4G4VSA5SMI47K61MV5BV1A22BOJR NS SOA MX RRSIG DNSKEY NSEC3PARAM
0p9mhaveqvm6t7vbl5lop2u3t2rp3tom.types.test. 60 IN NSEC3 1 0 0 - 2T7B4G4VSA5SMI47K61MV5BV1A22BOJR
nsec3param.types.test. 60 IN NSEC3PARAM 1 0 12 AABBCCDD
nsec3param.types.test. 60 IN NSEC3PARAM 1 0 0 -
dnskey.types.test. 60 IN DNSKEY 256 3 5 AQPSKmynfzW4kyBv015MUG2DeIQ3Cbl+BBZH4b/0PY1kxkmvHjcZc8nokfzj31GajIQKY+5CptLr3buXA10hWqTkF7H6RfoRqXQeogmMHfpftf6zMv1LyBUgia7za6ZEzOJBOztyvhjL742iU/TpPSEDhm2SNKLijfUppn1UaNvv4w==
dnskey.types.test. 60 IN DNSKEY 257 3 13 mdsswUyr3DPW132mOi8V9xESWE8jTo0dxCjjnopKl+GqJxpVXckHAeF+KkxLbxILfDLUT0rAK9iUzy1L53eKGQ==
dnskey.types.test. 60 IN DNSKEY 385 3 15 l02Woi0iS8Aa25FQkUd9RMzZHJpBoRQwAQEX1SxZJA4=
dhcid.types.test. 60 IN DHCID AAIBY2/AuCccgoJbsaxcQc9TUapptP69lOjxfNuVAA2kjEA=
tlsa.types.test. 60 IN TLSA 3 1 1 0C72AC70B745AC19998811B131D662C9AC69DBDBE7CB23E5B514B56664C5D3D6
smimea.types.test. 60 IN SMIMEA 3 0 0 0C72AC70B745AC19998811B131D662C9AC69DBDBE7CB23E5B514B56664C5D3D60C72AC70B745AC19998811B131D662C9AC69DBDBE7CB23E5B514B56664C5D3D6
hip.types.test. 60 IN HIP 2 200100107B1A74DF365639CC39F1D578 AwEAAbdxyhNuSutc5EMzxTs9LBPCIkOFH8cIvM4p9+LrV4e19WzK00+CI6zBCQTdtWsuxKbWIy87UOoJTwkUs7lBu+Upr1gsNrut79ryra+bSRGQb1slImA8YVJyuIDsj7kwzG7jnERNqnWxZ48AWkskmdHaVDP4BcelrTI3rMXdXF5D rvs.example.test.
talink.types.test. 60 IN TALINK a.b. c.d.
cds.types.test. 60 IN CDS 0 0 0 00
cdnskey.types.test. 60 IN CDNSKEY 0 3 0 AA==
openpgpkey.types.test. 60 IN OPENPGPKEY AQPSKmynfzW4kyBv015MUG2DeIQ3Cbl+BBZH4b/0PY1kxkmvHjcZc8nokfzj31GajIQKY+5CptLr3buXA10hWqTkF7H6RfoRqXQeogmM
csync.types.test. 60 IN CSYNC 66 3 A NS AAAA
zonemd.types.test. 60 IN ZONEMD 2018031900 1 1 C68090D90A7AED716BC459F9340E3D7C1370D4D24B7E2FC3A1DDC0B9A87153B9A9713B3C9AE5CC27777F98B8E730044C
svcb.types.test. 60 IN SVCB 0 alias.example.test.
svcb.types.test. 60 IN SVCB 16 . mandatory=alpn alpn="h2,h3-19" no-default-alpn port=8443 ipv4hint=192.0.2.1,192.0.2.2 ech="AAEC" ipv6hint=2001:db8::1 dohpath="/dns-query{?dns}"
https.types.test. 60 IN HTTPS 1 . alpn="h3,h2" ipv4hint=192.0.2.1 ipv6hint=2001:db8::1
spf.types.test. 60 IN SPF "v=spf1 -all"
nid.types.test. 60 IN NID 10 0014:4fff:ff20:ee64
l32.types.test. 60 IN L32 10 10.1.2.0
l64.types.test. 60 IN L64 10 2001:0DB8:1140:1000
lp.types.test. 60 IN LP 10 l64.example.test.
eui48.types.test. 60 IN EUI48 00-00-5e-00-53-2a
eui64.types.test. 60 IN EUI64 00-00-5e-ef-10-00-00-2a
uri.types.test. 60 IN URI 10 1 "ftp://ftp1.example.test/public"
caa.types.test. 60 IN CAA 0 issue "ca.example.net; policy=ev"
caa.types.test. 60 IN CAA 128 tbs "Unknown"
avc.types.test. 60 IN AVC "app-name:WOLFGANG|app-class:OAM"
resinfo.types.test. 60 IN RESINFO "qnamemin" "exterr=15-17"
ta.types.test. 60 IN TA 60485 5 1 2BB183AF5F22588179A53B0A98631FAD1A292118
dlv.types.test. 60 IN DLV 60485 5 1 2BB183AF5F22588179A53B0A98631FAD1A292118
ptr.types.test. 60 IN PTR a.b.
unknown.types.test. 60 IN TYPE1234 \# 3 abcdef
unknown.types.test. 60 IN TYPE1234 \# 40 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f2021222324252627
signed.test. 3600 IN SOA ns1.test. admin.test. 7 7200 3600 1209600 300
signed.test. 3600 IN NS ns1.test.
www.signed.test. 300 IN A 192.0.2.80
www.signed.test. 300 IN A 192.0.2.81
bogus.signed.test. 300 IN A 192.0.2.82
expired.signed.test. 300 IN A 192.0.2.83
alias.signed.test. 300 IN CNAME www.signed.test.
`

// signer signs the records of a zone.
type signer struct {
	zone string
	key  *dns.DNSKEY
	priv ed25519.PrivateKey
}

// signers are the zones with keys, each with the byte that makes its key.
var signers = []struct {
	zone string
	seed byte
}{{".", 1}, {"test.", 2}, {"signed.test.", 3}}

// load reads the zone and makes the keys.
func (s *Server) load() error {
	s.zone = make(map[string][]dns.RR)
	add := func(rr dns.RR) {
		n := strings.ToLower(rr.Header().Name)
		s.zone[n] = append(s.zone[n], rr)
	}
	for l := range strings.Lines(zone) {
		rr, err := dns.New(l)
		if err != nil {
			return fmt.Errorf("%q: %w", l, err)
		}
		add(rr)
	}
	for _, z := range signers {
		priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{z.seed}, ed25519.SeedSize))
		k := &dns.DNSKEY{
			Hdr: dns.Header{Name: z.zone, Class: dns.ClassINET, TTL: 3600},
			DNSKEY: rdata.DNSKEY{
				Flags:     257,
				Protocol:  3,
				Algorithm: dns.ED25519,
				PublicKey: base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)),
			},
		}
		s.keys = append(s.keys, &signer{z.zone, k, priv})
		add(k)
		if z.zone != "." {
			add(k.ToDS(dns.SHA256))
		}
	}
	return nil
}

// TrustAnchor returns the record DS of the key of the root.
func (s *Server) TrustAnchor() string {
	return s.keys[0].key.ToDS(dns.SHA256).String()
}

// sign returns the signature of the set of records set, or nothing when its
// zone has no key.
func (s *Server) sign(set []dns.RR) []dns.RR {
	name := strings.ToLower(set[0].Header().Name)
	ds := dns.RRToType(set[0]) == dns.TypeDS
	var best *signer
	for _, k := range s.keys {
		if dnsutil.IsBelow(k.zone, name) && (!ds || k.zone != name) {
			best = k
		}
	}
	if best == nil || dnsutil.IsBelow("example.test.", name) || dnsutil.IsBelow("types.test.", name) {
		return nil
	}
	expiry := time.Date(2037, 1, 1, 0, 0, 0, 0, time.UTC)
	if strings.HasPrefix(name, "expired.") {
		expiry = time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	start := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	sig := dns.NewRRSIG(best.zone, dns.ED25519, best.key.KeyTag(), uint32(start.Unix()), uint32(expiry.Unix()))
	if err := sig.Sign(best.priv, set, new(dns.SignOption)); err != nil {
		panic(fmt.Sprintf("signing %s: %v", name, err))
	}
	if strings.HasPrefix(name, "bogus.") {
		b, _ := base64.StdEncoding.DecodeString(sig.Signature)
		b[0] ^= 1
		sig.Signature = base64.StdEncoding.EncodeToString(b)
	}
	return []dns.RR{sig}
}
