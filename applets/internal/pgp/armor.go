package pgp

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrNoData is the error of a file that holds no OpenPGP data, neither
// packets nor armor.
var ErrNoData = errors.New("no valid OpenPGP data found")

// ArmorError is the error of armor or of a cleartext message that breaks a
// rule. gpgv repairs some of these faults and goes on. hail does not guess
// what a broken message says, and takes no signature from it.
type ArmorError struct {
	text string
}

// Error returns the text of e.
func (e *ArmorError) Error() string {
	return e.text
}

// armorErrorf returns an *ArmorError.
func armorErrorf(format string, args ...any) error {
	return &ArmorError{text: fmt.Sprintf(format, args...)}
}

// maxLine is the longest line of armor and of a cleartext message, as in
// gpgv.
const maxLine = 20000

// blanks holds the characters that count for nothing at the end of a line of
// armor and of a cleartext message.
const blanks = " \t\r"

// The lines that start armor.
const (
	beginSigned    = "-----BEGIN PGP SIGNED MESSAGE-----"
	beginSignature = "-----BEGIN PGP SIGNATURE-----"
)

// beginData holds the lines that start armor of packets.
var beginData = []string{
	"-----BEGIN PGP MESSAGE-----", beginSignature,
	"-----BEGIN PGP PUBLIC KEY BLOCK-----", "-----BEGIN PGP ARMORED FILE-----",
}

// Cleartext is the text of a cleartext message. Read gives the text that the
// signature covers: without the escapes and the white space at the ends of
// the lines, with CR LF between the lines, and with no end of a line at the
// end.
type Cleartext struct {
	// Hashes holds the numbers of the hashes that the message names.
	Hashes []byte

	a     *armor
	buf   []byte
	lines int
	err   error
}

// Source reads the packets of a file that is binary or in armor, and the
// cleartext messages of one in armor. Armor can hold several blocks, with
// text between them that counts for nothing. The packets of all blocks make
// one series, as in gpgv.
type Source struct {
	armor   *armor
	packets *Reader
	clear   *Cleartext
}

// Open returns the source of the file r.
func Open(r io.Reader) (*Source, error) {
	br := bufio.NewReader(r)
	first, err := br.Peek(1)
	if err != nil {
		return nil, err
	}
	if startsPackets(first[0]) {
		return &Source{packets: NewReader(br)}, nil
	}
	a := &armor{r: br}
	return &Source{armor: a, packets: NewReader(a)}, nil
}

// Check reads the rest of the armor of the current block, and returns the
// error of its data or of its checksum. A caller that stops in the middle of
// the packets, and still uses those before, must know that the armor is
// whole.
func (s *Source) Check() error {
	if s.armor == nil {
		return nil
	}
	_, err := io.Copy(io.Discard, s.armor)
	return err
}

// Headers returns the headers of the armor that Next read since the last call.
func (s *Source) Headers() []string {
	if s.armor == nil {
		return nil
	}
	h := s.armor.seen
	s.armor.seen = nil
	return h
}

// startsPackets reports whether a file whose first byte is b holds packets,
// as gpgv decides it. Any other file must be in armor.
func startsPackets(b byte) bool {
	tag := tagOf(b)
	switch {
	case b&0x80 == 0 || tag == 0:
		return false
	case b&0x40 != 0:
		return tag <= TagEncryptedAEAD && tag != 15
	case b&3 == 3:
		return tag == TagCompressed || tag == TagLiteral
	}
	return tag < 15
}

// Next returns the next packet, or the next cleartext message. It returns
// io.EOF at the end.
func (s *Source) Next() (*Packet, *Cleartext, error) {
	if s.clear != nil {
		if _, err := io.Copy(io.Discard, s.clear); err != nil {
			return nil, nil, err
		}
		s.clear, s.packets = nil, NewReader(s.armor)
	}
	p, err := s.packets.Next()
	if err == io.EOF && s.armor != nil && s.armor.clear != nil {
		s.clear, s.armor.clear = s.armor.clear, nil
		return nil, s.clear, nil
	}
	if err == io.EOF && s.armor != nil && !s.armor.found {
		err = ErrNoData
	}
	return p, nil, err
}

