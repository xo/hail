// Package pgptest makes OpenPGP keys and signatures for the tests of gpgv.
// It can make each packet with any content, also one that breaks the rules
// of RFC 9580, so that a test can show that the applet refuses it. Every
// key comes from a fixed seed, so each run gives the same bytes.
package pgptest

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/bits"
	"strings"
)

// The tags of the packets.
const (
	TagSignature = 2
	TagOnePass   = 4
	TagKey       = 6
	TagData      = 8
	TagMarker    = 10
	TagLiteral   = 11
	TagUserID    = 13
	TagSubkey    = 14
	TagAttribute = 17
)

// The numbers of the subpackets of a signature.
const (
	SubCreated     = 2
	SubExpires     = 3
	SubRevocable   = 7
	SubKeyExpires  = 9
	SubRevoker     = 12
	SubIssuer      = 16
	SubNotation    = 20
	SubPrimaryUser = 25
	SubPolicy      = 26
	SubFlags       = 27
	SubSigner      = 28
	SubReason      = 29
	SubFeatures    = 30
	SubEmbedded    = 32
	SubFingerprint = 33
)

// T0 is the time when the keys of the tests were made, 2020-01-01.
const T0 = 1577836800

// Day is the number of seconds of a day.
const Day = 86400

// U32 returns v in four bytes.
func U32(v uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, v)
}

// Packet returns the packet of the tag tag with the content body, with the
// header of the new form.
func Packet(tag byte, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append(append([]byte{0xc0 | tag}, Length(len(b))...), b...)
}

// OldPacket returns the packet of the tag tag with the header of the old
// form, with a length of two bytes.
func OldPacket(tag byte, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append([]byte{0x80 | tag<<2 | 1, byte(len(b) >> 8), byte(len(b))}, b...)
}

// Length returns the length n in the new form.
func Length(n int) []byte {
	switch {
	case n < 192:
		return []byte{byte(n)}
	case n < 8384:
		return []byte{byte((n-192)>>8) + 192, byte(n - 192)}
	}
	return append([]byte{0xff}, U32(uint32(n))...)
}

// MPI returns the number in b as OpenPGP writes it.
func MPI(b []byte) []byte {
	b = bytes.TrimLeft(b, "\x00")
	n := 0
	if len(b) > 0 {
		n = 8*len(b) - bits.LeadingZeros8(b[0])
	}
	return append([]byte{byte(n >> 8), byte(n)}, b...)
}

// Sub is a subpacket of a signature.
type Sub struct {
	Type     byte
	Critical bool
	Data     []byte
}

// subs returns the area of the subpackets, without its length.
func subs(list []Sub) []byte {
	var out []byte
	for _, s := range list {
		t := s.Type
		if s.Critical {
			t |= 0x80
		}
		out = append(append(append(out, Length(len(s.Data)+1)...), t), s.Data...)
	}
	return out
}

// Key is an Ed25519 key.
type Key struct {
	Created uint32
	// New is true for the algorithm 27 of RFC 9580, and false for the
	// algorithm 22 with the name of the curve.
	New     bool
	Private ed25519.PrivateKey
}

// NewKey returns the key whose seed comes from the name name.
func NewKey(name string, created uint32) *Key {
	seed := sha256.Sum256([]byte("hail pgptest " + name))
	return &Key{Created: created, Private: ed25519.NewKeyFromSeed(seed[:])}
}

// oid is the name of the curve Ed25519 in the algorithm 22.
var oid = []byte{0x09, 0x2b, 0x06, 0x01, 0x04, 0x01, 0xda, 0x47, 0x0f, 0x01}

// Algorithm returns the number of the algorithm of k.
func (k *Key) Algorithm() byte {
	if k.New {
		return 27
	}
	return 22
}

// Body returns the content of the packet of k.
func (k *Key) Body() []byte {
	b := append([]byte{4}, U32(k.Created)...)
	b = append(b, k.Algorithm())
	pub := k.Private.Public().(ed25519.PublicKey)
	if k.New {
		return append(b, pub...)
	}
	return append(append(b, oid...), MPI(append([]byte{0x40}, pub...))...)
}

