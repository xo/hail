package sshkey

import (
	"crypto/ecdsa"
	"crypto/rand"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
)

// explicitParameters returns the numbers of the curve of k.
func explicitParameters(k *ecdsa.PrivateKey) ecParameters {
	c := k.Curve.Params()
	size := (c.BitSize + 7) / 8
	var p ecParameters
	p.Version, p.Order, p.Cofactor = 1, c.N, 1
	p.Field.Type, p.Field.Prime = oidPrimeField, c.P
	p.Curve.A = new(big.Int).Sub(c.P, big.NewInt(3)).Bytes()
	// LibreSSL leaves out the zeros at the start of a number.
	p.Curve.B = c.B.Bytes()
	p.Curve.Seed = asn1.BitString{Bytes: make([]byte, 20), BitLength: 160}
	p.Base = append([]byte{4}, c.Gx.FillBytes(make([]byte, size))...)
	p.Base = append(p.Base, c.Gy.FillBytes(make([]byte, size))...)
	return p
}

// TestExplicitCurve reads ECDSA keys that describe their curve with numbers,
// as the ssh-keygen of macOS writes them, and refuses a curve that is not
// one of SSH.
func TestExplicitCurve(t *testing.T) {
	for _, bits := range []int{256, 384, 521} {
		key, err := ecdsa.GenerateKey(CurveOf(bits), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		other, err := ecdsa.GenerateKey(CurveOf(bits), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		pub, err := key.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		otherPub, err := other.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			name   string
			change func(p *ecParameters)
			pub    []byte
			want   error
		}{
			{"the curve", func(*ecParameters) {}, pub, nil},
			{"no public key", func(*ecParameters) {}, nil, nil},
			{"no seed and no cofactor", func(p *ecParameters) { p.Curve.Seed, p.Cofactor = asn1.BitString{}, 0 }, pub, nil},
			{"another public key", func(*ecParameters) {}, otherPub, ErrFormat},
			{"another prime", func(p *ecParameters) { p.Field.Prime = new(big.Int).Sub(p.Field.Prime, big.NewInt(2)) }, pub, ErrFormat},
			{"another a", func(p *ecParameters) { p.Curve.A = []byte{1} }, pub, ErrFormat},
			{"another b", func(p *ecParameters) { p.Curve.B = []byte{1} }, pub, ErrFormat},
			{"another base point", func(p *ecParameters) { p.Base = otherPub }, pub, ErrFormat},
			{"another order", func(p *ecParameters) { p.Order = big.NewInt(7) }, pub, ErrFormat},
			{"another cofactor", func(p *ecParameters) { p.Cofactor = 4 }, pub, ErrFormat},
			{"a small prime", func(p *ecParameters) { p.Field.Prime = big.NewInt(23) }, pub, ErrFormat},
		} {
			p := explicitParameters(key)
			test.change(&p)
			sec1 := ecKey{Version: 1, Scalar: key.D.Bytes(), Parameters: p, Public: asn1.BitString{Bytes: test.pub, BitLength: 8 * len(test.pub)}}
			inner, err := asn1.Marshal(struct {
				Version int
				Scalar  []byte
				Public  asn1.BitString `asn1:"optional,explicit,tag:1"`
			}{1, sec1.Scalar, sec1.Public})
			if err != nil {
				t.Fatal(err)
			}
			pkcs8 := ecPKCS8{Key: inner}
			pkcs8.Algorithm.Type, pkcs8.Algorithm.Parameters = oidECPublicKey, p
			for name, v := range map[string]any{"EC PRIVATE KEY": sec1, "PRIVATE KEY": pkcs8} {
				der, err := asn1.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				got, err := readPEM(pem.EncodeToMemory(&pem.Block{Type: name, Bytes: der}), nil)
				if !errors.Is(err, test.want) {
					t.Errorf("%d bits, %s, %s: error %v, want %v", bits, name, test.name, err, test.want)
				}
				if err == nil && !key.PublicKey.Equal(got.Public()) {
					t.Errorf("%d bits, %s, %s: another key came back", bits, name, test.name)
				}
			}
		}
	}
}
