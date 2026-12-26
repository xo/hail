package diff

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/xo/hail/regex"
)

// binarySpan is how much of a file diff reads to decide whether it is
// binary. A NUL byte in it makes the file binary, as in GNU diff, which
// looks at the first block that it reads.
const binarySpan = 4096

// text is the content of one file, split into lines.
type text struct {
	// lines holds each line without its newline.
	lines [][]byte
	// noNewline is true when the last line has no newline.
	noNewline bool
	// classes holds the class of each line. Two lines have the same
	// class when diff takes them as equal. raw holds the class of each
	// line as bytes, with its newline.
	classes, raw []int
}

// isBinary reports whether data looks binary.
func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), binarySpan)], 0) >= 0
}

// split splits data into lines. With stripCR, a carriage return before a
// newline goes away.
func split(data []byte, stripCR bool) *text {
	t := &text{lines: make([][]byte, 0, bytes.Count(data, []byte{'\n'})+1)}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			t.lines = append(t.lines, data)
			t.noNewline = true
			break
		}
		line := data[:i]
		if stripCR && len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		t.lines = append(t.lines, line)
		data = data[i+1:]
	}
	return t
}

// isSpace reports whether c is white space in the C locale.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// keyer turns a line into the key that decides its class, after the
// options that ignore case and white space.
type keyer struct {
	o *options
	b []byte
}

// whiteSpace reports whether an option ignores some white space, so that
// the missing newline at the end of a file does not count.
func (o *options) whiteSpace() bool {
	return o.ignoreAllSpace || o.ignoreSpaceChange || o.ignoreTrailingSpace
}

// key returns the key of line, in a buffer that the next call reuses.
// last is true for the last line of a file
// that has no newline. Such a line differs from the same line with a
// newline, unless an option ignores white space, or the format is one of
// ed, which cannot tell them apart.
func (k *keyer) key(line []byte, last bool) []byte {
	o := k.o
	b := k.b[:0]
	col := 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case o.ignoreAllSpace && isSpace(c):
			continue
		case o.ignoreSpaceChange && isSpace(c):
			for i+1 < len(line) && isSpace(line[i+1]) {
				i++
			}
			if i+1 < len(line) {
				b = append(b, ' ')
				col++
			}
			continue
		case o.ignoreTrailingSpace && isSpace(c) && trailing(line[i:]):
			i = len(line)
			continue
		case o.ignoreTabExpansion && c == '\t':
			n := o.tabsize - col%o.tabsize
			for range n {
				b = append(b, ' ')
			}
			col += n
			continue
		case o.ignoreTabExpansion && c == '\b':
			if col > 0 {
				col--
			}
			b = append(b, c)
			continue
		case o.ignoreTabExpansion && c == '\r':
			col = 0
			b = append(b, c)
			continue
		case o.ignoreCase && 'A' <= c && c <= 'Z':
			c += 'a' - 'A'
		}
		b = append(b, c)
		col++
	}
	if last && !o.whiteSpace() && o.format != formatEd && o.format != formatForwardEd {
		b = append(b, 0, '$')
	}
	k.b = b
	return b
}

// trailing reports whether s holds only white space.
func trailing(s []byte) bool {
	for _, c := range s {
		if !isSpace(c) {
			return false
		}
	}
	return true
}

// classify gives the lines of both texts their classes.
//
// Without an option that changes the key of a line, the key is the line
// itself, and the class of a line as bytes is its class, so one table
// gives both.
func classify(o *options, a, b *text) {
	k := &keyer{o: o}
	plain := !o.ignoreAllSpace && !o.ignoreSpaceChange && !o.ignoreTrailingSpace &&
		!o.ignoreTabExpansion && !o.ignoreCase
	marked := !o.whiteSpace() && o.format != formatEd && o.format != formatForwardEd
	n := len(a.lines) + len(b.lines)
	ids := newClasses(n)
	raws := ids
	if !plain || !marked {
		raws = newClasses(n)
	}
	for _, t := range []*text{a, b} {
		t.classes = make([]int, len(t.lines))
		t.raw = t.classes
		if raws != ids {
			t.raw = make([]int, len(t.lines))
		}
		for i, line := range t.lines {
			last := t.noNewline && i == len(t.lines)-1
			raw := line
			if last {
				raw = append(slices.Clip(line), 0, '$')
			}
			if raws != ids {
				t.raw[i] = raws.id(raw, true)
			}
			if plain {
				if marked {
					t.classes[i] = ids.id(raw, true)
				} else {
					t.classes[i] = ids.id(line, true)
				}
				continue
			}
			t.classes[i] = ids.id(k.key(line, last), false)
		}
	}
}

