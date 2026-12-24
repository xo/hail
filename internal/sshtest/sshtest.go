// Package sshtest makes key files for the tests of ssh and sshd.
package sshtest

import (
	"crypto/ed25519"
	"encoding/pem"

	"golang.org/x/crypto/ssh"
)

// MarshalKey returns the file of priv in the form of OpenSSH, without a
// passphrase. ssh.MarshalPrivateKey does the same, but it links the
// signature of ML-DSA, which TinyGo cannot compile in a useful time. See
// sshconf.ParsePrivate.
func MarshalKey(priv ed25519.PrivateKey, comment string) []byte {
	pub := []byte(priv[ed25519.SeedSize:])
	private := ssh.Marshal(struct {
		Check1, Check2  uint32
		Type            string
		Public, Private []byte
		Comment         string
	}{1, 1, ssh.KeyAlgoED25519, pub, priv, comment})
	for i := byte(1); len(private)%8 != 0; i++ {
		private = append(private, i)
	}
	data := append([]byte("openssh-key-v1\x00"), ssh.Marshal(struct {
		Cipher, KDF, Options string
		Keys                 uint32
		Public, Private      []byte
	}{"none", "none", "", 1, ssh.Marshal(struct {
		Type   string
		Public []byte
	}{ssh.KeyAlgoED25519, pub}), private})...)
	return pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: data})
}