// armor decodes the blocks of a file one after the other. It returns io.EOF
// at the end of the file, and before each cleartext message.
type armor struct {
	r *bufio.Reader
	// found is true after the first block.
	found bool
	// inside is true inside the base64 data of a block.
	inside bool
	// end is the last line of the block.
	end string
	// clear is the cleartext message that comes next, or nil.
	clear *Cleartext
	// seen holds the headers that Headers has not given yet.
	seen []string

	// out holds decoded bytes that Read has not given yet.
	out []byte
	// quad holds up to 3 characters of a group of 4.
	quad []byte
	// open is true after a block without a checksum. gpgv reads the text
	// after such a block as if it were data.
	open bool
	// padded is true after the padding at the end of the data.
	padded bool
	crc    uint32
}

// line reads the next line, without its newline. It returns io.EOF only when
// there is no line. A line that is longer than maxLine is skipped, and long
// is true.
func (a *armor) line() (l []byte, long bool, err error) {
	some := false
	for {
		part, err := a.r.ReadSlice('\n')
		some = some || len(part) > 0
		if !long {
			l = append(l, part...)
			if len(l) > maxLine {
				l, long = nil, true
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil && (err != io.EOF || !some) {
			return nil, false, err
		}
		return bytes.TrimSuffix(l, []byte("\n")), long, nil
	}
}

// Read reads decoded bytes.
func (a *armor) Read(p []byte) (int, error) {
	for len(a.out) == 0 {
		var err error
		switch {
		case a.clear != nil:
			return 0, io.EOF
		case a.inside:
			err = a.decode()
		default:
			err = a.search()
		}
		if err != nil {
			return 0, err
		}
	}
	n := copy(p, a.out)
	a.out = a.out[n:]
	return n, nil
}

// search skips the text up to the next block.
func (a *armor) search() error {
	for {
		l, long, err := a.line()
		if err != nil {
			return err
		}
		if long {
			return armorErrorf("invalid armor: line longer than %d characters", maxLine)
		}
		l = bytes.TrimRight(l, blanks)
		if a.open && len(l) > 0 {
			return armorErrorf("invalid armor: text after a block without a checksum")
		}
		if string(l) == beginSigned {
			a.found = true
			c := &Cleartext{a: a}
			if err := a.headers(c); err != nil {
				return err
			}
			a.clear = c
			return nil
		}
		for _, b := range beginData {
			if string(l) == b {
				return a.start(b)
			}
		}
		if bytes.HasPrefix(l, []byte("-----BEGIN PGP ")) {
			// gpgv takes some of these lines for the start of a block. A
			// program that shows the file can do so too.
			return armorErrorf("invalid armor: bad first line of a block")
		}
	}
}

// start reads the headers of the block of data that starts with the line
// begin, and gets ready for its data.
func (a *armor) start(begin string) error {
	a.found, a.inside = true, true
	a.end = "-----END" + strings.TrimPrefix(begin, "-----BEGIN")
	a.quad, a.padded, a.crc = a.quad[:0], false, 0xb704ce
	return a.headers(nil)
}

// headers reads the headers of a block up to the empty line. The headers of
// a cleartext message are for c, and only name hashes.
func (a *armor) headers(c *Cleartext) error {
	for {
		l, long, err := a.line()
		if err != nil {
			return cut(err)
		}
		if long {
			return armorErrorf("invalid armor: line longer than %d characters", maxLine)
		}
		l = bytes.TrimRight(l, blanks)
		if len(l) == 0 {
			return nil
		}
		// A space, or the end of the line, follows the first colon.
		name, value, ok := strings.Cut(string(l), ":")
		if !ok || value != "" && value[0] != ' ' || strings.Contains(name, "\x00") {
			return armorErrorf("invalid armor header: %s", l)
		}
		if len(a.seen) < maxHeaders {
			a.seen = append(a.seen, string(l))
		}
		if c == nil {
			continue
		}
		if name != "Hash" {
			return armorErrorf("invalid clearsig header")
		}
		list := strings.Split(value, ",")
		for i, h := range list {
			h = strings.Trim(h, " \t")
			if h == "" && i > 0 && i == len(list)-1 {
				continue
			}
			id := HashByName(h)
			if id == 0 || id == 1 || len(c.Hashes) >= maxHashes {
				return armorErrorf("invalid clearsig header")
			}
			c.Hashes = append(c.Hashes, id)
		}
	}
}

// maxHashes is the largest number of names of hashes in a cleartext message.
const maxHashes = 100

// maxHeaders is the largest number of headers that Headers gives.
const maxHeaders = 100

// isEnd reports whether the line l ends the block.
func (a *armor) isEnd(l []byte) bool {
	return string(bytes.TrimRight(l, blanks)) == a.end
}

// decode reads one line of the data of a block into a.out.
func (a *armor) decode() error {
	l, long, err := a.line()
	if err != nil && err != io.EOF {
		return err
	}
	if long {
		return armorErrorf("invalid armor: line longer than %d characters", maxLine)
	}
	l = bytes.TrimRight(l, blanks)
	if err == io.EOF {
		return armorErrorf("invalid armor: the end of the block is missing")
	}
	if a.isEnd(l) {
		if len(a.quad) != 0 {
			return armorErrorf("invalid armor: the data is cut")
		}
		a.inside, a.open = false, true
		return nil
	}
	l = bytes.TrimLeft(l, blanks)
	if len(l) > 0 && l[0] == '=' && len(a.quad) == 0 {
		return a.checksum(l[1:])
	}
	for _, c := range l {
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			continue
		case a.padded:
			return armorErrorf("invalid armor: data after the padding")
		case c != '=' && (c >= 0x80 || !strings.ContainsRune(base64Letters, rune(c))):
			return armorErrorf("invalid radix64 character %02X", c)
		}
		if a.quad = append(a.quad, c); len(a.quad) < 4 {
			continue
		}
		var three [3]byte
		n, err := base64.StdEncoding.Decode(three[:], a.quad)
		if err != nil {
			return armorErrorf("invalid armor: wrong padding")
		}
		a.padded = n < 3
		a.quad = a.quad[:0]
		a.out = append(a.out, three[:n]...)
		a.sum(three[:n])
	}
	return nil
}

// base64Letters holds the characters of base64.
const base64Letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// sum adds b to the checksum of the block (RFC 9580, section 6.1).
func (a *armor) sum(b []byte) {
	for _, c := range b {
		a.crc ^= uint32(c) << 16
		for range 8 {
			if a.crc <<= 1; a.crc&0x1000000 != 0 {
				a.crc ^= 0x1864cfb
			}
		}
	}
}

// checksum compares the checksum text with that of the data, and ends the
// block.
func (a *armor) checksum(text []byte) error {
	// The decoder of Go skips a carriage return, so the length says that there
	// is none.
	b, err := base64.StdEncoding.DecodeString(string(text))
	if err != nil || len(b) != 3 || len(text) != 4 {
		return armorErrorf("malformed CRC")
	}
	if want := uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]); want != a.crc {
		return armorErrorf("CRC error; %06X - %06X", a.crc, want)
	}
	// Only the end of the block can follow.
	a.inside = false
	l, _, err := a.line()
	for err == nil && len(bytes.TrimRight(l, blanks)) == 0 {
		l, _, err = a.line()
	}
	if err == io.EOF {
		err = armorErrorf("invalid armor: the end of the block is missing")
	}
	if err == nil && !a.isEnd(l) {
		err = armorErrorf("invalid armor: text between the checksum and the end")
	}
	return err
}

