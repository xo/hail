package syntax

// This file ports src/tokenizer/char_reader.rs of brush-parser.

import (
	"bufio"
	"errors"
	"io"
	"unicode/utf8"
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

	// peeked holds the next item of rd, when hasPeeked is true. The item can
	// be the end of the input.
	peeked    charOption
	hasPeeked bool

	// taken holds the next item, when hasTaken is true. It is taken from rd
	// for a short time, to peek past it.
	taken    charResult
	hasTaken bool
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

// read reads one item from rd. A byte that does not start a valid UTF-8
// character gives an item with an error, as the reader of brush does.
func (cr *charReader) read() charOption {
	c, size, err := cr.rd.ReadRune()
	switch {
	case errors.Is(err, io.EOF):
		return charOption{}
	case err != nil:
		return charOption{res: charResult{err: err}, ok: true}
	case c == utf8.RuneError && size == 1:
		return charOption{res: charResult{err: errInvalidUTF8}, ok: true}
	}
	return charOption{res: charResult{c: c}, ok: true}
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
