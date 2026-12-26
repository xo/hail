//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"codeberg.org/miekg/dns"
	"codeberg.org/miekg/dns/pkg/pool"
)

// The faults of a signature.
var (
	ErrSigBogus   = errors.New("the signature is not right")
	ErrSigExpired = errors.New("the signature has expired")
	ErrSigEarly   = errors.New("the signature is not valid yet")
	ErrSigSpan    = errors.New("the signature expires before it starts")
	ErrSigKey     = errors.New("the key did not make the signature")
	ErrSigAlgo    = errors.New("the algorithm of the signature is not known")
)

// maxSigned bounds the data under a signature. It holds the largest message.
const maxSigned = 1 << 17

// Signature returns the data of the record r of the type RRSIG.
func (r *Record) Signature() (*dns.RRSIG, bool) {
	s, ok := r.RR.(*dns.RRSIG)
	return s, ok
}

// Signer returns the name of the zone whose key made the signature s.
func Signer(s *dns.RRSIG) (Name, bool) {
	n, _, err := ParseName(s.SignerName)
	return n, err == nil
}

// Signatures returns the signatures in rs of the records of the type t at
// the name n.
func Signatures(rs []Record, n Name, t uint16) []*Record {
	var out []*Record
	for i := range rs {
		if s, ok := rs[i].Signature(); ok && s.TypeCovered == t && rs[i].Name.Equal(n) {
			out = append(out, &rs[i])
		}
	}
	return out
}

// Set returns the records in rs of the type t at the name n.
func Set(rs []Record, n Name, t uint16) []Record {
	var out []Record
	for i := range rs {
		if rs[i].Type == t && rs[i].Name.Equal(n) {
			out = append(out, rs[i])
		}
	}
	return out
}

// MadeBy reports whether the numbers of the signature sig name the key.
func MadeBy(sig *Record, key *dns.DNSKEY) bool {
	s, ok := sig.Signature()
	return ok && s.Algorithm == key.Algorithm && s.KeyTag == key.KeyTag() && strings.EqualFold(s.SignerName, key.Hdr.Name)
}

// Verify checks the signature sig of the records set with the key at the time
// now. The records have one name and one type. A wrong signature comes before
// a time that is over. Verify does not say who trusts the key, and it does not
// check that a name from a wildcard has no records of its own.
func Verify(sig *Record, set []Record, key *dns.DNSKEY, now time.Time) error {
	s, ok := sig.Signature()
	if !ok || len(set) == 0 || !MadeBy(sig, key) {
		return ErrSigKey
	}
	signer, ok := Signer(s)
	// The key signs names of its own zone alone. A DS lies in the parent.
	if !ok || !sig.Name.Within(signer) || s.TypeCovered == TypeDS && sig.Name.Equal(signer) ||
		int(s.Labels) > sig.Name.Labels() {
		return ErrSigKey
	}
	// The module changes the records while it works.
	rrs := make([]dns.RR, len(set))
	for i := range set {
		if set[i].RR == nil || set[i].Type != s.TypeCovered || !set[i].Name.Equal(sig.Name) || set[i].Class != sig.Class {
			return ErrSigKey
		}
		rrs[i] = set[i].RR.Clone()
	}
	c := s.Clone().(*dns.RRSIG)
	switch err := c.Verify(key, rrs, &dns.SignOption{Pooler: pool.NewNoop(maxSigned)}); {
	case errors.Is(err, dns.ErrAlg):
		return ErrSigAlgo
	case err != nil:
		return ErrSigBogus
	}
	// The times are numbers of 32 bits that wrap around (RFC 4034, 3.1.5).
	from, to, at := s.Inception, s.Expiration, uint32(now.Unix())
	switch {
	case int32(to-from) < 0:
		return ErrSigSpan
	case int32(at-from) < 0:
		return ErrSigEarly
	case int32(to-at) < 0:
		return ErrSigExpired
	}
	return nil
}

// Digests returns the records DS of the key with SHA-1 and SHA-256.
func Digests(key *dns.DNSKEY) (sha1, sha256 *dns.DS) {
	return key.ToDS(dns.SHA1), key.ToDS(dns.SHA256)
}

// Matches reports whether the record ds names the key.
func Matches(ds *dns.DS, key *dns.DNSKEY) bool {
	if ds.KeyTag != key.KeyTag() || ds.Algorithm != key.Algorithm || !strings.EqualFold(ds.Hdr.Name, key.Hdr.Name) {
		return false
	}
	own := key.ToDS(ds.DigestType)
	if own == nil {
		return false
	}
	a, err := hex.DecodeString(own.Digest)
	b, berr := hex.DecodeString(ds.Digest)
	return err == nil && berr == nil && subtle.ConstantTimeCompare(a, b) == 1
}

// SameKey reports whether a and b are the same key of the same zone.
func SameKey(a, b *dns.DNSKEY) bool {
	return a.Flags == b.Flags && a.Protocol == b.Protocol && a.Algorithm == b.Algorithm &&
		a.PublicKey == b.PublicKey && strings.EqualFold(a.Hdr.Name, b.Hdr.Name)
}

// Anchor is a key that the user trusts: a record DNSKEY or DS.
type Anchor struct {
	Key *dns.DNSKEY
	DS  *dns.DS
}

// ParseAnchor reads a line of a file of keys. ok is false for a line without
// such a record.
func ParseAnchor(line string) (a Anchor, ok bool, err error) {
	rr, err := dns.New(line)
	if err != nil || rr == nil {
		return Anchor{}, false, err
	}
	switch rr := rr.(type) {
	case *dns.DNSKEY:
		return Anchor{Key: rr}, true, nil
	case *dns.DS:
		return Anchor{DS: rr}, true, nil
	}
	return Anchor{}, false, nil
}

// Trusts reports whether one of the anchors is the key or names it.
func Trusts(anchors []Anchor, key *dns.DNSKEY) bool {
	return slices.ContainsFunc(anchors, func(a Anchor) bool {
		return a.Key != nil && SameKey(a.Key, key) || a.DS != nil && Matches(a.DS, key)
	})
}
