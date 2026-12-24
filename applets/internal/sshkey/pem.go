package sshkey

import (
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"hash"
	"math/big"
	"strings"
)

// minPEMPass is the shortest passphrase that OpenSSL takes for a PEM file.
const minPEMPass = 5

// maxIterations is the largest number of iterations of PBKDF2 that the
// package reads from a file.
const maxIterations = 10_000_000

// pkcs8Iterations is the number of iterations of PBKDF2 that OpenSSL uses.
const pkcs8Iterations = 2048

// bigInt returns n as a big.Int.
func bigInt(n int) *big.Int { return big.NewInt(int64(n)) }

// marshalPEM returns the private key key in a PEM file, as OpenSSL writes
// it.
func marshalPEM(key crypto.Signer, o MarshalOptions) ([]byte, error) {
	if n := len(o.Passphrase); n > 0 && n < minPEMPass {
		return nil, ErrShort
	}
	if o.Format == FormatPKCS8 {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, ErrLibcrypto
		}
		defer clear(der)
		if len(o.Passphrase) == 0 {
			return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
		}
		enc, err := encryptPKCS8(der, o.Passphrase)
		if err != nil {
			return nil, err
		}
		return pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: enc}), nil
	}
	b := &pem.Block{}
	switch k := key.(type) {
	case *rsa.PrivateKey:
		b.Type, b.Bytes = "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(k)
	case *ecdsa.PrivateKey:
		der, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			return nil, ErrLibcrypto
		}
		b.Type, b.Bytes = "EC PRIVATE KEY", der
	default:
		return nil, ErrFormat
	}
	defer clear(b.Bytes)
	if len(o.Passphrase) > 0 {
		if err := encryptPEM(b, o.Passphrase); err != nil {
			return nil, err
		}
	}
	return pem.EncodeToMemory(b), nil
}

// encryptPEM encrypts the block b as the old PEM files of OpenSSL are
// encrypted, with AES-128-CBC and a key from one round of MD5. The format
// is weak. ssh-keygen -m PEM writes it, and the format of OpenSSH, which is
// the default, is strong.
func encryptPEM(b *pem.Block, pass []byte) error {
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return fmt.Errorf("reading random bytes: %w", err)
	}
	h := md5.New()
	h.Write(pass)
	h.Write(iv[:8])
	c, err := aes.NewCipher(h.Sum(nil))
	if err != nil {
		return ErrLibcrypto
	}
	plain := pad(b.Bytes)
	defer clear(plain)
	enc := make([]byte, len(plain))
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(enc, plain)
	clear(b.Bytes)
	b.Bytes = enc
	b.Headers = map[string]string{
		"Proc-Type": "4,ENCRYPTED",
		"DEK-Info":  "AES-128-CBC," + strings.ToUpper(hex.EncodeToString(iv)),
	}
	return nil
}

// pad returns a copy of b with the padding of PKCS #7.
func pad(b []byte) []byte {
	n := aes.BlockSize - len(b)%aes.BlockSize
	out := make([]byte, len(b)+n)
	for i := copy(out, b); i < len(out); i++ {
		out[i] = byte(n)
	}
	return out
}

// The object identifiers of an encrypted PKCS #8 file.
var (
	oidPBES2  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}
	oidSHA1   = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 7}
	oidSHA256 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}
	oidSHA384 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 10}
	oidSHA512 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 11}
	oidAES128 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}
	oidAES192 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 22}
	oidAES256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
)

// encryptedKey is EncryptedPrivateKeyInfo of RFC 5208.
type encryptedKey struct {
	Algorithm pkix.AlgorithmIdentifier
	Data      []byte
}

// pbes2Params is PBES2-params of RFC 8018.
type pbes2Params struct {
	KDF, Cipher pkix.AlgorithmIdentifier
}

// pbkdf2Params is PBKDF2-params of RFC 8018, with the salt in the file.
type pbkdf2Params struct {
	Salt       []byte
	Iterations int
	KeyLength  int                      `asn1:"optional"`
	PRF        pkix.AlgorithmIdentifier `asn1:"optional"`
}

