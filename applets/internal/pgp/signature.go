package pgp

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"hash"
	"math/bits"
)

// The types of signatures.
const (
	SigBinary        = 0x00
	SigText          = 0x01
	SigGeneric       = 0x10
	SigPositive      = 0x13
	SigSubkey        = 0x18
	SigBack          = 0x19
	SigDirect        = 0x1f
	SigRevokeKey     = 0x20
	SigRevokeSubkey  = 0x28
	SigRevokeUser    = 0x30
	maxSubpackets    = 1000
	maxSubpacketSize = 64 << 10
)

// The types of subpackets.
const (
	SubCreated     = 2
	SubExpires     = 3
	SubExportable  = 4
	SubTrust       = 5
	SubRevocable   = 7
	SubKeyExpires  = 9
	SubRevoker     = 12
	SubIssuer      = 16
	SubNotation    = 20
	SubPrimaryUser = 25
	SubPolicy      = 26
	SubKeyFlags    = 27
	SubSigner      = 28
	SubEmbedded    = 32
	SubFingerprint = 33
	SubKeyBlock    = 38
)

// Subpacket is one fact in a signature.
type Subpacket struct {
	Type     byte
	Critical bool
	// Hashed is true when the signature covers the subpacket.
	Hashed bool
	Data   []byte
}

// Signature is a signature packet of the version 3 or 4.
type Signature struct {
	Version  byte
	Type     byte
	KeyAlgo  byte
	HashAlgo byte
	// Created is the time of the signature, in seconds since 1970. It is 0
	// when the signature does not say it.
	Created uint32
	// Subpackets holds the subpackets, first the hashed ones. A signature
	// of the version 3 has none.
	Subpackets []Subpacket
	// Broken is true when an area of subpackets does not hold whole
	// subpackets. Such a signature is never good.
	Broken bool

	// issuer is the ID of the key in a signature of the version 3.
	issuer []byte
	// head holds the bytes of the packet that the hash covers.
	head []byte
	// numbers holds the numbers of the signature.
	numbers [][]byte
}

// ParseSignature reads the content of a signature packet.
func ParseSignature(data []byte) (*Signature, error) {
	b := &buffer{b: data}
	s := &Signature{Version: b.byte()}
	switch s.Version {
	case 2, 3:
		if b.byte() != 5 && !b.bad {
			return nil, errShort
		}
		s.head = b.take(5)
		s.issuer = b.take(8)
		s.KeyAlgo, s.HashAlgo = b.byte(), b.byte()
		if !b.bad {
			s.Type, s.Created = s.head[0], binary.BigEndian.Uint32(s.head[1:])
		}
	case 4:
		s.Type, s.KeyAlgo, s.HashAlgo = b.byte(), b.byte(), b.byte()
		n := int(b.uint(2))
		s.subpackets(b.take(n), true)
		if !b.bad {
			s.head = data[: 6+n : 6+n]
		}
		s.subpackets(b.take(int(b.uint(2))), false)
		if d := s.Find(SubCreated); len(d) >= 4 {
			s.Created = binary.BigEndian.Uint32(d)
		}
	default:
		if b.bad {
			return nil, errShort
		}
		return nil, VersionError(s.Version)
	}
	// Two bytes of the hash follow. They only help a program to give up
	// early, and prove nothing, so hail does not look at them.
	b.take(2)
	switch s.KeyAlgo {
	case RSA, RSAEncryptOnly, RSASignOnly:
		s.numbers = [][]byte{b.mpi()}
	case DSA, ECDSA, EdDSA, 20:
		// A signature of Elgamal, 20, has two numbers too. hail does not
		// check it, but they must be whole.
		s.numbers = [][]byte{b.mpi(), b.mpi()}
	case Ed25519:
		s.numbers = [][]byte{b.take(64)}
	}
	if b.bad {
		return nil, errShort
	}
	return s, nil
}