// Read reads the text of the message.
func (c *Cleartext) Read(p []byte) (int, error) {
	for len(c.buf) == 0 {
		if c.err == nil {
			c.err = c.next()
		}
		if c.err != nil {
			return 0, c.err
		}
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

// next reads the next line of the text into c.buf. It returns io.EOF at the
// armor of the signature, and reads its headers.
func (c *Cleartext) next() error {
	l, long, err := c.a.line()
	if err != nil {
		return cut(err)
	}
	if long {
		return armorErrorf("invalid armor: line longer than %d characters", maxLine)
	}
	switch {
	case bytes.HasPrefix(l, []byte("- ")):
		l = l[2:]
	case string(bytes.TrimRight(l, blanks)) == beginSignature:
		if err := c.a.start(beginSignature); err != nil {
			return err
		}
		return io.EOF
	case bytes.HasPrefix(l, []byte("-----")):
		return armorErrorf("unexpected armor: %s", l)
	case bytes.HasPrefix(l, []byte("-")):
		return armorErrorf("invalid dash escaped line: %s", l)
	}
	if c.lines > 0 {
		c.buf = append(c.buf[:0], "\r\n"...)
	}
	c.lines = 1
	c.buf = append(c.buf, bytes.TrimRight(l, blanks)...)
	return nil
}