// decryptPKCS8 returns the PKCS #8 key in der, which is encrypted with the
// passphrase pass, with PBES2, PBKDF2 and AES in the mode CBC.
func decryptPKCS8(der, pass []byte) ([]byte, error) {
	var e encryptedKey
	var p pbes2Params
	var k pbkdf2Params
	var iv []byte
	if rest, err := asn1.Unmarshal(der, &e); err != nil || len(rest) > 0 || !e.Algorithm.Algorithm.Equal(oidPBES2) {
		return nil, ErrPassphrase
	}
	if _, err := asn1.Unmarshal(e.Algorithm.Parameters.FullBytes, &p); err != nil || !p.KDF.Algorithm.Equal(oidPBKDF2) {
		return nil, ErrPassphrase
	}
	if _, err := asn1.Unmarshal(p.KDF.Parameters.FullBytes, &k); err != nil || k.Iterations < 1 || k.Iterations > maxIterations {
		return nil, ErrPassphrase
	}
	if _, err := asn1.Unmarshal(p.Cipher.Parameters.FullBytes, &iv); err != nil || len(iv) != aes.BlockSize {
		return nil, ErrPassphrase
	}
	size := 0
	switch {
	case p.Cipher.Algorithm.Equal(oidAES128):
		size = 16
	case p.Cipher.Algorithm.Equal(oidAES192):
		size = 24
	case p.Cipher.Algorithm.Equal(oidAES256):
		size = 32
	}
	var h func() hash.Hash
	switch {
	case len(k.PRF.Algorithm) == 0, k.PRF.Algorithm.Equal(oidSHA1):
		h = sha1.New
	case k.PRF.Algorithm.Equal(oidSHA256):
		h = sha256.New
	case k.PRF.Algorithm.Equal(oidSHA384):
		h = sha512.New384
	case k.PRF.Algorithm.Equal(oidSHA512):
		h = sha512.New
	}
	if size == 0 || h == nil || len(e.Data) == 0 || len(e.Data)%aes.BlockSize != 0 {
		return nil, ErrPassphrase
	}
	c, err := pkcs8Cipher(h, pass, k.Salt, k.Iterations, size)
	if err != nil {
		return nil, ErrPassphrase
	}
	out := make([]byte, len(e.Data))
	cipher.NewCBCDecrypter(c, iv).CryptBlocks(out, e.Data)
	n := int(out[len(out)-1])
	if n < 1 || n > aes.BlockSize {
		return nil, ErrPassphrase
	}
	for _, b := range out[len(out)-n:] {
		if int(b) != n {
			return nil, ErrPassphrase
		}
	}
	return out[:len(out)-n], nil
}

// pkcs8Cipher returns the cipher of an encrypted PKCS #8 file.
func pkcs8Cipher(h func() hash.Hash, pass, salt []byte, iterations, size int) (cipher.Block, error) {
	km, err := pbkdf2.Key(h, string(pass), salt, iterations, size)
	if err != nil {
		return nil, fmt.Errorf("deriving the key: %w", err)
	}
	defer clear(km)
	c, err := aes.NewCipher(km)
	if err != nil {
		return nil, fmt.Errorf("making the cipher: %w", err)
	}
	return c, nil
}

// encryptPKCS8 encrypts the PKCS #8 key der with the passphrase pass, with
// the parameters that OpenSSL uses.
func encryptPKCS8(der, pass []byte) ([]byte, error) {
	random := make([]byte, 2*aes.BlockSize)
	if _, err := rand.Read(random); err != nil {
		return nil, fmt.Errorf("reading random bytes: %w", err)
	}
	salt, iv := random[:aes.BlockSize], random[aes.BlockSize:]
	c, err := pkcs8Cipher(sha256.New, pass, salt, pkcs8Iterations, 16)
	if err != nil {
		return nil, err
	}
	plain := pad(der)
	defer clear(plain)
	enc := make([]byte, len(plain))
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(enc, plain)
	null := asn1.RawValue{FullBytes: []byte{5, 0}}
	kdf, err := asn1.Marshal(pbkdf2Params{Salt: salt, Iterations: pkcs8Iterations, PRF: pkix.AlgorithmIdentifier{Algorithm: oidSHA256, Parameters: null}})
	if err != nil {
		return nil, fmt.Errorf("writing the key: %w", err)
	}
	ivs, err := asn1.Marshal(iv)
	if err != nil {
		return nil, fmt.Errorf("writing the key: %w", err)
	}
	params, err := asn1.Marshal(pbes2Params{
		KDF:    pkix.AlgorithmIdentifier{Algorithm: oidPBKDF2, Parameters: asn1.RawValue{FullBytes: kdf}},
		Cipher: pkix.AlgorithmIdentifier{Algorithm: oidAES128, Parameters: asn1.RawValue{FullBytes: ivs}},
	})
	if err != nil {
		return nil, fmt.Errorf("writing the key: %w", err)
	}
	out, err := asn1.Marshal(encryptedKey{Algorithm: pkix.AlgorithmIdentifier{Algorithm: oidPBES2, Parameters: asn1.RawValue{FullBytes: params}}, Data: enc})
	if err != nil {
		return nil, fmt.Errorf("writing the key: %w", err)
	}
	return out, nil
}
