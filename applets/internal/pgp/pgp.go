// Package pgp reads the parts of OpenPGP that the applet gpgv needs to check
// a signature: the packets, the armor, the cleartext framework and the
// keybox of GnuPG. It follows RFC 4880 and RFC 9580, and it is written
// from those documents and from what gpgv answers (D117).
//
// The package reads data that nobody has checked yet. Every read has a
// limit, and a packet that breaks a rule is an error. It holds no policy: it
// says whether a signature fits a key and some data, and the applet decides
// what that means.
//
// hail has no private key and makes no signature, so the package has no code
// for either. The package pgptest makes both for the tests.
package pgp

import (
	"crypto"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"hash"
	"math/bits"
	"reflect"
	"strconv"

	"golang.org/x/crypto/ripemd160"
)

// The tags of the packets that gpgv knows.
const (
	TagEncryptedKey  = 1
	TagSignature     = 2
	TagSymmetricKey  = 3
	TagOnePass       = 4
	TagSecretKey     = 5
	TagPublicKey     = 6
	TagSecretSubkey  = 7
	TagCompressed    = 8
	TagEncrypted     = 9
	TagMarker        = 10
	TagLiteral       = 11
	TagTrust         = 12
	TagUserID        = 13
	TagPublicSubkey  = 14
	TagAttribute     = 17
	TagEncryptedMDC  = 18
	TagMDC           = 19
	TagEncryptedAEAD = 20
)

// The algorithms of public keys.
const (
	RSA            = 1
	RSAEncryptOnly = 2
	RSASignOnly    = 3
	DSA            = 17
	ECDSA          = 19
	EdDSA          = 22
	Ed25519        = 27
)

// KeyAlgoName returns the name of the algorithm a of a public key as gpgv
// prints it, or "?" for an algorithm that it does not know.
func KeyAlgoName(a byte) string {
	switch a {
	case RSA, RSAEncryptOnly, RSASignOnly:
		return "RSA"
	case 16, 20:
		return "ELG"
	case DSA:
		return "DSA"
	case 18:
		return "ECDH"
	case ECDSA:
		return "ECDSA"
	case EdDSA, Ed25519:
		return "EDDSA"
	}
	return "?"
}

// hashes holds the hashes of OpenPGP that hail has, with their numbers and
// their names in GnuPG.
var hashes = []struct {
	id   byte
	name string
	hash crypto.Hash
	make func() hash.Hash
}{
	{1, "MD5", crypto.MD5, md5.New},
	{2, "SHA1", crypto.SHA1, sha1.New},
	{3, "RIPEMD160", crypto.RIPEMD160, ripemd160.New},
	{8, "SHA256", crypto.SHA256, sha256.New},
	{9, "SHA384", crypto.SHA384, sha512.New384},
	{10, "SHA512", crypto.SHA512, sha512.New},
	{11, "SHA224", crypto.SHA224, sha256.New224},
}

// NewHash returns a new hash of the number id, or false when hail has none.
func NewHash(id byte) (hash.Hash, bool) {
	for _, h := range hashes {
		if h.id == id {
			return h.make(), true
		}
	}
	return nil, false
}

// Clone returns a copy of the hash h, so that several signatures can add
// their own end to the same data.
func Clone(h hash.Hash) hash.Hash {
	if c, ok := h.(hash.Cloner); ok {
		if d, err := c.Clone(); err == nil {
			return d
		}
	}
	// RIPEMD-160 of golang.org/x/crypto has no Clone. Its state is a struct
	// of plain values behind a pointer.
	v := reflect.New(reflect.TypeOf(h).Elem())
	v.Elem().Set(reflect.ValueOf(h).Elem())
	return v.Interface().(hash.Hash)
}

// HashName returns the name of the hash of the number id, or "?".
func HashName(id byte) string {
	for _, h := range hashes {
		if h.id == id {
			return h.name
		}
	}
	return "?"
}

// HashByName returns the number of the hash of the name name, which must be
// in upper case, or 0.
func HashByName(name string) byte {
	for _, h := range hashes {
		if h.name == name {
			return h.id
		}
	}
	return 0
}

// The limits of what the package reads into memory. A signature of
// RSA with 4096 bits takes about 600 bytes, and a key with it about as much.
const (
	// MaxSignature is the largest signature packet.
	MaxSignature = 256 << 10
	// MaxKey is the largest packet of a key.
	MaxKey = 64 << 10
	// MaxUserID is the largest user ID.
	MaxUserID = 64 << 10
	// maxMPI is the largest number of a key or a signature, in bits.
	maxMPI = 16384
)

// ErrTooLarge is the error of a packet that is larger than its limit.
var ErrTooLarge = errors.New("packet is too large")

// errShort is the error of a packet that ends inside a field.
var errShort = errors.New("packet is too short")

// VersionError is the error of a signature or of a key with a version that
// the package does not read. Its value is the version.
type VersionError byte

// Error returns the text of e.
func (e VersionError) Error() string {
	return "unknown version " + strconv.Itoa(int(e))
}

// buffer takes fields from the start of a packet. After a read beyond the
// end, bad is true, and every later read gives nothing.
type buffer struct {
	b   []byte
	bad bool
	// odd is true after a number whose length in bits is wrong.
	odd bool
}

// take returns the next n bytes.
func (b *buffer) take(n int) []byte {
	if b.bad || n < 0 || n > len(b.b) {
		b.bad = true
		return nil
	}
	out := b.b[:n:n]
	b.b = b.b[n:]
	return out
}

// byte returns the next byte, or 0.
func (b *buffer) byte() byte {
	if v := b.take(1); v != nil {
		return v[0]
	}
	return 0
}

// uint returns the number in the next n bytes, or 0.
func (b *buffer) uint(n int) uint32 {
	var v uint32
	for _, c := range b.take(n) {
		v = v<<8 | uint32(c)
	}
	return v
}

// short reads a field with one byte for its length, such as the name of a
// curve. The lengths 0 and 255 are reserved (RFC 9580, section 9.2).
func (b *buffer) short() []byte {
	n := int(b.byte())
	if n == 0 || n == 255 {
		b.bad = true
		return nil
	}
	return b.take(n)
}

// mpi returns the next number of OpenPGP, without its length and without
// zeros at its start.
func (b *buffer) mpi() []byte {
	n := int(b.uint(2))
	if n > maxMPI {
		b.bad = true
		return nil
	}
	v := b.take((n + 7) / 8)
	for len(v) > 0 && v[0] == 0 {
		v = v[1:]
	}
	size := 8 * len(v)
	if len(v) > 0 {
		size -= bits.LeadingZeros8(v[0])
	}
	b.odd = b.odd || size != n
	return v
}
