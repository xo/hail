package pgp

import (
	"bytes"
	"crypto"
	"crypto/dsa"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
)

// The errors of Verify.
var (
	// ErrBad is the error of a signature that does not fit the key and the
	// data.
	ErrBad = errors.New("bad signature")
	// ErrAlgorithm is the error of a key that cannot sign, or whose
	// algorithm hail does not have.
	ErrAlgorithm = errors.New("invalid public key algorithm")
	// ErrCurve is the error of a key on a curve that hail does not have.
	ErrCurve = errors.New("unknown elliptic curve")
	// ErrKey is the error of a key whose numbers hail does not take.
	ErrKey = errors.New("bad public key")
)

// ShortHashError is the error of a signature whose hash is too short for its
// key. Its value is the number of bits that the key needs.
type ShortHashError int

// Error returns the text of e.
func (e ShortHashError) Error() string {
	return fmt.Sprintf("requires a %d bit or larger hash", int(e))
}

// curve is a curve of ECDSA.
type curve struct {
	name  string
	oid   []byte
	curve elliptic.Curve
	bits  int
}

// curves holds the curves of ECDSA that the standard library of Go has. It
// has none of the Brainpool curves and not secp256k1.
var curves = []curve{
	{"nistp256", []byte{0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07}, elliptic.P256(), 256},
	{"nistp384", []byte{0x2b, 0x81, 0x04, 0x00, 0x22}, elliptic.P384(), 384},
	// The hash of P-521 has 512 bits at most.
	{"nistp521", []byte{0x2b, 0x81, 0x04, 0x00, 0x23}, elliptic.P521(), 512},
}

// oidEd25519 names the curve of a key of the algorithm EdDSA.
var oidEd25519 = []byte{0x2b, 0x06, 0x01, 0x04, 0x01, 0xda, 0x47, 0x0f, 0x01}

// The limits of a key of RSA and of DSA, in bits. The time of a check grows
// with the size.
const (
	maxRSA  = 16384
	maxDSA  = 4096
	maxDSAQ = 512
)

// Key is the public part of a key of the version 4.
type Key struct {
	Algo    byte
	Created uint32
	// Fingerprint is the SHA-1 hash of the key. The ID of the key is its
	// last 8 bytes.
	Fingerprint []byte
	// Bits is the size of the key, for its name.
	Bits int

	body []byte
	// public is the key for the package of its algorithm, or nil.
	public any
	// curve is the curve of a key of ECDSA.
	curve *curve
	// err says why the key can check no signature.
	err error
}

// ParseKey reads the content of a packet of a public key. A key whose
// algorithm hail does not have is no error here, so that gpgv can say so. A
// key of the version 2, 3 or 5 has no fingerprint, so nothing finds it.
func ParseKey(data []byte) (*Key, error) {
	b := &buffer{b: data}
	if v := b.byte(); v != 4 {
		if b.bad {
			return nil, errShort
		}
		if v != 2 && v != 3 && v != 5 {
			return nil, VersionError(v)
		}
		k := &Key{err: VersionError(v)}
		if v == 5 {
			// Nothing finds this key, but its numbers must be whole. Their
			// length comes before them.
			b.take(4)
			k.Algo = b.byte()
			if size := b.uint(4); int64(size) != int64(len(b.b)) {
				return nil, errShort
			}
			if k.material(b); b.bad {
				return nil, errShort
			}
			k.public, k.err = nil, VersionError(v)
		}
		return k, nil
	}
	k := &Key{Created: b.uint(4), Algo: b.byte(), body: data}
	if b.bad || len(data) > 0xffff {
		return nil, errShort
	}
	sum := sha1.New()
	k.WriteHashed(sum)
	k.Fingerprint = sum.Sum(nil)
	if k.material(b); b.bad {
		return nil, errShort
	}
	if b.odd && k.CanSign() {
		// GnuPG computes the fingerprint from the right length. So this key
		// could be another copy of a good one, with a revocation.
		return nil, ErrKey
	}
	return k, nil
}

// ID returns the ID of k, or nil.
func (k *Key) ID() []byte {
	if k.Fingerprint == nil {
		return nil
	}
	return k.Fingerprint[len(k.Fingerprint)-8:]
}

// WriteHashed writes to w the bytes of k that a signature on k covers. An
// error of w is lost, because w is a hash.
func (k *Key) WriteHashed(w io.Writer) {
	_, _ = w.Write([]byte{0x99, byte(len(k.body) >> 8), byte(len(k.body))})
	_, _ = w.Write(k.body)
}

// UserID is the content of a user ID.
type UserID []byte

// WriteHashed writes to w the bytes of u that a signature on u covers, after
// those of the key.
func (u UserID) WriteHashed(w io.Writer) {
	_, _ = w.Write(binary.BigEndian.AppendUint32([]byte{0xb4}, uint32(len(u))))
	_, _ = w.Write(u)
}

// CanSign reports whether the algorithm of k can make signatures.
func (k *Key) CanSign() bool {
	switch k.Algo {
	case RSA, RSASignOnly, DSA, ECDSA, EdDSA, Ed25519:
		return true
	}
	return false
}

// Err returns the error why hail can check no signature of k, or nil.
func (k *Key) Err() error {
	return k.err
}

// Name returns the name of the algorithm of k with its size, such as
// "rsa4096" or "ed25519".
func (k *Key) Name() string {
	switch {
	case k.curve != nil:
		return k.curve.name
	case k.Algo == RSA, k.Algo == RSASignOnly, k.Algo == RSAEncryptOnly:
		return fmt.Sprintf("rsa%d", k.Bits)
	case k.Algo == DSA:
		return fmt.Sprintf("dsa%d", k.Bits)
	case k.Algo == EdDSA && k.err == nil, k.Algo == Ed25519:
		return "ed25519"
	}
	return "?"
}

