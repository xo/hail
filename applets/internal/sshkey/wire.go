package sshkey

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"encoding/binary"
	"math/big"

	"golang.org/x/crypto/ssh"
)

// Reader reads the fields of a message in the wire format of SSH (RFC
// 4251, section 5). After a field that is cut, Err returns ErrFormat and
// each further field is empty. A field is a part of the message, so that
// no length of the message leads to an allocation.
type Reader struct {
	b   []byte
	err error
}

// NewReader returns a reader of the message b.
func NewReader(b []byte) *Reader {
	return &Reader{b: b}
}

// Err returns the error of the fields so far.
func (r *Reader) Err() error { return r.err }

// Rest returns the bytes that no field took.
func (r *Reader) Rest() []byte { return r.b }

// take returns the next n bytes.
func (r *Reader) take(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.err = ErrFormat
		return nil
	}
	b := r.b[:n:n]
	r.b = r.b[n:]
	return b
}

// Byte reads one byte.
func (r *Reader) Byte() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

// Uint32 reads a number of 32 bits.
func (r *Reader) Uint32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

// Uint64 reads a number of 64 bits.
func (r *Reader) Uint64() uint64 {
	if b := r.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

// Bytes reads a string. It is a part of the message and no copy.
func (r *Reader) Bytes() []byte {
	n := r.Uint32()
	if r.err != nil {
		return nil
	}
	if uint64(n) > uint64(len(r.b)) {
		r.err = ErrFormat
		return nil
	}
	return r.take(int(n))
}

// String reads a string that holds no NUL, as sshbuf_get_cstring does. One
// NUL at the end is allowed, and String leaves it out.
func (r *Reader) String() string {
	b := r.Bytes()
	for i, c := range b {
		if c == 0 {
			if i != len(b)-1 {
				r.err = ErrFormat
				return ""
			}
			b = b[:i]
			break
		}
	}
	return string(b)
}

// maxNumber is the longest number that the package reads, in bytes: 16384
// bits and the byte of the sign.
const maxNumber = MaxRSABits/8 + 1

// Number reads a number of any length that is not negative.
func (r *Reader) Number() *big.Int {
	b := r.Bytes()
	if len(b) > maxNumber || len(b) > 0 && b[0]&0x80 != 0 {
		r.err = ErrFormat
	}
	if r.err != nil {
		return new(big.Int)
	}
	return new(big.Int).SetBytes(b)
}

// AppendString adds the string s to the message b in the wire format.
func AppendString[T ~[]byte | ~string](b []byte, s T) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

// appendNumber adds the number n to the message b in the wire format.
func appendNumber(b []byte, n *big.Int) []byte {
	v := n.Bytes()
	if len(v) > 0 && v[0]&0x80 != 0 {
		v = append([]byte{0}, v...)
	}
	return AppendString(b, v)
}

// appendPrivate adds the private key key to the message b, with its type
// first, as sshkey_private_serialize of OpenSSH writes it.
func appendPrivate(b []byte, key crypto.Signer) ([]byte, error) {
	switch k := key.(type) {
	case *rsa.PrivateKey:
		if len(k.Primes) != 2 {
			return nil, ErrFormat
		}
		b = AppendString(b, ssh.KeyAlgoRSA)
		b = appendNumber(b, k.N)
		b = appendNumber(b, big.NewInt(int64(k.E)))
		b = appendNumber(b, k.D)
		b = appendNumber(b, new(big.Int).ModInverse(k.Primes[1], k.Primes[0]))
		b = appendNumber(b, k.Primes[0])
		return appendNumber(b, k.Primes[1]), nil
	case *ecdsa.PrivateKey:
		pub, err := k.PublicKey.Bytes()
		if err != nil {
			return nil, ErrFormat
		}
		d, err := k.Bytes()
		if err != nil {
			return nil, ErrFormat
		}
		curve := ecdsaName(k)
		b = AppendString(b, "ecdsa-sha2-"+curve)
		b = AppendString(b, curve)
		b = AppendString(b, pub)
		return appendNumber(b, new(big.Int).SetBytes(d)), nil
	case ed25519.PrivateKey:
		b = AppendString(b, ssh.KeyAlgoED25519)
		b = AppendString(b, k[ed25519.SeedSize:])
		return AppendString(b, k), nil
	case *ssh.CompositePrivateKey:
		pub, err := ssh.NewPublicKey(k.Public())
		if err != nil {
			return nil, ErrUnknownType
		}
		r := NewReader(pub.Marshal())
		b = AppendString(b, r.Bytes())
		b = AppendString(b, r.Bytes())
		return AppendString(b, k.Bytes()), nil
	}
	return nil, ErrUnknownType
}

// ecdsaName returns the name of the curve of k in SSH, such as nistp256.
func ecdsaName(k *ecdsa.PrivateKey) string {
	switch k.Curve.Params().BitSize {
	case 256:
		return "nistp256"
	case 384:
		return "nistp384"
	}
	return "nistp521"
}

// ReadPrivate reads a private key with its type, as an agent gets it and
// as the private part of a file of OpenSSH holds it. A key with a
// certificate gives the certificate too. The key is checked: its public
// part belongs to its private part, and the certificate to the key. The
// results share no memory with the message, so that the caller can clear it.
func (r *Reader) ReadPrivate() (crypto.Signer, *ssh.Certificate, error) {
	typ := r.String()
	a, ok := lookup(typ)
	if !ok {
		if r.err != nil {
			return nil, nil, r.err
		}
		return nil, nil, ErrUnknownType
	}
	var cert *ssh.Certificate
	if a.cert {
		k, err := ParseBlob(bytes.Clone(r.Bytes()))
		if err != nil {
			return nil, nil, err
		}
		if cert, ok = k.(*ssh.Certificate); !ok || cert.Type() != typ {
			return nil, nil, ErrTypeMismatch
		}
	}
	var key crypto.Signer
	var err error
	switch a.kind {
	case KindRSA:
		key, err = r.rsa(cert)
	case KindECDSA:
		key, err = r.ecdsa(a.bits, cert)
	case KindED25519:
		key, err = r.ed25519()
	case KindMLDSA44ED25519:
		pub, priv := r.Bytes(), r.Bytes()
		if r.err == nil {
			key, err = composite(pub, priv)
		}
	default:
		return nil, nil, ErrUnknownType
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	if err != nil {
		return nil, nil, err
	}
	if cert != nil {
		pub, err := ssh.NewPublicKey(key.Public())
		if err != nil || !Equal(pub, cert.Key) {
			return nil, nil, ErrCertMismatch
		}
	}
	return key, cert, nil
}

// composite reads a key of ML-DSA-44 with Ed25519 from its public part and
// its two seeds.
func composite(pub, priv []byte) (crypto.Signer, error) {
	k, err := ssh.NewCompositePrivateKey(ssh.KeyAlgoMLDSA44Ed25519, bytes.Clone(priv))
	if err != nil {
		return nil, ErrFormat
	}
	p, err := ssh.NewPublicKey(k.Public())
	if err != nil {
		return nil, ErrFormat
	}
	r := NewReader(p.Marshal())
	_ = r.Bytes()
	if string(r.Bytes()) != string(pub) {
		return nil, ErrFormat
	}
	return k, nil
}

// rsa reads the fields of an RSA key. With a certificate, the modulus and
// the exponent come from it.
func (r *Reader) rsa(cert *ssh.Certificate) (crypto.Signer, error) {
	var n, e *big.Int
	if cert != nil {
		c, ok := cert.Key.(ssh.CryptoPublicKey)
		if !ok {
			return nil, ErrFormat
		}
		pub, ok := c.CryptoPublicKey().(*rsa.PublicKey)
		if !ok {
			return nil, ErrFormat
		}
		n, e = pub.N, big.NewInt(int64(pub.E))
	} else {
		n, e = r.Number(), r.Number()
	}
	d := r.Number()
	_ = r.Number() // the inverse of q, which Precompute finds again
	p, q := r.Number(), r.Number()
	if r.err != nil {
		return nil, r.err
	}
	return newRSA(n, e, d, p, q)
}

// newRSA makes an RSA key from its numbers and checks it. The bounds come
// first, because the check takes a time that grows with the cube of the
// length.
func newRSA(n, e, d, p, q *big.Int) (*rsa.PrivateKey, error) {
	switch {
	case n.BitLen() < MinRSABits:
		return nil, ErrKeyLength
	case n.BitLen() > MaxRSABits, e.BitLen() > 24, e.Cmp(big.NewInt(3)) < 0, e.Bit(0) == 0,
		d.BitLen() > MaxRSABits, p.BitLen() > MaxRSABits/2, q.BitLen() > MaxRSABits/2,
		p.Sign() <= 0, q.Sign() <= 0:
		return nil, ErrFormat
	}
	k := &rsa.PrivateKey{
		PublicKey: rsa.PublicKey{N: n, E: int(e.Int64())},
		D:         d,
		Primes:    []*big.Int{p, q},
	}
	if err := k.Validate(); err != nil {
		return nil, ErrFormat
	}
	k.Precompute()
	return k, nil
}

// ecdsa reads the fields of an ECDSA key of the length bits. With a
// certificate, the public part comes from it.
func (r *Reader) ecdsa(bits int, cert *ssh.Certificate) (crypto.Signer, error) {
	var pub []byte
	if cert == nil {
		if name := r.String(); name != map[int]string{256: "nistp256", 384: "nistp384", 521: "nistp521"}[bits] {
			return nil, ErrFormat
		}
		pub = r.Bytes()
	}
	d := r.Number()
	if r.err != nil {
		return nil, r.err
	}
	curve := CurveOf(bits)
	size := (curve.Params().BitSize + 7) / 8
	if d.BitLen() > size*8 {
		return nil, ErrFormat
	}
	k, err := ecdsa.ParseRawPrivateKey(curve, d.FillBytes(make([]byte, size)))
	if err != nil {
		return nil, ErrFormat
	}
	if cert == nil {
		got, err := k.PublicKey.Bytes()
		if err != nil || string(got) != string(pub) {
			return nil, ErrFormat
		}
	}
	return k, nil
}

// ed25519 reads the fields of an Ed25519 key.
func (r *Reader) ed25519() (crypto.Signer, error) {
	pub, priv := r.Bytes(), r.Bytes()
	if r.err != nil {
		return nil, r.err
	}
	if len(pub) != ed25519.PublicKeySize || len(priv) != ed25519.PrivateKeySize {
		return nil, ErrFormat
	}
	// The second half of the private part must be the public key of the
	// seed. A signature with another public key gives the private key away.
	k := ed25519.NewKeyFromSeed(priv[:ed25519.SeedSize])
	if string(k) != string(priv) || string(k[ed25519.SeedSize:]) != string(pub) {
		return nil, ErrFormat
	}
	return k, nil
}
