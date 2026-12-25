package sshkey

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"slices"

	"golang.org/x/crypto/ssh"
)

// The lines around a private key in the format of OpenSSH, and the magic
// text at its start.
const (
	markBegin = "-----BEGIN OPENSSH PRIVATE KEY-----\n"
	markEnd   = "-----END OPENSSH PRIVATE KEY-----\n"
	authMagic = "openssh-key-v1\x00"
)

// The defaults of a private key with a passphrase in the format of OpenSSH.
const (
	DefaultCipher = "aes256-ctr"
	DefaultRounds = 32
	saltSize      = 16
)

// mode is a mode of AES.
type mode int

const (
	modeNone mode = iota
	modeCTR
	modeCBC
	modeGCM
)

// keyCipher is a cipher of a private key in the format of OpenSSH.
type keyCipher struct {
	name                string
	block, key, iv, tag int
	mode                mode
}

// keyCiphers holds the ciphers of cipher.c of OpenSSH, without 3des-cbc and
// chacha20-poly1305@openssh.com.
var keyCiphers = []keyCipher{
	{name: "none", block: 8},
	{name: "aes128-ctr", block: 16, key: 16, iv: 16, mode: modeCTR},
	{name: "aes192-ctr", block: 16, key: 24, iv: 16, mode: modeCTR},
	{name: "aes256-ctr", block: 16, key: 32, iv: 16, mode: modeCTR},
	{name: "aes128-cbc", block: 16, key: 16, iv: 16, mode: modeCBC},
	{name: "aes192-cbc", block: 16, key: 24, iv: 16, mode: modeCBC},
	{name: "aes256-cbc", block: 16, key: 32, iv: 16, mode: modeCBC},
	{name: "aes128-gcm@openssh.com", block: 16, key: 16, iv: 12, tag: 16, mode: modeGCM},
	{name: "aes256-gcm@openssh.com", block: 16, key: 32, iv: 12, tag: 16, mode: modeGCM},
}

// findCipher returns the cipher with the name name.
func findCipher(name string) (keyCipher, bool) {
	i := slices.IndexFunc(keyCiphers, func(c keyCipher) bool { return c.name == name })
	if i < 0 {
		return keyCipher{}, false
	}
	return keyCiphers[i], true
}

// HasCipher reports whether the package can write a private key with the
// cipher name, as ssh-keygen -Z takes it.
func HasCipher(name string) bool {
	_, ok := findCipher(name)
	return ok
}

// crypt encrypts or decrypts data with the key material km, which holds
// the key and then the IV.
func (c keyCipher) crypt(km, data []byte, encrypt bool) ([]byte, error) {
	if c.mode == modeNone {
		return bytes.Clone(data), nil
	}
	b, err := aes.NewCipher(km[:c.key])
	if err != nil {
		return nil, ErrFormat
	}
	iv := km[c.key : c.key+c.iv]
	out := make([]byte, len(data))
	switch c.mode {
	case modeCTR:
		cipher.NewCTR(b, iv).XORKeyStream(out, data)
	case modeCBC:
		if encrypt {
			cipher.NewCBCEncrypter(b, iv).CryptBlocks(out, data)
		} else {
			cipher.NewCBCDecrypter(b, iv).CryptBlocks(out, data)
		}
	case modeGCM:
		g, err := cipher.NewGCM(b)
		if err != nil {
			return nil, ErrFormat
		}
		if encrypt {
			return g.Seal(nil, iv, data, nil), nil
		}
		if out, err = g.Open(nil, iv, data, nil); err != nil {
			return nil, ErrPassphrase
		}
	}
	return out, nil
}

// IsPrivate reports whether data starts as a file with a private key.
func IsPrivate(data []byte) bool {
	line, _, _ := bytes.Cut(data, []byte("\n"))
	return bytes.Contains(line, []byte("PRIVATE KEY"))
}

// ParsePrivate reads the private key in the file data with the passphrase
// pass, which is empty for a key without one. It reads the format of
// OpenSSH and the PEM files of OpenSSL: PKCS #1, SEC 1 and PKCS #8. It
// returns ErrPassphrase when the key has a passphrase and pass is not the
// right one.
func ParsePrivate(data, pass []byte) (*Private, error) {
	if len(data) > MaxFile {
		return nil, ErrFormat
	}
	if bytes.HasPrefix(data, []byte(markBegin)) || bytes.HasPrefix(data, []byte(markBegin[:len(markBegin)-1]+"\r\n")) {
		return parseOpenSSH(data, pass)
	}
	return parsePEM(data, pass)
}

// envelope is the part of a private key in the format of OpenSSH that is
// not encrypted, and the part that is.
type envelope struct {
	cipher, kdf string
	kdfOptions  []byte
	public      ssh.PublicKey
	size        int
	data        []byte
}