// material reads the numbers of k from b.
func (k *Key) material(b *buffer) {
	switch k.Algo {
	case RSA, RSASignOnly, RSAEncryptOnly:
		n, e := new(big.Int).SetBytes(b.mpi()), new(big.Int).SetBytes(b.mpi())
		k.Bits = n.BitLen()
		if k.Bits > maxRSA || e.BitLen() > 31 {
			k.err = ErrKey
			return
		}
		k.public = &rsa.PublicKey{N: n, E: int(e.Int64())}
	case DSA:
		var v [4]*big.Int
		for i := range v {
			v[i] = new(big.Int).SetBytes(b.mpi())
		}
		p, q, g, y := v[0], v[1], v[2], v[3]
		k.Bits = p.BitLen()
		one := big.NewInt(1)
		if k.Bits > maxDSA || q.BitLen() > maxDSAQ || q.BitLen()%8 != 0 || q.Sign() == 0 ||
			g.Cmp(one) <= 0 || g.Cmp(p) >= 0 || y.Cmp(one) <= 0 || y.Cmp(p) >= 0 {
			k.err = ErrKey
			return
		}
		k.public = &dsa.PublicKey{Parameters: dsa.Parameters{P: p, Q: q, G: g}, Y: y}
	case ECDSA:
		oid, point := b.short(), b.mpi()
		if b.bad {
			return
		}
		k.err = ErrCurve
		for i := range curves {
			if bytes.Equal(oid, curves[i].oid) {
				k.curve = &curves[i]
				pub, err := ecdsa.ParseUncompressedPublicKey(k.curve.curve, point)
				if err != nil {
					k.err = ErrKey
					return
				}
				k.public, k.err = pub, nil
			}
		}
	case EdDSA:
		oid, point := b.short(), b.mpi()
		if !bytes.Equal(oid, oidEd25519) {
			k.err = ErrCurve
			return
		}
		if len(point) != ed25519.PublicKeySize+1 || point[0] != 0x40 {
			k.err = ErrKey
			return
		}
		k.public = ed25519.PublicKey(point[1:])
	case Ed25519:
		k.public = ed25519.PublicKey(b.take(ed25519.PublicKeySize))
	case 16, 20:
		// A key of Elgamal and one of ECDH only encrypt. Their numbers must
		// still be whole.
		for range 3 {
			b.mpi()
		}
		k.err = ErrAlgorithm
		return
	case 18:
		b.short()
		b.mpi()
		b.short()
		k.err = ErrAlgorithm
		return
	default:
		k.err = ErrAlgorithm
		return
	}
	if len(b.b) != 0 {
		k.public, k.err = nil, ErrKey
	}
}

// ripemd160Prefix comes before a hash of RIPEMD-160 in a signature of RSA
// (RFC 4880, section 5.2.2). The package crypto/rsa has another one.
var ripemd160Prefix = []byte{
	0x30, 0x21, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x24, 0x03, 0x02, 0x01, 0x05, 0x00, 0x04, 0x14,
}

// Verify checks that k made the signature s on data with the hash sum. Only
// the result nil says that it did.
func (k *Key) Verify(s *Signature, sum []byte) error {
	if k.err != nil {
		return k.err
	}
	// The algorithms 1 and 3 are both RSA. The others must be the same.
	if s.KeyAlgo != k.Algo && (s.KeyAlgo != RSA && s.KeyAlgo != RSASignOnly || k.Algo != RSA && k.Algo != RSASignOnly) {
		return ErrAlgorithm
	}
	if s.Broken {
		return ErrBad
	}
	var ok bool
	switch pub := k.public.(type) {
	case *rsa.PublicKey:
		if k.Algo == RSAEncryptOnly {
			return ErrAlgorithm
		}
		var id crypto.Hash
		for _, h := range hashes {
			if h.id == s.HashAlgo {
				id = h.hash
			}
		}
		if id == 0 || id.Size() != len(sum) || len(s.numbers[0]) > pub.Size() {
			return ErrBad
		}
		if id == crypto.RIPEMD160 {
			id, sum = 0, append(ripemd160Prefix[:len(ripemd160Prefix):len(ripemd160Prefix)], sum...)
		}
		sig := make([]byte, pub.Size())
		copy(sig[len(sig)-len(s.numbers[0]):], s.numbers[0])
		ok = rsa.VerifyPKCS1v15(pub, id, sum, sig) == nil
	case *dsa.PublicKey:
		size := pub.Q.BitLen() / 8
		if len(sum) < size {
			return ShortHashError(8 * size)
		}
		r, t := s.pair()
		ok = dsa.Verify(pub, sum[:size], r, t)
	case *ecdsa.PublicKey:
		if len(sum)*8 < k.curve.bits {
			return ShortHashError(k.curve.bits)
		}
		r, t := s.pair()
		ok = ecdsa.Verify(pub, sum, r, t)
	case ed25519.PublicKey:
		sig := make([]byte, ed25519.SignatureSize)
		if k.Algo == Ed25519 {
			copy(sig, s.numbers[0])
		} else {
			r, t := s.numbers[0], s.numbers[1]
			if len(r) > 32 || len(t) > 32 {
				return ErrBad
			}
			copy(sig[32-len(r):], r)
			copy(sig[64-len(t):], t)
		}
		ok = ed25519.Verify(pub, sum, sig)
	}
	if !ok {
		return ErrBad
	}
	return nil
}

// pair returns the two numbers of a signature of DSA or ECDSA.
func (s *Signature) pair() (*big.Int, *big.Int) {
	return new(big.Int).SetBytes(s.numbers[0]), new(big.Int).SetBytes(s.numbers[1])
}
