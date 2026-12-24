package sshkey

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"
)

// MaxPrincipals is the largest number of names in a certificate.
const MaxPrincipals = 256

// checkCert checks what sshkey_from_blob of OpenSSH checks when it reads a
// certificate: its kind, its names, the type of the key of its authority,
// and its signature.
func checkCert(c *ssh.Certificate) error {
	if err := check(c.Key); err != nil {
		return err
	}
	if c.CertType != ssh.UserCert && c.CertType != ssh.HostCert {
		return ErrCertificate
	}
	if len(c.ValidPrincipals) > MaxPrincipals {
		return ErrFormat
	}
	if _, ok := c.SignatureKey.(*ssh.Certificate); ok {
		return ErrSignKey
	}
	if err := check(c.SignatureKey); err != nil {
		return err
	}
	if c.Signature == nil || c.SignatureKey.Verify(signedBytes(c), c.Signature) != nil {
		return ErrSignature
	}
	return nil
}

// signedBytes returns the part of the certificate c that its authority
// signed.
func signedBytes(c *ssh.Certificate) []byte {
	u := *c
	u.Signature = nil
	b := u.Marshal()
	// Marshal ends with the empty string of the signature.
	return b[:len(b)-4]
}

// SignCert signs the certificate c with the key ca of an authority and the
// algorithm algorithm, or the default of the key when algorithm is "": the
// default of an RSA key is rsa-sha2-512. It sets the nonce, the key of the
// authority and the signature.
func SignCert(c *ssh.Certificate, ca ssh.AlgorithmSigner, algorithm string) error {
	if _, ok := ca.PublicKey().(*ssh.Certificate); ok {
		return ErrSignKey
	}
	if algorithm == "" {
		algorithm = ca.PublicKey().Type()
		if algorithm == ssh.KeyAlgoRSA {
			algorithm = ssh.KeyAlgoRSASHA512
		}
	}
	c.Nonce = make([]byte, 32)
	if _, err := rand.Read(c.Nonce); err != nil {
		return fmt.Errorf("reading random bytes: %w", err)
	}
	c.SignatureKey = ca.PublicKey()
	sig, err := ca.SignWithAlgorithm(rand.Reader, signedBytes(c), algorithm)
	if err != nil {
		if errors.Is(err, ErrAgentRefused) {
			return err
		}
		return fmt.Errorf("%w: %w", ErrSignAlgorithm, err)
	}
	if sig.Format != algorithm {
		return ErrSignAlgorithm
	}
	c.Signature = sig
	return nil
}

// CheckRevoked reports whether the file r lists the key k, or the authority
// of the certificate k, as sshkey_check_revoked of OpenSSH does for a plain
// list of keys. It fails with ErrFeature for a key revocation list (KRL),
// which the package does not read, and with another error for a line that
// is no key. A caller treats each error as a revoked key.
func CheckRevoked(r io.Reader, k ssh.PublicKey) (bool, error) {
	revoked, first := false, true
	err := EachLine(r, func(_ int, line string) error {
		if first && strings.HasPrefix(line, "SSHKRL") {
			return ErrFeature
		}
		first = false
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			return nil
		}
		l, _, err := ParsePublic(line)
		if errors.Is(err, ErrKeyLength) {
			return nil
		}
		if err != nil {
			return err
		}
		c, ok := k.(*ssh.Certificate)
		revoked = revoked || EqualPublic(k, l) || ok && EqualPublic(c.SignatureKey, l)
		return nil
	})
	return revoked, err
}

// CertKind returns "user" or "host" for the certificate c.
func CertKind(c *ssh.Certificate) string {
	switch c.CertType {
	case ssh.UserCert:
		return "user"
	case ssh.HostCert:
		return "host"
	}
	return "unknown"
}

// CheckAuthority checks that the certificate c is valid at the time now
// for the name principal, for a host or a user. An empty principal checks
// no name. With patterns, the names of the certificate can hold * and ?,
// as ssh reads them for a host. The error has the text that OpenSSH shows.
func CheckAuthority(c *ssh.Certificate, host, patterns bool, now uint64, principal string) error {
	switch {
	case host && c.CertType != ssh.HostCert:
		return errors.New("Certificate invalid: not a host certificate")
	case !host && c.CertType != ssh.UserCert:
		return errors.New("Certificate invalid: not a user certificate")
	case now < c.ValidAfter:
		return errors.New("Certificate invalid: not yet valid")
	case now >= c.ValidBefore:
		return errors.New("Certificate invalid: expired")
	case len(c.ValidPrincipals) == 0:
		return errors.New("Certificate lacks principal list")
	case principal == "":
		return nil
	}
	for _, p := range c.ValidPrincipals {
		if p == principal || patterns && Match(principal, p) {
			return nil
		}
	}
	return errors.New("Certificate invalid: name is not a listed principal")
}