// classes gives each distinct key a number, from 0 up. It is a table of
// hashes with open addressing.
type classes struct {
	// seed changes the hash of each run, so that no input can be made
	// whose lines all fall in one place of the table.
	seed uint64
	// slots holds 1 plus the number of the key in each place, or 0 for
	// an empty place. Its length is a power of 2.
	slots []int32
	// keys and hashes hold each key and its hash, by number.
	keys   [][]byte
	hashes []uint64
}

// newClasses returns a table for about n keys.
func newClasses(n int) *classes {
	size := 16
	for size < 2*n && size < 1<<30 {
		size <<= 1
	}
	return &classes{seed: rand.Uint64(), slots: make([]int32, size)}
}

// id returns the number of key, and adds key when it is new. With kept,
// the table keeps key itself, which must not change after. Without it,
// the table keeps a copy.
func (c *classes) id(key []byte, kept bool) int {
	h := hash(c.seed, key)
	mask := uint64(len(c.slots) - 1)
	for i := h & mask; ; i = (i + 1) & mask {
		s := c.slots[i]
		if s == 0 {
			if 2*(len(c.keys)+1) > len(c.slots) {
				c.grow()
				return c.id(key, kept)
			}
			if !kept {
				key = bytes.Clone(key)
			}
			c.keys = append(c.keys, key)
			c.hashes = append(c.hashes, h)
			c.slots[i] = int32(len(c.keys))
			return len(c.keys) - 1
		}
		if c.hashes[s-1] == h && bytes.Equal(c.keys[s-1], key) {
			return int(s - 1)
		}
	}
}

// hash returns the hash of key with seed. hash/maphash would do, but
// TinyGo lacks it. Each step multiplies two words of 64 bits and folds
// the 128 bits of the product into 64.
func hash(seed uint64, key []byte) uint64 {
	const k1, k2 = 0xa0761d6478bd642f, 0xe7037ed1a0b428db
	h := seed ^ uint64(len(key))*k1
	for len(key) >= 8 {
		hi, lo := bits.Mul64(h^binary.LittleEndian.Uint64(key)^k1, k2)
		h = hi ^ lo
		key = key[8:]
	}
	var tail uint64
	for i, c := range key {
		tail |= uint64(c) << (8 * i)
	}
	hi, lo := bits.Mul64(h^tail^k2, k1)
	return hi ^ lo
}

// grow doubles the number of places.
func (c *classes) grow() {
	c.slots = make([]int32, 2*len(c.slots))
	mask := uint64(len(c.slots) - 1)
	for n, h := range c.hashes {
		i := h & mask
		for c.slots[i] != 0 {
			i = (i + 1) & mask
		}
		c.slots[i] = int32(n + 1)
	}
}

// ignorer decides whether a line can change without a report, for -B and
// -I.
type ignorer struct {
	blank bool
	re    *regex.Regexp
	o     *options
	// err is the error of a search that did not end.
	err error
}

// ignores reports whether the change of line can go without a report.
func (ig *ignorer) ignores(line []byte) bool {
	if ig.blank && ig.isBlank(line) {
		return true
	}
	if ig.re == nil || ig.err != nil {
		return false
	}
	match, err := ig.re.Match(string(line))
	ig.err = err
	return match
}

// isBlank reports whether line is empty, after the options that ignore
// white space.
func (ig *ignorer) isBlank(line []byte) bool {
	if len(line) == 0 {
		return true
	}
	if !ig.o.whiteSpace() {
		return false
	}
	return strings.TrimLeft(string(line), " \t\n\v\f\r") == ""
}
