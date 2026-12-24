// Package sshkey holds what the applets of SSH share: the keys and their
// files, the fingerprints, the file known_hosts, the options of
// authorized_keys, the certificates, the signatures of ssh-keygen -Y, the
// prompt for a passphrase and the connection to an agent. It follows
// OpenSSH 10.6p2 (D47, D51).
//
// The keys are the types of golang.org/x/crypto/ssh: a public key is an
// [ssh.PublicKey], and a [Private] holds the [crypto.Signer] that
// [ssh.NewSignerFromKey] takes. ssh and sshd can use the keys of this
// package with the connections of golang.org/x/crypto/ssh as they are.
//
// The package reaches files, the clock, the terminal and the network only
// through an [applet.Invocation] (D49). No message and no error holds a
// passphrase or a part of a private key.
package sshkey

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Version is the first line of ssh -V of the release that the applets
// follow, without the version of OpenSSL.
const Version = "OpenSSH_10.6p2"

// MaxFile is the largest file of a key that the package reads, which is
// SSHBUF_SIZE_MAX of OpenSSH.
const MaxFile = 0x8000000

// MaxLine is the largest line of a file of public keys that the package
// reads. The largest key, RSA with 16384 bits, takes about 3 KB, and a
// certificate has at most 256 principals.
const MaxLine = 1 << 20

// The bounds of the length of an RSA key.
const (
	MinRSABits = 1024
	MaxRSABits = 16384
)

// Kind is a family of keys, as ssh-keygen -t names it.
type Kind int

// The kinds of keys. The kinds that end in SK are held by a FIDO device.
// The package reads their public keys and has no access to a device.
const (
	KindUnknown Kind = iota
	KindRSA
	KindECDSA
	KindED25519
	KindMLDSA44ED25519
	KindECDSASK
	KindED25519SK
)

// algorithm describes a name of an algorithm.
type algorithm struct {
	name  string
	short string
	kind  Kind
	bits  int
	cert  bool
	// sig is true for a name of a signature only, such as rsa-sha2-256,
	// which is no name of a key.
	sig bool
}

// algorithms holds the algorithms of OpenSSH.
var algorithms = []algorithm{
	{name: ssh.KeyAlgoED25519, short: "ED25519", kind: KindED25519, bits: 256},
	{name: ssh.CertAlgoED25519v01, short: "ED25519-CERT", kind: KindED25519, bits: 256, cert: true},
	{name: ssh.KeyAlgoSKED25519, short: "ED25519-SK", kind: KindED25519SK, bits: 256},
	{name: ssh.CertAlgoSKED25519v01, short: "ED25519-SK-CERT", kind: KindED25519SK, bits: 256, cert: true},
	{name: ssh.KeyAlgoECDSA256, short: "ECDSA", kind: KindECDSA, bits: 256},
	{name: ssh.CertAlgoECDSA256v01, short: "ECDSA-CERT", kind: KindECDSA, bits: 256, cert: true},
	{name: ssh.KeyAlgoECDSA384, short: "ECDSA", kind: KindECDSA, bits: 384},
	{name: ssh.CertAlgoECDSA384v01, short: "ECDSA-CERT", kind: KindECDSA, bits: 384, cert: true},
	{name: ssh.KeyAlgoECDSA521, short: "ECDSA", kind: KindECDSA, bits: 521},
	{name: ssh.CertAlgoECDSA521v01, short: "ECDSA-CERT", kind: KindECDSA, bits: 521, cert: true},
	{name: ssh.KeyAlgoSKECDSA256, short: "ECDSA-SK", kind: KindECDSASK, bits: 256},
	{name: ssh.CertAlgoSKECDSA256v01, short: "ECDSA-SK-CERT", kind: KindECDSASK, bits: 256, cert: true},
	{name: ssh.KeyAlgoRSA, short: "RSA", kind: KindRSA},
	{name: ssh.KeyAlgoRSASHA256, short: "RSA", kind: KindRSA, sig: true},
	{name: ssh.KeyAlgoRSASHA512, short: "RSA", kind: KindRSA, sig: true},
	{name: ssh.CertAlgoRSAv01, short: "RSA-CERT", kind: KindRSA, cert: true},
	{name: ssh.KeyAlgoMLDSA44Ed25519, short: "MLDSA44-ED25519", kind: KindMLDSA44ED25519, bits: 512},
	{name: ssh.CertAlgoMLDSA44Ed25519, short: "MLDSA44-ED25519-CERT", kind: KindMLDSA44ED25519, bits: 512, cert: true},
}

