//go:build !tinygo

package sshconf

import (
	"errors"

	"golang.org/x/crypto/ssh"
)

// ParsePrivate returns the signer of the private key data. When a
// passphrase protects the key, it asks passphrase for it. passphrase
// returns an error to give up.
func ParsePrivate(data []byte, passphrase func() ([]byte, error)) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey(data)
	var missing *ssh.PassphraseMissingError
	if err == nil || !errors.As(err, &missing) || passphrase == nil {
		return s, err
	}
	pass, err := passphrase()
	if err != nil {
		return nil, err
	}
	defer clear(pass)
	return ssh.ParsePrivateKeyWithPassphrase(data, pass)
}
