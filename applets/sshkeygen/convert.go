package sshkeygen

import (
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/xo/hail/applets/internal/sshkey"
)

// The lines around a public key in the format of RFC 4716.
const (
	rfcBegin = "---- BEGIN SSH2 PUBLIC KEY ----"
	rfcEnd   = "---- END SSH2 PUBLIC KEY ----"
)

// maxRFCComment is the longest comment that fits in a line of RFC 4716.
const maxRFCComment = 60

// cryptoKey returns the key of crypto in pub, or nil.
func cryptoKey(pub ssh.PublicKey) any {
	if c, ok := sshkey.Plain(pub).(ssh.CryptoPublicKey); ok {
		return c.CryptoPublicKey()
	}
	return nil
}

// exportKey prints the public key of a file in another format.
func (k *keygen) exportKey() error {
	if err := k.input(true); err != nil {
		return err
	}
	pub, _, err := k.loadPublic(k.file)
	if err != nil {
		key, err := k.loadKey(k.file)
		if err != nil {
			return err
		}
		pub = key.Public()
	}
	if k.convert == "RFC4716" {
		comment := fmt.Sprintf("%d-bit %s, converted by %s from OpenSSH", sshkey.Bits(pub), sshkey.TypeName(pub), sshkey.UserHost(k.inv))
		comment = comment[:min(len(comment), maxRFCComment)]
		return k.printf("%s\nComment: \"%s\"\n%s%s\n", rfcBegin, comment, sshkey.Wrap64(pub.Marshal()), rfcEnd)
	}
	key := cryptoKey(pub)
	b := &pem.Block{Type: "PUBLIC KEY"}
	switch p := key.(type) {
	case *rsa.PublicKey:
		if k.convert == "PEM" {
			b.Type, b.Bytes = "RSA PUBLIC KEY", x509.MarshalPKCS1PublicKey(p)
		}
	case *ecdsa.PublicKey:
	default:
		return k.fatalf("do_convert_to_%s: unsupported key type %s", strings.ToLower(k.convert), sshkey.TypeName(pub))
	}
	if b.Bytes == nil {
		if b.Bytes, err = x509.MarshalPKIXPublicKey(key); err != nil {
			return k.fatalf("PEM_write_EC_PUBKEY failed")
		}
	}
	return k.printf("%s", pem.EncodeToMemory(b))
}

// importKey prints a public key in another format as OpenSSH writes it.
func (k *keygen) importKey() error {
	if err := k.input(true); err != nil {
		return err
	}
	f, err := k.inv.Open(k.file)
	if err != nil {
		return k.fatalf("%s: %s: %s", k.inv.ShortName(), k.file, sshkey.ErrorText(err))
	}
	defer func() { _ = f.Close() }()
	data, err := sshkey.ReadAll(f)
	if err != nil {
		return k.fatalf("%s: %s: %s", k.inv.ShortName(), k.file, sshkey.ErrorText(err))
	}
	var pub ssh.PublicKey
	if k.convert == "RFC4716" {
		pub, err = k.parseRFC4716(string(data))
	} else {
		pub, err = k.parsePEM(data)
	}
	if err != nil {
		return err
	}
	return k.printf("%s\n", sshkey.Text(pub))
}

// parseRFC4716 reads a public key in the format of RFC 4716, in the loose
// way of ssh-keygen.
func (k *keygen) parseRFC4716(data string) (ssh.PublicKey, error) {
	const maxLine, maxText = 1023, 8095
	var sb strings.Builder
	escaped := 0
	data = strings.ReplaceAll(strings.ReplaceAll(data, "\r\n", "\n"), "\r", "\n")
	// The last line counts only when it ends with a newline.
	for line := range strings.Lines(data) {
		line, ended := strings.CutSuffix(line, "\n")
		if len(line) > maxLine {
			return nil, k.fatalf("input line too long.")
		}
		if !ended {
			break
		}
		if strings.HasSuffix(line, `\`) {
			escaped++
		}
		if strings.HasPrefix(line, "----") || strings.Contains(line, ": ") {
			if strings.Contains(line, "---- BEGIN SSH2 ENCRYPTED PRIVATE KEY ----") {
				k.inv.Errorf("a private key of ssh.com is not supported by this ssh-keygen")
				return nil, status(1)
			}
			if strings.Contains(line, " END ") {
				break
			}
			continue
		}
		if escaped > 0 {
			escaped--
			continue
		}
		sb.WriteString(line[:min(len(line), maxText-sb.Len())])
	}
	text := sb.String()
	if len(text)%4 == 3 && strings.HasSuffix(text, "===") {
		text = text[:len(text)-3]
	}
	blob, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, k.fatalf("do_convert_from_ssh2: base64 decode: %s", sshkey.ErrFormat)
	}
	pub, err := sshkey.ParseBlob(blob)
	if err != nil {
		return nil, k.fatalf("do_convert_from_ssh2: parse key: %s", sshkey.ErrorText(err))
	}
	return pub, nil
}

// parsePEM reads a public key in the format PEM or PKCS8.
func (k *keygen) parsePEM(data []byte) (ssh.PublicKey, error) {
	typ := map[string]string{"PEM": "RSA PUBLIC KEY", "PKCS8": "PUBLIC KEY"}[k.convert]
	var key any
	for {
		b, rest := pem.Decode(data)
		if b == nil {
			break
		}
		data = rest
		if b.Type != typ {
			continue
		}
		if k.convert == "PEM" {
			if p, err := x509.ParsePKCS1PublicKey(b.Bytes); err == nil {
				key = p
			}
		} else {
			key, _ = x509.ParsePKIXPublicKey(b.Bytes)
		}
		break
	}
	if key == nil {
		if k.convert == "PEM" {
			return nil, k.fatalf("do_convert_from_pem: unrecognised raw private key format")
		}
		return nil, k.fatalf("do_convert_from_pkcs8: %s is not a recognised public key format", k.file)
	}
	if p, ok := key.(*rsa.PublicKey); ok && p.N.BitLen() > sshkey.MaxRSABits {
		return nil, k.fatalf("key write failed")
	}
	pub, err := ssh.NewPublicKey(key)
	if err != nil {
		return nil, k.fatalf("do_convert_from_pkcs8: unsupported pubkey type")
	}
	return pub, nil
}
