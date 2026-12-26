package pgp

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"io"
)

// The limits of a blob of a keybox.
const (
	minBlob = 32
	maxBlob = 16 << 20
	// minEntry is the smallest entry of the index.
	minEntry = 28
)

// The types of the blobs of a keybox.
const (
	blobHeader  = 1
	blobOpenPGP = 2
)

// blobEphemeral is the flag of a key that a program put into the keybox for
// a short time only, and that nobody asked for.
const blobEphemeral = 2

// errKeybox is the error of a keybox that breaks a rule.
var errKeybox = errors.New("invalid keybox")

// Keybox reads the keys of a keybox, the format of the file pubring.kbx of
// GnuPG. A keybox is a series of blobs, and a blob of OpenPGP holds the
// packets of one key.
type Keybox struct {
	r io.Reader
}

// IsKeybox reports whether the file that starts with the bytes start is a
// keybox. The function needs 12 bytes.
func IsKeybox(start []byte) bool {
	return len(start) >= 12 && start[4] == blobHeader && string(start[8:12]) == "KBXf"
}

// Blob is a blob of a keybox that holds a key of OpenPGP.
type Blob struct {
	// Packets holds the packets of the key. The file can say anything there,
	// so a caller checks the signatures of the key as for any keyring.
	Packets []byte
	// index holds the entries of the list of fingerprints of the blob.
	index [][]byte
}

// Lists reports whether the index of b holds the key with the fingerprint
// fingerprint. gpgv finds a key only through the index.
func (b *Blob) Lists(fingerprint []byte) bool {
	for _, e := range b.index {
		if bytes.HasPrefix(e, fingerprint) {
			return true
		}
	}
	return false
}

// NewKeybox returns a reader of the keybox r.
func NewKeybox(r io.Reader) *Keybox {
	return &Keybox{r: r}
}

// Next returns the next key, or io.EOF at the end.
func (k *Keybox) Next() (*Blob, error) {
	for {
		var size [4]byte
		if _, err := io.ReadFull(k.r, size[:]); err != nil {
			return nil, err
		}
		n := binary.BigEndian.Uint32(size[:])
		if n < minBlob || n > maxBlob {
			return nil, errKeybox
		}
		// The blob grows as the file gives its bytes, so that a wrong length
		// takes no memory.
		var b bytes.Buffer
		b.Write(size[:])
		if m, err := io.CopyN(&b, k.r, int64(n)-4); err != nil {
			if m < int64(n)-4 {
				err = cut(err)
			}
			return nil, err
		}
		blob := b.Bytes()
		if blob[4] != blobOpenPGP {
			continue
		}
		key, err := parseBlob(blob)
		if err != nil {
			return nil, err
		}
		if key != nil {
			return key, nil
		}
	}
}

// parseBlob reads the blob blob of OpenPGP. It returns nil when the keybox
// marks the key as one to leave out.
func parseBlob(blob []byte) (*Blob, error) {
	end := len(blob) - sha1.Size
	if sum := sha1.Sum(blob[:end]); !bytes.Equal(sum[:], blob[end:]) {
		return nil, errKeybox
	}
	if binary.BigEndian.Uint16(blob[6:])&blobEphemeral != 0 {
		return nil, nil
	}
	off, n := uint64(binary.BigEndian.Uint32(blob[8:])), uint64(binary.BigEndian.Uint32(blob[12:]))
	if off+n > uint64(end) || n == 0 {
		return nil, errKeybox
	}
	b := &Blob{Packets: blob[off : off+n]}
	// The index starts with the number of entries and the size of an entry,
	// which starts with a fingerprint.
	b2 := &buffer{b: blob[16:end]}
	for count, size := int(b2.uint(2)), int(b2.uint(2)); count > 0; count-- {
		e := b2.take(size)
		if b2.bad || size < minEntry {
			return nil, errKeybox
		}
		b.index = append(b.index, e)
	}
	return b, nil
}
