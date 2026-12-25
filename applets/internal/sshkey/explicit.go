package sshkey

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/asn1"
	"math/big"
)

var (
	oidECPublicKey = asn1.ObjectIdentifier{1, 2, 840, 10045, 2, 1}
	oidPrimeField  = asn1.ObjectIdentifier{1, 2, 840, 10045, 1, 1}
)

// ecParameters is ECParameters of SEC 1: a curve that a key describes with
// its numbers, and not with its name.
type ecParameters struct {
	Version int
	Field   struct {
		Type  asn1.ObjectIdentifier
		Prime *big.Int
	}
	Curve struct {
		A, B []byte
		Seed asn1.BitString `asn1:"optional"`
	}
	Base     []byte
	Order    *big.Int
	Cofactor int `asn1:"optional"`
}

// ecKey is ECPrivateKey of SEC 1. In PKCS #8, the parameters are outside it.
type ecKey struct {
	Version    int
	Scalar     []byte
	Parameters ecParameters   `asn1:"optional,explicit,tag:0"`
	Public     asn1.BitString `asn1:"optional,explicit,tag:1"`
}

// ecPKCS8 is PrivateKeyInfo of PKCS #8, for an ECDSA key.
type ecPKCS8 struct {
	Version   int
	Algorithm struct {
		Type       asn1.ObjectIdentifier
		Parameters ecParameters
	}
	Key []byte
}

// parseExplicitEC reads an ECDSA key that describes its curve with numbers.
// The ssh-keygen of macOS, which uses LibreSSL, writes such keys as PEM and
// as PKCS #8, and crypto/x509 does not read them. It returns ErrFormat for
// any other data.
func parseExplicitEC(der []byte) (*ecdsa.PrivateKey, error) {
	var k ecKey
	defer func() { clear(k.Scalar) }()
	if _, err := asn1.Unmarshal(der, &k); err != nil {
		var p ecPKCS8
		if _, err := asn1.Unmarshal(der, &p); err != nil || !p.Algorithm.Type.Equal(oidECPublicKey) {
			return nil, ErrFormat
		}
		if _, err := asn1.Unmarshal(p.Key, &k); err != nil {
			return nil, ErrFormat
		}
		k.Parameters = p.Algorithm.Parameters
	}
	curve := k.Parameters.curve()
	if curve == nil {
		return nil, ErrFormat
	}
	size := (curve.Params().BitSize + 7) / 8
	scalar := bytes.TrimLeft(k.Scalar, "\x00")
	if len(scalar) > size {
		return nil, ErrFormat
	}
	b := make([]byte, size)
	defer clear(b)
	copy(b[size-len(scalar):], scalar)
	key, err := ecdsa.ParseRawPrivateKey(curve, b)
	if err != nil {
		return nil, ErrFormat
	}
	if len(k.Public.Bytes) > 0 {
		pub, err := ecdsa.ParseUncompressedPublicKey(curve, k.Public.Bytes)
		if err != nil || !key.PublicKey.Equal(pub) {
			return nil, ErrFormat
		}
	}
	return key, nil
}

// curve returns the curve of SSH whose numbers are all those of p, or nil.
// A curve that differs in one number, such as the base point, is another
// curve, and its keys can be forged.
func (p *ecParameters) curve() elliptic.Curve {
	if p.Field.Prime == nil || p.Order == nil || !p.Field.Type.Equal(oidPrimeField) {
		return nil
	}
	curve := CurveOf(p.Field.Prime.BitLen())
	if curve == nil {
		return nil
	}
	c := curve.Params()
	size := (c.BitSize + 7) / 8
	base := append([]byte{4}, c.Gx.FillBytes(make([]byte, size))...)
	base = append(base, c.Gy.FillBytes(make([]byte, size))...)
	// Each curve of SSH has a = p - 3 and the cofactor 1.
	a := new(big.Int).Sub(c.P, big.NewInt(3))
	if p.Field.Prime.Cmp(c.P) != 0 || p.Order.Cmp(c.N) != 0 || p.Cofactor > 1 || p.Cofactor < 0 ||
		new(big.Int).SetBytes(p.Curve.A).Cmp(a) != 0 || new(big.Int).SetBytes(p.Curve.B).Cmp(c.B) != 0 ||
		!bytes.Equal(p.Base, base) {
		return nil
	}
	return curve
}