// openEnvelope reads the envelope of the private key in the file data.
func openEnvelope(data []byte) (*envelope, error) {
	_, body, ok := bytes.Cut(data, []byte("\n"))
	if !ok || !bytes.HasPrefix(data, []byte(markBegin[:len(markBegin)-1])) {
		return nil, ErrFormat
	}
	end := bytes.Index(body, []byte("\n"+markEnd[:len(markEnd)-1]))
	if end < 0 {
		return nil, ErrFormat
	}
	raw, err := base64.StdEncoding.DecodeString(string(body[:end]))
	if err != nil || !bytes.HasPrefix(raw, []byte(authMagic)) {
		return nil, ErrFormat
	}
	r := NewReader(raw[len(authMagic):])
	e := &envelope{cipher: r.String(), kdf: r.String(), kdfOptions: r.Bytes()}
	if n := r.Uint32(); r.Err() != nil || n != 1 {
		return nil, ErrFormat
	}
	blob, size := r.Bytes(), r.Uint32()
	if r.Err() != nil || uint64(size) > uint64(len(r.Rest())) {
		return nil, ErrFormat
	}
	if e.public, err = ParseBlob(blob); err != nil {
		return nil, err
	}
	e.size, e.data = int(size), r.Rest()
	return e, nil
}

// ParsePublicOf returns the public key of the private key in the file
// data, which the format of OpenSSH holds outside the encrypted part. It
// needs no passphrase.
func ParsePublicOf(data []byte) (ssh.PublicKey, error) {
	e, err := openEnvelope(data)
	if err != nil {
		return nil, err
	}
	return e.public, nil
}

// parseOpenSSH reads a private key in the format of OpenSSH.
func parseOpenSSH(data, pass []byte) (*Private, error) {
	e, err := openEnvelope(data)
	if err != nil {
		return nil, err
	}
	c, ok := findCipher(e.cipher)
	switch {
	case !ok, e.kdf != "none" && e.kdf != "bcrypt":
		return nil, ErrCipher
	case e.kdf == "none" && c.mode != modeNone:
		return nil, ErrFormat
	case len(pass) == 0 && e.kdf != "none":
		return nil, ErrPassphrase
	case e.size < c.block || e.size%c.block != 0 || len(e.data) != e.size+c.tag:
		return nil, ErrFormat
	}
	var km []byte
	if e.kdf == "bcrypt" {
		r := NewReader(e.kdfOptions)
		salt, rounds := r.Bytes(), r.Uint32()
		if r.Err() != nil || rounds > MaxRounds || c.mode == modeNone {
			return nil, ErrFormat
		}
		if km, err = bcryptPBKDF(pass, salt, int(rounds), c.key+c.iv); err != nil {
			return nil, err
		}
		defer clear(km)
	}
	plain, err := c.crypt(km, e.data, false)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	r := NewReader(plain)
	if a, b := r.Uint32(), r.Uint32(); r.Err() != nil || a != b {
		return nil, ErrPassphrase
	}
	key, _, err := r.ReadPrivate()
	if err != nil {
		return nil, err
	}
	comment := r.String()
	if r.Err() != nil {
		return nil, ErrFormat
	}
	for i, b := range r.Rest() {
		if b != byte(i+1) {
			return nil, ErrFormat
		}
	}
	p := &Private{Key: key, Comment: comment, HasComment: true}
	if !EqualPublic(p.Public(), e.public) {
		return nil, ErrFormat
	}
	return p, nil
}

// parsePEM reads a private key in a PEM file of OpenSSL.
func parsePEM(data, pass []byte) (*Private, error) {
	key, err := readPEM(data, pass)
	if err != nil {
		return nil, err
	}
	p := &Private{Key: key}
	pub := p.Public()
	if pub == nil {
		return nil, ErrFormat
	}
	if err := check(pub); err != nil {
		return nil, err
	}
	return p, nil
}

// readPEM returns the key in a PEM file of OpenSSL.
func readPEM(data, pass []byte) (crypto.Signer, error) {
	// OpenSSL gives an error of the format for a wrong passphrase, so each
	// error is ErrPassphrase when there is a passphrase.
	bad := ErrFormat
	if len(pass) > 0 {
		bad = ErrPassphrase
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, bad
	}
	var raw any
	var err error
	der := block.Bytes
	switch {
	case block.Type == "ENCRYPTED PRIVATE KEY":
		if len(pass) == 0 {
			return nil, ErrPassphrase
		}
		if der, err = decryptPKCS8(block.Bytes, pass); err != nil {
			return nil, err
		}
		defer clear(der)
		raw, err = x509.ParsePKCS8PrivateKey(der)
	case bytes.Contains([]byte(block.Headers["Proc-Type"]), []byte("ENCRYPTED")):
		if len(pass) == 0 {
			return nil, ErrPassphrase
		}
		if raw, err = ssh.ParseRawPrivateKeyWithPassphrase(data, pass); err != nil {
			// The function is deprecated because the format is weak, and
			// ssh-keygen -m PEM writes the format.
			if der, err = x509.DecryptPEMBlock(block, pass); err != nil { //nolint:staticcheck
				return nil, bad
			}
			defer clear(der)
			err = ErrFormat
		}
	case block.Type == "OPENSSH PRIVATE KEY":
		return nil, bad
	default:
		raw, err = ssh.ParseRawPrivateKey(data)
	}
	if err != nil {
		if raw, err = parseExplicitEC(der); err != nil {
			return nil, bad
		}
	}
	switch k := raw.(type) {
	case *rsa.PrivateKey:
		if len(k.Primes) != 2 {
			return nil, ErrFormat
		}
		return newRSA(k.N, bigInt(k.E), k.D, k.Primes[0], k.Primes[1])
	case *ecdsa.PrivateKey:
		return k, nil
	case ed25519.PrivateKey:
		return k, nil
	}
	return nil, ErrFormat
}