// Hashed returns the bytes of k that a signature on a key covers.
func (k *Key) Hashed() []byte {
	b := k.Body()
	return append([]byte{0x99, byte(len(b) >> 8), byte(len(b))}, b...)
}

// Fingerprint returns the fingerprint of k.
func (k *Key) Fingerprint() []byte {
	s := sha1.Sum(k.Hashed())
	return s[:]
}

// ID returns the ID of k.
func (k *Key) ID() []byte {
	return k.Fingerprint()[12:]
}

// UserHashed returns the bytes of the user ID uid that a signature on it
// covers.
func UserHashed(uid string) []byte {
	return append(append([]byte{0xb4}, U32(uint32(len(uid)))...), uid...)
}

// Sig describes a signature.
type Sig struct {
	Type byte
	// Version is the version of the packet, 4 when it is 0.
	Version byte
	// Hash is the hash, SHA-512 when it is 0.
	Hash crypto.Hash
	// Created is the time of the signature. A signature without the
	// subpacket of the time has NoTime.
	Created uint32
	NoTime  bool
	// NoIssuer leaves out the subpackets that name the key.
	NoIssuer bool
	// Hashed and Unhashed hold more subpackets.
	Hashed, Unhashed []Sub
	// Damage changes the signature when it is true.
	Damage bool
}

// hashIDs holds the number of each hash.
var hashIDs = map[crypto.Hash]byte{
	crypto.MD5: 1, crypto.SHA1: 2, crypto.RIPEMD160: 3, crypto.SHA256: 8,
	crypto.SHA384: 9, crypto.SHA512: 10, crypto.SHA224: 11,
}

// Body4 returns the content of the packet of the signature s of k over data.
func (k *Key) Body4(s Sig, data ...[]byte) []byte {
	if s.Version == 0 {
		s.Version = 4
	}
	if s.Hash == 0 {
		s.Hash = crypto.SHA512
	}
	h := s.Hash.New()
	for _, d := range data {
		h.Write(d)
	}
	var hashed []Sub
	if !s.NoIssuer {
		hashed = append(hashed, Sub{Type: SubFingerprint, Data: append([]byte{4}, k.Fingerprint()...)})
	}
	if !s.NoTime {
		hashed = append(hashed, Sub{Type: SubCreated, Data: U32(s.Created)})
	}
	area := subs(append(hashed, s.Hashed...))
	head := append([]byte{s.Version, s.Type, k.Algorithm(), hashIDs[s.Hash], byte(len(area) >> 8), byte(len(area))}, area...)
	h.Write(head)
	h.Write(append([]byte{s.Version, 0xff}, U32(uint32(len(head)))...))
	sum := h.Sum(nil)
	var unhashed []Sub
	if !s.NoIssuer {
		unhashed = append(unhashed, Sub{Type: SubIssuer, Data: k.ID()})
	}
	area = subs(append(unhashed, s.Unhashed...))
	out := append(append(head, byte(len(area)>>8), byte(len(area))), area...)
	out = append(out, sum[0], sum[1])
	if s.Damage {
		sum[8] ^= 1
	}
	return append(out, k.signMPIs(sum)...)
}

// signMPIs returns the signature of k on the hash sum, as a signature packet
// holds it.
func (k *Key) signMPIs(sum []byte) []byte {
	raw := ed25519.Sign(k.Private, sum)
	if k.New {
		return raw
	}
	return append(MPI(raw[:32]), MPI(raw[32:])...)
}

// Sign returns the packet of the signature s of k over data.
func (k *Key) Sign(s Sig, data ...[]byte) []byte {
	return Packet(TagSignature, k.Body4(s, data...))
}

// Certify returns the packet of a signature of k on the user ID uid of the
// key on, with the type 0x13 when s has none.
func (k *Key) Certify(on *Key, uid string, s Sig) []byte {
	if s.Type == 0 {
		s.Type = 0x13
	}
	return k.Sign(s, on.Hashed(), UserHashed(uid))
}