// subpackets reads an area of subpackets.
func (s *Signature) subpackets(area []byte, hashed bool) {
	b := &buffer{b: area}
	for len(b.b) > 0 {
		n := int(b.byte())
		switch {
		case n >= 255:
			v := b.uint(4)
			if v > maxSubpacketSize {
				s.Broken = true
				return
			}
			n = int(v)
		case n >= 192:
			n = (n-192)<<8 + int(b.byte()) + 192
		}
		d := b.take(n)
		if b.bad || len(d) == 0 || len(s.Subpackets) >= maxSubpackets {
			s.Broken = true
			return
		}
		s.Subpackets = append(s.Subpackets, Subpacket{
			Type: d[0] & 0x7f, Critical: d[0]&0x80 != 0, Hashed: hashed, Data: d[1:],
		})
	}
}

// Find returns the content of the first hashed subpacket of the type t, or
// nil. The content of a subpacket that is there is never nil.
func (s *Signature) Find(t byte) []byte {
	for _, p := range s.Subpackets {
		if p.Hashed && p.Type == t {
			return p.Data
		}
	}
	return nil
}

// Seconds returns the number of seconds in the first hashed subpacket of the
// type t, or 0.
func (s *Signature) Seconds(t byte) uint32 {
	if d := s.Find(t); len(d) >= 4 {
		return binary.BigEndian.Uint32(d)
	}
	return 0
}

// Issuer returns what the signature says about the key that made it: its
// fingerprint, or nil, and its ID, or nil.
func (s *Signature) Issuer() (fingerprint, id []byte) {
	if d := s.Find(SubFingerprint); len(d) == 21 && d[0] == 4 {
		fingerprint = d[1:]
	}
	id = s.issuer
	// The ID counts also outside of the part that is hashed. It is only a
	// hint, because the key that it names must still fit the signature.
	for _, p := range s.Subpackets {
		if id == nil && p.Type == SubIssuer && len(p.Data) == 8 {
			id = p.Data
		}
	}
	return fingerprint, id
}

// CanBeOf reports whether the key with the given fingerprint can have made s,
// by what s says. The end of a fingerprint is the ID of the key, and one of
// the two is enough. Only a check of s with the key proves it.
func (s *Signature) CanBeOf(fingerprint []byte) bool {
	print, id := s.Issuer()
	key := fingerprint[len(fingerprint)-8:]
	return print == nil && id == nil || bytes.Equal(id, key) || bytes.HasSuffix(print, key)
}

// Embedded returns the first signature inside s, hashed or not, or nil when
// s has none that can be read.
func (s *Signature) Embedded() *Signature {
	for _, p := range s.Subpackets {
		if p.Type == SubEmbedded {
			e, err := ParseSignature(p.Data)
			if err != nil {
				return nil
			}
			return e
		}
	}
	return nil
}

// Sum adds to h, which has the data, what the signature covers of itself,
// and returns the hash.
func (s *Signature) Sum(h hash.Hash) []byte {
	h.Write(s.head)
	if s.Version >= 4 {
		var end [6]byte
		end[0], end[1] = s.Version, 0xff
		binary.BigEndian.PutUint32(end[2:], uint32(len(s.head)))
		h.Write(end[:])
	}
	return h.Sum(nil)
}

// ID returns the hash that gpgv calls the ID of the signature. It covers the
// algorithms, the time and the numbers.
func (s *Signature) ID() []byte {
	h := sha1.New()
	h.Write([]byte{s.KeyAlgo, s.HashAlgo})
	h.Write(binary.BigEndian.AppendUint32(nil, s.Created))
	for _, n := range s.numbers {
		var size int
		if len(n) > 0 {
			size = 8*len(n) - bits.LeadingZeros8(n[0])
		}
		h.Write(binary.BigEndian.AppendUint16(nil, uint16(size)))
		h.Write(n)
	}
	return h.Sum(nil)
}