// Format is the format of the file of a private key.
type Format int

// The formats of a private key, as ssh-keygen -m names them.
const (
	// FormatOpenSSH is the format of OpenSSH.
	FormatOpenSSH Format = iota
	// FormatPEM is PKCS #1 for RSA and SEC 1 for ECDSA.
	FormatPEM
	// FormatPKCS8 is PKCS #8.
	FormatPKCS8
)

// MarshalOptions holds how MarshalPrivate writes a private key.
type MarshalOptions struct {
	// Format is the format. A key of a kind that only the format of
	// OpenSSH holds has that format always.
	Format Format
	// Passphrase encrypts the key. If it is empty, the key is not
	// encrypted.
	Passphrase []byte
	// Cipher is the cipher in the format of OpenSSH, or "" for
	// DefaultCipher.
	Cipher string
	// Rounds is the number of rounds of bcrypt_pbkdf in the format of
	// OpenSSH, or 0 for DefaultRounds.
	Rounds int
}

// MarshalPrivate returns the content of a file with the private key p.
func MarshalPrivate(p *Private, o MarshalOptions) ([]byte, error) {
	if _, ok := p.Key.(*ssh.CompositePrivateKey); ok {
		o.Format = FormatOpenSSH
	}
	if o.Format != FormatOpenSSH {
		return marshalPEM(p.Key, o)
	}
	name, kdf, rounds := o.Cipher, "bcrypt", o.Rounds
	if name == "" {
		name = DefaultCipher
	}
	if rounds == 0 {
		rounds = DefaultRounds
	}
	if len(o.Passphrase) == 0 {
		name, kdf = "none", "none"
	}
	c, ok := findCipher(name)
	if !ok || rounds > MaxRounds || kdf != "none" && c.mode == modeNone {
		return nil, ErrArgument
	}
	var options, km []byte
	if kdf == "bcrypt" {
		salt := make([]byte, saltSize)
		if _, err := rand.Read(salt); err != nil {
			return nil, fmt.Errorf("reading random bytes: %w", err)
		}
		var err error
		if km, err = bcryptPBKDF(o.Passphrase, salt, rounds, c.key+c.iv); err != nil {
			return nil, err
		}
		defer clear(km)
		options = binary.BigEndian.AppendUint32(AppendString(nil, salt), uint32(rounds))
	}
	pub := p.Public()
	if pub == nil {
		return nil, ErrUnknownType
	}
	var checkBytes [4]byte
	if _, err := rand.Read(checkBytes[:]); err != nil {
		return nil, fmt.Errorf("reading random bytes: %w", err)
	}
	plain := append(checkBytes[:], checkBytes[:]...)
	plain, err := appendPrivate(plain, p.Key)
	if err != nil {
		return nil, err
	}
	plain = AppendString(plain, p.Comment)
	for i := byte(1); len(plain)%c.block != 0; i++ {
		plain = append(plain, i)
	}
	defer clear(plain)
	enc, err := c.crypt(km, plain, true)
	if err != nil {
		return nil, err
	}
	b := []byte(authMagic)
	b = AppendString(b, name)
	b = AppendString(b, kdf)
	b = AppendString(b, options)
	b = binary.BigEndian.AppendUint32(b, 1)
	b = AppendString(b, pub.Marshal())
	b = binary.BigEndian.AppendUint32(b, uint32(len(plain)))
	b = append(b, enc...)
	out := []byte(markBegin)
	out = append(out, Wrap64(b)...)
	return append(out, markEnd...), nil
}

// Wrap64 returns b in base64 in lines of 70 characters, as OpenSSH writes
// it. Each line ends with a newline.
func Wrap64(b []byte) string {
	const width = 70
	s := base64.StdEncoding.EncodeToString(b)
	var out bytes.Buffer
	for len(s) > width {
		out.WriteString(s[:width] + "\n")
		s = s[width:]
	}
	if s != "" {
		out.WriteString(s + "\n")
	}
	return out.String()
}
