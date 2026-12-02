package syntax

// This file ports src/tokenizer/char_reader.rs of brush-parser.

import (
	"bufio"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/xo/hail/pattern"
)

// errInvalidUTF8 is the error of a read that finds bytes that are not UTF-8.
var errInvalidUTF8 = errors.New("invalid UTF-8")

// charResult is one item that a charReader reads: a character, or the error
// of a read that did not give one.
type charResult struct {
	c   rune
	err error
}

// charOption is an item that can be absent. ok is false at the end of the
// input.
type charOption struct {
	res charResult
	ok  bool
}

// charReader reads the characters of the input of the tokenizer. It can peek
// two characters ahead, so that the tokenizer can see whether a backslash
// starts a line continuation.
//
// It copies the reader of brush, which is a peekable iterator with one more
// item held: peeked is the item of the peekable iterator, and taken is the
// item taken from it to peek past it.
type charReader struct {
	rd io.RuneReader
	// big5 reads the characters of Big5 with the bytes of rd, and not
	// the characters of UTF-8, when rd can read bytes.
	big5 bool

	// peeked holds the next item of rd, when hasPeeked is true. The item can
	// be the end of the input.
	peeked    charOption
	hasPeeked bool

	// taken holds the next item, when hasTaken is true. It is taken from rd
	// for a short time, to peek past it.
	taken    charResult
	hasTaken bool

	// ahead holds the items that peekAt read from rd past the peeked item,
	// in order. read gives them before it reads rd again. brush has no
	// such field.
	ahead []charOption
}

// newCharReader returns a charReader that reads r. It reads r through a
// bufio.Reader, unless r can already read runes.
func newCharReader(r io.Reader) *charReader {
	rr, ok := r.(io.RuneReader)
	if !ok {
		rr = bufio.NewReader(r)
	}
	return &charReader{rd: rr}
}

// read reads one item: the first item that ahead holds, or one from rd. A
// byte that does not start a valid character gives the rune of rawChar,
// as bash takes any byte. brush gives an item with an error.
func (cr *charReader) read() charOption {
	if len(cr.ahead) > 0 {
		item := cr.ahead[0]
		cr.ahead = cr.ahead[1:]
		return item
	}
	return cr.readRune()
}

// readRune reads one item from rd, past the items that ahead holds.
func (cr *charReader) readRune() charOption {
	if br, ok := cr.rd.(io.ByteScanner); ok && cr.big5 {
		return cr.readBig5(br)
	}
	c, size, err := cr.rd.ReadRune()
	switch {
	case errors.Is(err, io.EOF):
		return charOption{}
	case err != nil:
		return charOption{res: charResult{err: err}, ok: true}
	case c == utf8.RuneError && size == 1:
		// bufio.Reader and strings.Reader give back the byte.
		rs, ok := cr.rd.(io.RuneScanner)
		br, ok2 := cr.rd.(io.ByteReader)
		if !ok || !ok2 || rs.UnreadRune() != nil {
			return charOption{res: charResult{err: errInvalidUTF8}, ok: true}
		}
		b, err := br.ReadByte()
		if err != nil {
			return charOption{res: charResult{err: errInvalidUTF8}, ok: true}
		}
		c = rawChar(b)
	}
	return charOption{res: charResult{c: c}, ok: true}
}

// readBig5 reads one character of Big5 from br, as read does.
func (cr *charReader) readBig5(br io.ByteScanner) charOption {
	b, err := br.ReadByte()
	switch {
	case errors.Is(err, io.EOF):
		return charOption{}
	case err != nil:
		return charOption{res: charResult{err: err}, ok: true}
	case b < utf8.RuneSelf:
		return charOption{res: charResult{c: rune(b)}, ok: true}
	}
	if b >= 0xa1 && b <= 0xf9 {
		if t, err := br.ReadByte(); err == nil {
			if _, size := pattern.DecodeRune(string([]byte{b, t}), pattern.Big5); size == 2 {
				return charOption{res: charResult{c: big5Char(b, t)}, ok: true}
			}
			_ = br.UnreadByte()
		}
	}
	return charOption{res: charResult{c: rawChar(b)}, ok: true}
}

// iterNext returns the next item of the peekable iterator.
func (cr *charReader) iterNext() charOption {
	if cr.hasPeeked {
		cr.hasPeeked = false
		return cr.peeked
	}
	return cr.read()
}

// iterPeek returns the next item of the peekable iterator, and keeps it.
func (cr *charReader) iterPeek() charOption {
	if !cr.hasPeeked {
		cr.peeked = cr.read()
		cr.hasPeeked = true
	}
	return cr.peeked
}

// peek returns the next item, and does not consume it.
func (cr *charReader) peek() charOption {
	if cr.hasTaken {
		return charOption{res: cr.taken, ok: true}
	}
	return cr.iterPeek()
}

// peekSecond returns the item after the next one, and consumes neither.
func (cr *charReader) peekSecond() charOption {
	if !cr.hasTaken {
		next := cr.iterNext()
		if !next.ok {
			return charOption{}
		}
		cr.taken, cr.hasTaken = next.res, true
	}
	return cr.iterPeek()
}

// next returns the next item, and consumes it.
func (cr *charReader) next() charOption {
	if cr.hasTaken {
		cr.hasTaken = false
		return charOption{res: cr.taken, ok: true}
	}
	return cr.iterNext()
}

// peekAt returns the item i places after the next one, and consumes
// nothing. peekAt(0) is peek. brush has no such method.
func (cr *charReader) peekAt(i int) charOption {
	if cr.hasTaken {
		if i == 0 {
			return charOption{res: cr.taken, ok: true}
		}
		i--
	}
	first := cr.iterPeek()
	if i == 0 || !first.ok {
		return first
	}
	i--
	for len(cr.ahead) <= i {
		if n := len(cr.ahead); n > 0 && !cr.ahead[n-1].ok {
			return charOption{}
		}
		cr.ahead = append(cr.ahead, cr.readRune())
	}
	return cr.ahead[i]
}
