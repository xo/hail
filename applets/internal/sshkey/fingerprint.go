package sshkey

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Hash is a hash of a fingerprint, by the name that a fingerprint shows.
type Hash string

// The hashes of a fingerprint.
const (
	MD5    Hash = "MD5"
	SHA1   Hash = "SHA1"
	SHA256 Hash = "SHA256"
	SHA384 Hash = "SHA384"
	SHA512 Hash = "SHA512"
)

// ParseHash returns the hash with the name name, in any case.
func ParseHash(name string) (Hash, bool) {
	for _, h := range []Hash{MD5, SHA1, SHA256, SHA384, SHA512} {
		if strings.EqualFold(string(h), name) {
			return h, true
		}
	}
	return "", false
}

// New returns a new hash of the kind h.
func (h Hash) New() hash.Hash {
	switch h {
	case MD5:
		return md5.New()
	case SHA1:
		return sha1.New()
	case SHA384:
		return sha512.New384()
	case SHA512:
		return sha512.New()
	}
	return sha256.New()
}

// Digest returns the hash h of the key k. A certificate has the digest of
// its key.
func Digest(k ssh.PublicKey, h Hash) []byte {
	d := h.New()
	d.Write(Plain(k).Marshal())
	return d.Sum(nil)
}

// Fingerprint returns the fingerprint of the key k with the hash h, such as
// SHA256:… in base64, or MD5:… in pairs of digits.
func Fingerprint(k ssh.PublicKey, h Hash) string {
	d := Digest(k, h)
	if h != MD5 {
		return string(h) + ":" + base64.RawStdEncoding.EncodeToString(d)
	}
	pairs := make([]string, len(d))
	for i, b := range d {
		pairs[i] = hex.EncodeToString([]byte{b})
	}
	return string(h) + ":" + strings.Join(pairs, ":")
}

// BubbleBabble returns the fingerprint of the key k with SHA-1 in the words
// of Bubble Babble, which a person can say, as ssh-keygen -B prints it.
func BubbleBabble(k ssh.PublicKey) string {
	return bubbleBabble(Digest(k, SHA1))
}

// bubbleBabble encodes d in Bubble Babble.
func bubbleBabble(d []byte) string {
	const (
		vowels     = "aeiouy"
		consonants = "bcdfghklmnprstvzx"
	)
	seed := 1
	out := []byte{'x'}
	for i := 0; ; i += 2 {
		if i >= len(d) {
			out = append(out, vowels[seed%6], consonants[16], vowels[seed/6])
			break
		}
		a := int(d[i])
		out = append(out, vowels[(a>>6&3+seed)%6], consonants[a>>2&15], vowels[(a&3+seed/6)%6])
		if i+1 >= len(d) {
			break
		}
		b := int(d[i+1])
		out = append(out, consonants[b>>4&15], '-', consonants[b&15])
		seed = (seed*5 + a*7 + b) % 36
	}
	return string(append(out, 'x'))
}

// The size of the field of a randomart picture.
const (
	artWidth  = 17
	artHeight = 9
)

// RandomArt returns the picture of the fingerprint of the key k with the
// hash h, in lines without a newline at the end, as ssh-keygen -lv prints
// it.
func RandomArt(k ssh.PublicKey, h Hash) string {
	const chars = " .o+=*BOX@%&#/^SE"
	const last = len(chars) - 1
	var field [artHeight][artWidth]int
	x, y := artWidth/2, artHeight/2
	for _, b := range Digest(k, h) {
		for range 4 {
			dx, dy := -1, -1
			if b&1 != 0 {
				dx = 1
			}
			if b&2 != 0 {
				dy = 1
			}
			x = min(max(x+dx, 0), artWidth-1)
			y = min(max(y+dy, 0), artHeight-1)
			if field[y][x] < last-2 {
				field[y][x]++
			}
			b >>= 2
		}
	}
	field[artHeight/2][artWidth/2] = last - 1
	field[y][x] = last
	title := fmt.Sprintf("[%s %d]", TypeName(k), Bits(k))
	if len(title) > artWidth {
		title = fmt.Sprintf("[%s]", TypeName(k))
	}
	var sb strings.Builder
	sb.WriteString(border(title) + "\n")
	for _, row := range field {
		sb.WriteByte('|')
		for _, v := range row {
			sb.WriteByte(chars[v])
		}
		sb.WriteString("|\n")
	}
	sb.WriteString(border("[" + string(h) + "]"))
	return sb.String()
}

// border returns a line of the frame of a picture with the text title in
// the middle. A text that is too long loses its end, as in OpenSSH.
func border(title string) string {
	if len(title) >= artWidth {
		title = title[:artWidth-1]
	}
	left := (artWidth - len(title)) / 2
	return "+" + strings.Repeat("-", left) + title + strings.Repeat("-", artWidth-left-len(title)) + "+"
}
