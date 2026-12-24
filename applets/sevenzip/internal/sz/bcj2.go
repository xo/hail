package sz

import (
	"bufio"
	"encoding/binary"
	"io"
)

// bcj2Reader joins the four streams of BCJ2: the code, the targets of CALL,
// the targets of JMP and Jcc, and the bits of a range coder that say which
// instructions have their target in another stream. It follows the public
// domain file Bcj2.c of the LZMA SDK.
type bcj2Reader struct {
	main, call, jump, rc *bufio.Reader

	probs      [258]uint16
	rng, code  uint32
	prev       byte
	pos        uint32
	pending    [4]byte
	numPending int
	// left is the size of the data that did not come yet.
	left    uint64
	started bool
	err     error
}

func newBCJ2(in []io.Reader, size uint64) (io.Reader, error) {
	if len(in) != 4 {
		return nil, ErrMethod
	}
	b := &bcj2Reader{rng: 0xffffffff, left: size}
	for i, p := range []**bufio.Reader{&b.main, &b.call, &b.jump, &b.rc} {
		*p = bufio.NewReaderSize(in[i], 32<<10)
	}
	for i := range b.probs {
		b.probs[i] = 1024
	}
	return b, nil
}

// bit decodes one bit with the probability i.
func (b *bcj2Reader) bit(i int) (bool, error) {
	if b.rng < 1<<24 {
		c, err := b.rc.ReadByte()
		if err != nil {
			return false, err
		}
		b.rng <<= 8
		b.code = b.code<<8 | uint32(c)
	}
	p := uint32(b.probs[i])
	bound := b.rng >> 11 * p
	if b.code < bound {
		b.rng = bound
		b.probs[i] = uint16(p + (2048-p)>>5)
		return false, nil
	}
	b.rng -= bound
	b.code -= bound
	b.probs[i] = uint16(p - p>>5)
	return true, nil
}

func (b *bcj2Reader) Read(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	n, err := b.read(p)
	if err == io.EOF && b.left > 0 {
		err = ErrDataEnd
	}
	b.err = err
	if n > 0 {
		err = nil
	}
	return n, err
}

// read fills p.
func (b *bcj2Reader) read(p []byte) (int, error) {
	if !b.started {
		b.started = true
		var head [5]byte
		if _, err := io.ReadFull(b.rc, head[:]); err != nil {
			return 0, err
		}
		if head[0] != 0 {
			return 0, ErrData
		}
		b.code = binary.BigEndian.Uint32(head[1:])
	}
	n := 0
	for n < len(p) {
		if b.left == 0 {
			return n, io.EOF
		}
		if b.numPending > 0 {
			p[n] = b.pending[4-b.numPending]
			b.numPending--
			n++
			b.pos++
			b.left--
			continue
		}
		c, err := b.main.ReadByte()
		if err != nil {
			return n, err
		}
		p[n] = c
		n++
		b.pos++
		b.left--
		prev := b.prev
		b.prev = c
		if c&0xfe != 0xe8 && (prev != 0x0f || c&0xf0 != 0x80) {
			continue
		}
		prob, targets := 257, b.jump
		switch c {
		case 0xe8:
			prob, targets = int(prev), b.call
		case 0xe9:
			prob = 256
		}
		moved, err := b.bit(prob)
		if err != nil {
			return n, err
		}
		if !moved {
			continue
		}
		var t [4]byte
		if _, err := io.ReadFull(targets, t[:]); err != nil {
			return n, err
		}
		dest := binary.BigEndian.Uint32(t[:]) - (b.pos + 4)
		binary.LittleEndian.PutUint32(b.pending[:], dest)
		b.numPending = 4
		b.prev = b.pending[3]
	}
	return n, nil
}
