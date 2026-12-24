//go:build tinygo

package sshconf

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"

	"golang.org/x/crypto/ssh"
)

// This file reads a private key in a build by TinyGo. ssh.ParsePrivateKey
// and crypto/x509 can make a key of ML-DSA, and so they link its signature.
// LLVM needs minutes for that one function, because TinyGo passes the
// arrays of ML-DSA by value. So this build reads only the form of OpenSSH,
// without a passphrase, with the keys Ed25519, ECDSA and RSA.

// keyMagic starts the form of OpenSSH.
const keyMagic = "openssh-key-v1\x00"

// ParsePrivate returns the signer of the private key data. A key that a
// passphrase protects gives a *ssh.PassphraseMissingError, and passphrase is
// never asked. With passphrase set, such a key gives ErrKeyForm.
func ParsePrivate(data []byte, passphrase func() ([]byte, error)) (ssh.Signer, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("no key found")
	}
	raw, ok := bytes.CutPrefix(block.Bytes, []byte(keyMagic))
	if !ok || block.Type != "OPENSSH PRIVATE KEY" {
		return nil, ErrKeyForm
	}
	var w struct {
		Cipher, KDF, Options string
		Keys                 uint32
		Public, Private      []byte
		Rest                 []byte `ssh:"rest"`
	}
	if err := ssh.Unmarshal(raw, &w); err != nil {
		return nil, err
	}
	if w.Keys != 1 {
		return nil, ErrKeyForm
	}
	pub, err := ssh.ParsePublicKey(w.Public)
	if err != nil {
		return nil, err
	}
	if w.Cipher != "none" || w.KDF != "none" {
		if passphrase != nil {
			return nil, ErrKeyForm
		}
		return nil, &ssh.PassphraseMissingError{PublicKey: pub}
	}
	var head struct {
		Check1, Check2 uint32
		Type           string
		Rest           []byte `ssh:"rest"`
	}
	if err := ssh.Unmarshal(w.Private, &head); err != nil {
		return nil, err
	}
	if head.Check1 != head.Check2 {
		return nil, errors.New("the key is damaged")
	}
	s, err := parseKeyBody(head.Type, head.Rest)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(s.PublicKey().Marshal(), w.Public) {
		return nil, errors.New("the public key does not match the private key")
	}
	return s, nil
}

// parseKeyBody reads the fields of a key of the type name.
func parseKeyBody(name string, body []byte) (ssh.Signer, error) {
	switch name {
	case ssh.KeyAlgoED25519:
		var k struct {
			Public, Private []byte
			Comment         string
			Pad             []byte `ssh:"rest"`
		}
		if err := ssh.Unmarshal(body, &k); err != nil {
			return nil, err
		}
		if len(k.Private) != ed25519.PrivateKeySize {
			return nil, errors.New("the length of the key is wrong")
		}
		priv := ed25519.NewKeyFromSeed(k.Private[:ed25519.SeedSize])
		if !bytes.Equal(priv, k.Private) {
			return nil, errors.New("the public key does not match the private key")
		}
		return ssh.NewSignerFromSigner(priv)
	case ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		var k struct {
			Curve   string
			Public  []byte
			D       *big.Int
			Comment string
			Pad     []byte `ssh:"rest"`
		}
		if err := ssh.Unmarshal(body, &k); err != nil {
			return nil, err
		}
		curve := elliptic.P256()
		switch name {
		case ssh.KeyAlgoECDSA384:
			curve = elliptic.P384()
		case ssh.KeyAlgoECDSA521:
			curve = elliptic.P521()
		}
		size := (curve.Params().N.BitLen() + 7) / 8
		if k.D.Sign() <= 0 || (k.D.BitLen()+7)/8 > size {
			return nil, errors.New("the number of the key is out of range")
		}
		priv, err := ecdsa.ParseRawPrivateKey(curve, k.D.FillBytes(make([]byte, size)))
		if err != nil {
			return nil, err
		}
		return ssh.NewSignerFromSigner(priv)
	case ssh.KeyAlgoRSA:
		var k struct {
			N, E, D, Inverse, P, Q *big.Int
			Comment                string
			Pad                    []byte `ssh:"rest"`
		}
		if err := ssh.Unmarshal(body, &k); err != nil {
			return nil, err
		}
		if !k.E.IsInt64() || k.E.Int64() <= 0 || k.E.Int64() > 1<<31-1 {
			return nil, errors.New("the exponent of the key is out of range")
		}
		priv := &rsa.PrivateKey{
			PublicKey: rsa.PublicKey{N: k.N, E: int(k.E.Int64())}, D: k.D, Primes: []*big.Int{k.P, k.Q},
		}
		if err := priv.Validate(); err != nil {
			return nil, err
		}
		priv.Precompute()
		return ssh.NewSignerFromSigner(priv)
	}
	return nil, fmt.Errorf("%s: %w", name, ErrKeyForm)
}