// Flags returns the subpacket of the flags of a key.
func Flags(f byte) Sub {
	return Sub{Type: SubFlags, Data: []byte{f}}
}

// User returns the user ID uid and the signature s of k on it.
func (k *Key) User(uid string, s Sig) []byte {
	return append(Packet(TagUserID, []byte(uid)), k.Certify(k, uid, s)...)
}

// Bind returns the packet of the subkey sub and the signature s of k that
// binds it. With back, the signature holds the back signature of sub.
func (k *Key) Bind(sub *Key, s Sig, back bool) []byte {
	if s.Type == 0 {
		s.Type = 0x18
	}
	if back {
		b := sub.Body4(Sig{Type: 0x19, Created: s.Created}, k.Hashed(), sub.Hashed())
		s.Hashed = append(s.Hashed[:len(s.Hashed):len(s.Hashed)], Sub{Type: SubEmbedded, Data: b})
	}
	return append(Packet(TagSubkey, sub.Body()), k.Sign(s, k.Hashed(), sub.Hashed())...)
}

// Public returns the packet of k as a primary key.
func (k *Key) Public() []byte {
	return Packet(TagKey, k.Body())
}

// Block returns the packet of k as a primary key, with the user ID uid,
// whose signature gives the flags flags and the time of k.
func (k *Key) Block(uid string, flags byte) []byte {
	return append(k.Public(), k.User(uid, Sig{Created: k.Created, Hashed: []Sub{Flags(flags)}})...)
}

// OnePass returns the packet that comes before the data of a signed message.
func (k *Key) OnePass(typ byte, hash crypto.Hash, last byte) []byte {
	return Packet(TagOnePass, []byte{3, typ, hashIDs[hash], k.Algorithm()}, k.ID(), []byte{last})
}

// Literal returns the packet of the data data.
func Literal(format byte, name string, date uint32, data []byte) []byte {
	return Packet(TagLiteral, []byte{format, byte(len(name))}, []byte(name), U32(date), data)
}

// Armor returns data in armor of the kind kind, such as "PGP SIGNATURE".
func Armor(kind string, data []byte) string {
	var b strings.Builder
	b.WriteString("-----BEGIN " + kind + "-----\n\n")
	t := base64.StdEncoding.EncodeToString(data)
	for len(t) > 64 {
		b.WriteString(t[:64] + "\n")
		t = t[64:]
	}
	b.WriteString(t + "\n=" + base64.StdEncoding.EncodeToString(CRC(data)) + "\n-----END " + kind + "-----\n")
	return b.String()
}

// CRC returns the checksum of the armor of data.
func CRC(data []byte) []byte {
	c := uint32(0xb704ce)
	for _, b := range data {
		c ^= uint32(b) << 16
		for range 8 {
			c <<= 1
			if c&0x1000000 != 0 {
				c ^= 0x1864cfb
			}
		}
	}
	return []byte{byte(c >> 16), byte(c >> 8), byte(c)}
}

// Cleartext returns the cleartext signature of k on the text text, whose
// last newline is not signed.
func (k *Key) Cleartext(text string, s Sig) string {
	s.Type = 1
	if s.Hash == 0 {
		s.Hash = crypto.SHA512
	}
	var body, signed []string
	for _, l := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		signed = append(signed, strings.TrimRight(l, " \t\r"))
		if strings.HasPrefix(l, "-") || strings.HasPrefix(l, "From ") {
			l = "- " + l
		}
		body = append(body, l)
	}
	name := strings.ReplaceAll(s.Hash.String(), "-", "")
	return "-----BEGIN PGP SIGNED MESSAGE-----\nHash: " + name + "\n\n" + strings.Join(body, "\n") + "\n" +
		Armor("PGP SIGNATURE", k.Sign(s, []byte(strings.Join(signed, "\r\n"))))
}