// lookup returns the algorithm of a key with the name name.
func lookup(name string) (algorithm, bool) {
	for _, a := range algorithms {
		if a.name == name && !a.sig {
			return a, true
		}
	}
	return algorithm{}, false
}

// ParseKind returns the kind of keys with the name name, and the length of
// its keys when the name gives one, such as ecdsa-sha2-nistp384. The name
// is a short name, such as rsa, in any case, or a whole name, such as
// ssh-ed25519 or rsa-sha2-256. cert is true for the name of a certificate,
// which has no short name.
func ParseKind(name string) (kind Kind, bits int, cert bool) {
	for _, a := range algorithms {
		if !a.cert && strings.EqualFold(a.short, name) {
			return a.kind, 0, false
		}
	}
	for _, a := range algorithms {
		if a.name == name {
			return a.kind, a.bits, a.cert
		}
	}
	return KindUnknown, 0, false
}

// KindOf returns the kind of the public key k. A certificate has the kind
// of its key.
func KindOf(k ssh.PublicKey) Kind {
	a, _ := lookup(k.Type())
	return a.kind
}

// TypeName returns the short name of the type of k in capital letters, as
// ssh-keygen -l prints it, such as ED25519 or RSA-CERT.
func TypeName(k ssh.PublicKey) string {
	if a, ok := lookup(k.Type()); ok {
		return a.short
	}
	return "unknown"
}

// Bits returns the length of the key k in bits, as ssh-keygen -l prints it.
func Bits(k ssh.PublicKey) int {
	k = Plain(k)
	if c, ok := k.(ssh.CryptoPublicKey); ok {
		if r, ok := c.CryptoPublicKey().(*rsa.PublicKey); ok {
			return r.N.BitLen()
		}
	}
	a, _ := lookup(k.Type())
	return a.bits
}

// Plain returns the key of the certificate k, or k when it is no
// certificate.
func Plain(k ssh.PublicKey) ssh.PublicKey {
	if c, ok := k.(*ssh.Certificate); ok {
		return c.Key
	}
	return k
}

// Equal reports whether a and b are the same key, or the same certificate.
func Equal(a, b ssh.PublicKey) bool {
	return a != nil && b != nil && bytes.Equal(a.Marshal(), b.Marshal())
}

// EqualPublic reports whether a and b have the same key. It compares a
// certificate by its key.
func EqualPublic(a, b ssh.PublicKey) bool {
	return a != nil && b != nil && Equal(Plain(a), Plain(b))
}

// ParseBlob reads the public key or the certificate in the wire format of
// SSH. It refuses the types that OpenSSH does not have, an RSA key that is
// too short, and a certificate whose signature is not right.
func ParseBlob(blob []byte) (ssh.PublicKey, error) {
	k, err := ssh.ParsePublicKey(blob)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	if err := check(k); err != nil {
		return nil, err
	}
	c, ok := k.(*ssh.Certificate)
	if !ok {
		return k, nil
	}
	if err := checkCert(c); err != nil {
		return nil, err
	}
	return c, nil
}

// check refuses a key that OpenSSH refuses.
func check(k ssh.PublicKey) error {
	if _, ok := lookup(k.Type()); !ok {
		return ErrUnknownType
	}
	if KindOf(k) == KindRSA && Bits(k) < MinRSABits {
		return ErrKeyLength
	}
	return nil
}

