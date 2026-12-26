package pgp

import (
	"errors"
	"io"
	"iter"
)

// The errors of a keyring.
var (
	// ErrSecretKey is the error of a keyring that holds a secret key.
	ErrSecretKey = errors.New("expected public key but found secret key - must stop")
	// ErrBroken is the error of a key with a signature that cannot be read.
	ErrBroken = errors.New("invalid keyring")
	// ErrBlock is the error of a key with more signatures than hail reads.
	ErrBlock = errors.New("key block is too large")
)

// The limits of one key with its user IDs, its subkeys and the signatures
// of its own. A signature of another key costs no memory.
const (
	maxBlockSigs = 5000
	maxBlockSize = 16 << 20
	maxParts     = 10000
)

// Block is a primary key with everything that belongs to it.
type Block struct {
	Key *Key
	// Direct holds the signatures on the key itself.
	Direct []*Signature
	Users  []User
	Subs   []Subkey
	// Revocations holds every signature in the block, at any place, that
	// says that it revokes the primary key.
	Revocations []*Signature
	// Odd holds signatures that say nothing about the key, but have a fault
	// that gpgv reports.
	Odd []*Signature
	// Broken is true for a block with a packet that cannot be read. It
	// could be a revocation, so hail does not use the key.
	Broken bool

	sigs, size int
}

// User is a user ID and the signatures on it.
type User struct {
	ID   []byte
	Sigs []*Signature
}

// Subkey is a subkey and the signatures on it.
type Subkey struct {
	Key  *Key
	Sigs []*Signature
}

// Signatures returns the signatures of the block that can count.
func (b *Block) Signatures() iter.Seq[*Signature] {
	return func(yield func(*Signature) bool) {
		lists := [][]*Signature{b.Revocations, b.Direct}
		for _, u := range b.Users {
			lists = append(lists, u.Sigs)
		}
		for _, k := range b.Subs {
			lists = append(lists, k.Sigs)
		}
		for _, l := range lists {
			for _, s := range l {
				if !yield(s) {
					return
				}
			}
		}
	}
}

// Has reports whether the block holds a key for which match is true.
func (b *Block) Has(match func(*Key) bool) bool {
	if match(b.Key) {
		return true
	}
	for _, s := range b.Subs {
		if match(s.Key) {
			return true
		}
	}
	return false
}

// Ring reads the blocks of a keyring, which is a series of packets.
type Ring struct {
	r *Reader
	// next is the primary key that ended the last block.
	next *Key
	err  error
}

// NewRing returns a reader of the keyring r.
func NewRing(r io.Reader) *Ring {
	return &Ring{r: NewReader(r)}
}

// Next returns the next block, or io.EOF at the end. Any other error ends
// the keyring, and the block before the fault is lost, as in gpgv.
func (r *Ring) Next() (*Block, error) {
	if r.err != nil {
		return nil, r.err
	}
	b, err := r.block()
	if err != nil {
		r.err = err
		if err != io.EOF || b == nil {
			return nil, err
		}
	}
	return b, nil
}

// block reads a block. It returns the block and io.EOF for the last one.
func (r *Ring) block() (*Block, error) {
	b := &Block{Key: r.next}
	r.next = nil
	// sigs is where the signatures of the current part go. It is nil for a
	// part that hail leaves out, such as a picture.
	var sigs *[]*Signature
	if b.Key != nil {
		sigs = &b.Direct
	}
	for {
		p, err := r.r.Next()
		if err != nil {
			if err == io.EOF && b.Key != nil {
				return b, io.EOF
			}
			return nil, err
		}
		switch p.Tag {
		case TagSecretKey, TagSecretSubkey:
			return nil, ErrSecretKey
		case TagEncryptedKey, TagSymmetricKey, TagOnePass, TagCompressed, TagEncrypted, TagLiteral,
			TagEncryptedMDC, TagMDC, TagEncryptedAEAD, 63:
			// No keyring holds one of these. GnuPG keeps the type 63 for
			// itself, and refuses it in a file.
			return nil, ErrBroken
		}
		if p.Left() < 0 {
			// Only data can have a length that is not known at its start.
			return nil, ErrBroken
		}
		if p.Tag == TagPublicKey {
			k, err := readKey(p)
			if err != nil {
				return nil, err
			}
			if b.Key != nil {
				r.next = k
				return b, nil
			}
			b.Key, sigs = k, &b.Direct
			continue
		}
		if b.Key == nil {
			// The packets before the first key belong to no key. gpgv still
			// reads the subkeys there.
			if p.Tag == TagPublicSubkey {
				if _, err := readKey(p); err != nil {
					return nil, err
				}
			}
			continue
		}
		switch p.Tag {
		case TagMarker:
			if !p.IsMarker() {
				b.Broken = true
			}
		case TagUserID:
			// gpgv takes no user ID after a subkey.
			if len(b.Subs) > 0 {
				b.Broken = true
			}
			id, err := p.Bytes(MaxUserID)
			if err != nil {
				return nil, err
			}
			b.Users = append(b.Users, User{ID: id})
			sigs = &b.Users[len(b.Users)-1].Sigs
			b.size += len(id)
		case TagPublicSubkey:
			k, err := readKey(p)
			if err != nil {
				return nil, err
			}
			b.Subs = append(b.Subs, Subkey{Key: k})
			sigs = &b.Subs[len(b.Subs)-1].Sigs
		case TagSignature:
			if err := b.signature(p, sigs); err != nil {
				return nil, err
			}
		case TagTrust:
		default:
			// Signatures after a picture, or after a packet that hail does
			// not know, say nothing about the key.
			sigs = nil
		}
		if len(b.Users)+len(b.Subs) > maxParts || b.size > maxBlockSize {
			return nil, ErrBlock
		}
	}
}

// signature reads the signature p, and adds it to sigs when the primary key
// can have made it.
func (b *Block) signature(p *Packet, sigs *[]*Signature) error {
	data, err := p.Bytes(MaxSignature)
	if err != nil {
		return err
	}
	s, err := ParseSignature(data)
	if err != nil {
		// GnuPG reads signatures of the version 5, and makes them only with
		// keys of that version, which are other keys than this one.
		b.Broken = true
		return nil
	}
	some, all := false, false
	if b.Key.Fingerprint != nil {
		some, all = s.names(b.Key.Fingerprint)
	}
	switch {
	case s.Type == SigRevokeKey:
		b.Revocations = append(b.Revocations, s)
	case some && !all:
		// One name says that the key made s, and another says that it did
		// not. s could take trust away, so hail does not use the key.
		b.Broken = true
		return nil
	case sigs != nil && (some || s.Type == SigRevokeSubkey && b.Key.Fingerprint != nil && s.CanBeOf(b.Key.Fingerprint)):
		*sigs = append(*sigs, s)
	case len(s.Faults(false)) > 0:
		b.Odd = append(b.Odd, s)
	default:
		return nil
	}
	b.size += len(data)
	if b.sigs++; b.sigs > maxBlockSigs {
		return ErrBlock
	}
	return nil
}

// readKey reads the packet p of a key.
func readKey(p *Packet) (*Key, error) {
	data, err := p.Bytes(MaxKey)
	if err != nil {
		return nil, err
	}
	return ParseKey(data)
}
