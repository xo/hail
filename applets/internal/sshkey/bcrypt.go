package sshkey

import (
	"crypto/sha512"
	"encoding/binary"

	"golang.org/x/crypto/blowfish"
)

// MaxRounds is the largest number of rounds of bcrypt_pbkdf that the
// package reads from a file. OpenSSH allows 2^31-1 rounds, which take years.
// One round takes about 4 ms, so this bound is about one hour.
const MaxRounds = 1 << 20

// bcryptSize is the size of one block of the hash of bcrypt_pbkdf.
const bcryptSize = 32

// bcryptPBKDF returns size bytes of key material for the passphrase pass
// and the salt salt, after rounds rounds, as bcrypt_pbkdf of OpenBSD does.
// golang.org/x/crypto has the function in an internal package, with a fixed
// number of rounds, and ssh-keygen -a needs others.
func bcryptPBKDF(pass, salt []byte, rounds, size int) ([]byte, error) {
	if rounds < 1 || rounds > MaxRounds || len(pass) == 0 || len(salt) == 0 || len(salt) > MaxLine || size < 1 || size > 1024 {
		return nil, ErrFormat
	}
	sum := sha512.Sum512(pass)
	blocks := (size + bcryptSize - 1) / bcryptSize
	key := make([]byte, blocks*bcryptSize)
	for b := range blocks {
		h := sha512.New()
		h.Write(salt)
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(b+1)))
		tmp, err := bcryptHash(sum[:], h.Sum(nil))
		if err != nil {
			return nil, err
		}
		out := tmp
		for range rounds - 1 {
			s := sha512.Sum512(tmp[:])
			if tmp, err = bcryptHash(sum[:], s[:]); err != nil {
				return nil, err
			}
			for i := range out {
				out[i] ^= tmp[i]
			}
		}
		// The bytes of the blocks are mixed in the key.
		for i, v := range out {
			key[i*blocks+b] = v
		}
	}
	return key[:size], nil
}

// bcryptHash is the hash of one round, bcrypt with the text of
// bcrypt_pbkdf.
func bcryptHash(pass, salt []byte) ([bcryptSize]byte, error) {
	var out [bcryptSize]byte
	c, err := blowfish.NewSaltedCipher(pass, salt)
	if err != nil {
		return out, ErrFormat
	}
	for range 64 {
		blowfish.ExpandKey(salt, c)
		blowfish.ExpandKey(pass, c)
	}
	copy(out[:], "OxychromaticBlowfishSwatDynamite")
	for i := 0; i < bcryptSize; i += blowfish.BlockSize {
		for range 64 {
			c.Encrypt(out[i:i+blowfish.BlockSize], out[i:i+blowfish.BlockSize])
		}
	}
	for i := 0; i < bcryptSize; i += 4 {
		binary.LittleEndian.PutUint32(out[i:], binary.BigEndian.Uint32(out[i:]))
	}
	return out, nil
}