// ParsePublic reads a public key at the start of the text s, in the form
// "TYPE BASE64 COMMENT", and returns the key and the text after it, without
// the spaces before it.
func ParsePublic(s string) (ssh.PublicKey, string, error) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return nil, s, ErrFormat
	}
	typ := s[:i]
	if _, ok := lookup(typ); !ok {
		return nil, s, ErrFormat
	}
	rest := strings.TrimLeft(s[i:], " \t")
	data, rest := cutSpace(rest)
	if data == "" {
		return nil, s, ErrFormat
	}
	blob, err := decodeBase64(data)
	if err != nil {
		return nil, s, err
	}
	k, err := ParseBlob(blob)
	if err != nil {
		return nil, s, err
	}
	if k.Type() != typ {
		return nil, s, ErrTypeMismatch
	}
	return k, rest, nil
}

// decodeBase64 decodes s, which can hold a carriage return or a newline at
// its end.
func decodeBase64(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	return b, nil
}

// cutSpace cuts s at the first run of spaces and tabs.
func cutSpace(s string) (string, string) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t")
}

// Text returns the public key k as a line of a file holds it, without a
// comment and a newline: "TYPE BASE64".
func Text(k ssh.PublicKey) string {
	return k.Type() + " " + base64.StdEncoding.EncodeToString(k.Marshal())
}

// Private is a private key and its comment.
type Private struct {
	// Key is an *rsa.PrivateKey, an *ecdsa.PrivateKey, an
	// ed25519.PrivateKey or an *ssh.CompositePrivateKey.
	Key crypto.Signer
	// Comment is the comment of the key.
	Comment string
	// HasComment is false when the file of the key has no place for a
	// comment, as a PEM file.
	HasComment bool
}

// Public returns the public key of p. It returns nil when p holds a key of
// a type that SSH does not have, which no function of this package returns.
func (p *Private) Public() ssh.PublicKey {
	k, err := ssh.NewPublicKey(p.Key.Public())
	if err != nil {
		return nil
	}
	return k
}

// Signer returns a signer of SSH for p.
func (p *Private) Signer() (ssh.AlgorithmSigner, error) {
	s, err := ssh.NewSignerFromKey(p.Key)
	if err != nil {
		return nil, fmt.Errorf("making a signer: %w", err)
	}
	as, ok := s.(ssh.AlgorithmSigner)
	if !ok {
		return nil, ErrSignAlgorithm
	}
	return as, nil
}

// Generate makes a new private key of the kind kind with the length bits.
// The length matters only for RSA and ECDSA. The randomness comes from
// crypto/rand.
func Generate(kind Kind, bits int) (*Private, error) {
	var key crypto.Signer
	var err error
	switch kind {
	case KindRSA:
		if bits < MinRSABits || bits > MaxRSABits {
			return nil, ErrKeyLength
		}
		key, err = rsa.GenerateKey(rand.Reader, bits)
	case KindECDSA:
		c := CurveOf(bits)
		if c == nil {
			return nil, ErrKeyLength
		}
		key, err = ecdsa.GenerateKey(c, rand.Reader)
	case KindED25519:
		var k ed25519.PrivateKey
		_, k, err = ed25519.GenerateKey(rand.Reader)
		key = k
	case KindMLDSA44ED25519:
		var k *ssh.CompositePrivateKey
		k, err = ssh.GenerateCompositeKey(ssh.KeyAlgoMLDSA44Ed25519)
		key = k
	default:
		return nil, ErrUnknownType
	}
	if err != nil {
		return nil, fmt.Errorf("generating the key: %w", err)
	}
	return &Private{Key: key, HasComment: true}, nil
}

// CurveOf returns the curve of an ECDSA key of the length bits, or nil
// when SSH has none.
func CurveOf(bits int) elliptic.Curve {
	switch bits {
	case 256:
		return elliptic.P256()
	case 384:
		return elliptic.P384()
	case 521:
		return elliptic.P521()
	}
	return nil
}
