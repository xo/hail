package pgp

import (
	"bytes"
	"encoding/binary"
)

// Faults returns the types of the subpackets of s that cannot be read, most
// of them for a wrong length, as far as gpgv reports them. gpgv reads some types only in a signature on
// data, and some only in one of the key itself, for which self is true.
func (s *Signature) Faults(self bool) []byte {
	var (
		out            []byte
		created, print bool
		data           = s.Type == SigBinary || s.Type == SigText
	)
	for _, p := range s.Subpackets {
		n, bad := len(p.Data), false
		switch p.Type {
		case SubCreated:
			// Only the first one counts.
			bad = p.Hashed && !created && n < 4
			created = created || p.Hashed
		case SubFingerprint:
			bad = p.Hashed && !print && (n != 21 || p.Data[0] != 4) && (n != 33 || p.Data[0] != 5)
			print = print || p.Hashed
		case SubExpires:
			bad = p.Hashed && n < 4
		case SubExportable:
			bad = n < 1
		case SubTrust:
			bad = p.Hashed && n != 2
		case SubRevocable, SubKeyBlock:
			bad = p.Hashed && n < 1
		case SubNotation:
			if p.Hashed {
				_, ok := ParseNotation(p)
				bad = !ok
			}
		case SubIssuer:
			bad = !data && n < 8
		case SubRevoker:
			bad = n < 22 && (self && !data || s.Type == SigDirect)
		case SubKeyExpires:
			bad = p.Hashed && self && !data && n < 4
		case SubEmbedded:
			// gpgv reads each signature inside one of the key.
			if self && !data {
				e, err := ParseSignature(p.Data)
				bad = err != nil || e.Broken
			}
		case SubPrimaryUser:
			bad = p.Hashed && self && !data && n != 1
		}
		if bad {
			out = append(out, p.Type)
		}
	}
	return out
}

// Notation is a name and a value that the signer added to a signature.
type Notation struct {
	Flags uint32
	Name  string
	Value []byte
}

// ParseNotation reads the subpacket p. ok is false when p is broken.
func ParseNotation(p Subpacket) (n Notation, ok bool) {
	d := p.Data
	if len(d) < 8 {
		return n, false
	}
	size := int(binary.BigEndian.Uint16(d[4:]))
	if len(d) != 8+size+int(binary.BigEndian.Uint16(d[6:])) {
		return n, false
	}
	return Notation{Flags: binary.BigEndian.Uint32(d), Name: string(d[8 : 8+size]), Value: d[8+size:]}, true
}

// names compares what s says about its key with the key that has the given
// fingerprint. some is true when one of the names fits, and all is true when
// every one of them does.
func (s *Signature) names(fingerprint []byte) (some, all bool) {
	id := fingerprint[len(fingerprint)-8:]
	all = true
	add := func(fits bool) {
		some, all = some || fits, all && fits
	}
	if s.issuer != nil {
		add(bytes.Equal(s.issuer, id))
	}
	for _, p := range s.Subpackets {
		switch {
		case p.Type == SubIssuer:
			add(len(p.Data) >= 8 && bytes.Equal(p.Data[:8], id))
		case p.Type == SubFingerprint && p.Hashed && len(p.Data) > 0:
			if bytes.Equal(p.Data[1:], fingerprint) {
				add(true)
				continue
			}
			// The end of a wrong fingerprint can still be the right ID.
			add(bytes.HasSuffix(p.Data, id))
			all = false
		}
	}
	return some, all
}
