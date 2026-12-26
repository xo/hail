package pgp

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// HeaderError is the error of a byte that starts no packet, or of a packet
// whose length its tag does not allow.
type HeaderError struct {
	// First is the first byte of the packet.
	First byte
	// Partial is true for a length in parts on a packet that holds no data.
	Partial bool
}

// Error returns the text of e, as gpgv writes it.
func (e *HeaderError) Error() string {
	if e.Partial {
		return fmt.Sprintf("partial length invalid for packet type %d", tagOf(e.First))
	}
	return fmt.Sprintf("invalid packet (ctb=%02x)", e.First)
}

// tagOf returns the tag of a packet from its first byte.
func tagOf(first byte) byte {
	if first&0x40 != 0 {
		return first & 0x3f
	}
	return first >> 2 & 0x0f
}

// Packet is the header of a packet, and its content.
type Packet struct {
	Tag  byte
	body *body
}

// Read reads from the content of p. Content that ends too soon gives
// io.ErrUnexpectedEOF.
func (p *Packet) Read(b []byte) (int, error) {
	return p.body.Read(b)
}

// ReadByte reads one byte of the content of p.
func (p *Packet) ReadByte() (byte, error) {
	return p.body.ReadByte()
}

// Left returns the number of bytes of p that are left, or -1 when the header
// does not say it.
func (p *Packet) Left() int64 {
	if p.body.partial || p.body.endless {
		return -1
	}
	return p.body.left
}

// Bytes returns the whole content of p, or ErrTooLarge when it is larger
// than limit.
func (p *Packet) Bytes(limit int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(p.body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// Reader reads the packets of a stream one after the other. It holds no
// packet in memory.
type Reader struct {
	r   *bufio.Reader
	cur *body
}

// NewReader returns a reader of the packets in r.
func NewReader(r io.Reader) *Reader {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReader(r)
	}
	return &Reader{r: br}
}

// Next skips what is left of the last packet and returns the next one. It
// returns io.EOF at the end, a *HeaderError for a byte that starts no
// packet, and io.ErrUnexpectedEOF when the last packet or the header of the
// next one is cut.
func (r *Reader) Next() (*Packet, error) {
	if r.cur != nil {
		if _, err := io.Copy(io.Discard, r.cur); err != nil {
			return nil, err
		}
		r.cur = nil
	}
	first, err := r.r.ReadByte()
	if err != nil {
		return nil, err
	}
	tag := tagOf(first)
	if first&0x80 == 0 || tag == 0 {
		return nil, &HeaderError{First: first}
	}
	// Only the packets that hold data can have a length in parts or no
	// length. Data that is encrypted is read only to skip it.
	stream := tag == TagCompressed || tag == TagEncrypted || tag == TagLiteral ||
		tag == TagEncryptedMDC || tag == TagEncryptedAEAD
	b := &body{r: r.r}
	if first&0x40 != 0 {
		if err := b.length(); err != nil {
			return nil, err
		}
		if b.partial && !stream {
			return nil, &HeaderError{First: first, Partial: true}
		}
	} else if kind := first & 3; kind == 3 {
		if !stream {
			return nil, &HeaderError{First: first, Partial: true}
		}
		b.endless = true
	} else if b.left, err = b.number(1 << kind); err != nil {
		return nil, err
	}
	r.cur = b
	return &Packet{Tag: tag, body: b}, nil
}

// body is the content of a packet, in one part or in more.
type body struct {
	r *bufio.Reader
	// left is what is left of the part.
	left int64
	// partial is true when another part follows.
	partial bool
	// endless is true for content that goes to the end of the stream.
	endless bool
}

// number reads a number of n bytes.
func (b *body) number(n int) (int64, error) {
	var v int64
	for range n {
		c, err := b.r.ReadByte()
		if err != nil {
			return 0, cut(err)
		}
		v = v<<8 | int64(c)
	}
	return v, nil
}

// length reads a length of the new form, the first one or that of the next
// part.
func (b *body) length() error {
	c, err := b.number(1)
	if err != nil {
		return err
	}
	b.partial = false
	switch {
	case c < 192:
		b.left = c
	case c < 224:
		d, err := b.number(1)
		if err != nil {
			return err
		}
		b.left = (c-192)<<8 + d + 192
	case c < 255:
		b.left, b.partial = 1<<(c&0x1f), true
	default:
		if b.left, err = b.number(4); err != nil {
			return err
		}
	}
	return nil
}

// more goes to the next part when the current one has ended. It returns
// io.EOF at the end of the content.
func (b *body) more() error {
	for b.left == 0 && !b.endless {
		if !b.partial {
			return io.EOF
		}
		if err := b.length(); err != nil {
			return err
		}
	}
	return nil
}

// Read reads from the content.
func (b *body) Read(p []byte) (int, error) {
	if err := b.more(); err != nil {
		return 0, err
	}
	if b.endless {
		return b.r.Read(p)
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	if err != nil && b.left > 0 {
		return n, cut(err)
	}
	return n, nil
}

// ReadByte reads one byte of the content, so that a decoder reads no byte
// after the end of its data.
func (b *body) ReadByte() (byte, error) {
	if err := b.more(); err != nil {
		return 0, err
	}
	c, err := b.r.ReadByte()
	if err != nil {
		if b.endless {
			return 0, err
		}
		return 0, cut(err)
	}
	b.left--
	return c, nil
}

// cut returns the error of a stream that ended with the error err inside a
// packet.
func cut(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// IsMarker reads the packet p, and reports whether it is a marker with the
// content that every marker has.
func (p *Packet) IsMarker() bool {
	b, err := p.Bytes(3)
	return err == nil && string(b) == "PGP"
}
