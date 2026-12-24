package sevenzip

import (
	"crypto/rand"
	"hash/crc32"
	"io"
)

// zipKeys is the state of the encryption of PKWARE, which 7-Zip names
// ZipCrypto. It is weak: a few bytes of known data are enough to break it.
// 7-Zip uses it for a zip with a password unless -mem names AES.
type zipKeys [3]uint32

// zipCryptoSize is the size of the header of encrypted data.
const zipCryptoSize = 12

// newZipKeys returns the keys for the password.
func newZipKeys(password string) *zipKeys {
	k := &zipKeys{0x12345678, 0x23456789, 0x34567890}
	for i := range len(password) {
		k.update(password[i])
	}
	return k
}

// update mixes the byte b of the plain data into the keys.
func (k *zipKeys) update(b byte) {
	k[0] = crc32.IEEETable[byte(k[0])^b] ^ k[0]>>8
	k[1] = (k[1]+uint32(byte(k[0])))*134775813 + 1
	k[2] = crc32.IEEETable[byte(k[2])^byte(k[1]>>24)] ^ k[2]>>8
}

// next returns the next byte of the stream of keys.
func (k *zipKeys) next() byte {
	t := uint16(k[2] | 2)
	return byte(uint32(t) * uint32(t^1) >> 8)
}

// decrypt decrypts p in place.
func (k *zipKeys) decrypt(p []byte) {
	for i := range p {
		p[i] ^= k.next()
		k.update(p[i])
	}
}

// encrypt writes the encrypted form of p to out, which has its size.
func (k *zipKeys) encrypt(out, p []byte) {
	for i, b := range p {
		out[i] = b ^ k.next()
		k.update(b)
	}
}

// zipDecrypter reads encrypted data of a zip.
type zipDecrypter struct {
	r    io.Reader
	keys *zipKeys
}

// newZipDecrypter reads the header of r. check is the byte that ends the
// header for the right password.
func newZipDecrypter(r io.Reader, password string, check byte) (*zipDecrypter, error) {
	var head [zipCryptoSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, packError(err)
	}
	d := &zipDecrypter{r, newZipKeys(password)}
	d.keys.decrypt(head[:])
	if head[zipCryptoSize-1] != check {
		return nil, errPassword
	}
	return d, nil
}

func (d *zipDecrypter) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	d.keys.decrypt(p[:n])
	return n, err
}

// zipEncrypter writes encrypted data of a zip.
type zipEncrypter struct {
	w    io.Writer
	keys *zipKeys
	buf  []byte
}

// newZipEncrypter writes the header to w, whose last byte is check.
func newZipEncrypter(w io.Writer, password string, check byte) (*zipEncrypter, error) {
	head := make([]byte, zipCryptoSize)
	if _, err := rand.Read(head); err != nil {
		return nil, err
	}
	head[zipCryptoSize-1] = check
	e := &zipEncrypter{w: w, keys: newZipKeys(password)}
	_, err := e.Write(head)
	return e, err
}

func (e *zipEncrypter) Write(p []byte) (int, error) {
	if cap(e.buf) < len(p) {
		e.buf = make([]byte, len(p))
	}
	out := e.buf[:len(p)]
	e.keys.encrypt(out, p)
	return e.w.Write(out)
}
