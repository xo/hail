// Package idlist packs a list of the names of devices, such as pci.ids, for the
// copy that hail carries (D125). internal/cmd/deviceids packs, and lspci and
// lsusb unpack.
//
// gzip compresses these parts, one after the other:
//
//   - The length of the numbers and the length of the names, as uvarints.
//   - The numbers. Each line of a vendor, a device or a card has a byte for its
//     level, which is 0, 1 or 2, and then its number. A card has two numbers, its
//     vendor and its own.
//   - The names of these lines, each with a line feed.
//   - The rest of the list, such as the classes, as its text.
//
// A number is a uvarint. It is the difference to the last number of the same
// kind, modulo 65536. The count starts from 0 again below another number. The
// numbers and the names compress better apart from each other than in the text.
package idlist

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// maxText bounds the size of a list. pci.ids has some 1.7 megabytes.
const maxText = 64 << 20

var (
	// errPacked is the error for data that Pack did not write.
	errPacked = errors.New("the packed list is broken")
	// errLine is the error for a text that Pack cannot take.
	errLine = errors.New("not a line of a list")
)

// counters holds the last number of a vendor, of a device, of the vendor of a
// card and of a card.
type counters [4]uint16

// set makes n the last number of the kind i.
func (c *counters) set(i int, n uint16) {
	if c[i] != n {
		clear(c[i+1:])
	}
	c[i] = n
}

// Unpack returns the text of the list that data holds.
func Unpack(data string) (string, error) {
	z, err := gzip.NewReader(strings.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("reading a packed list: %w", err)
	}
	var raw strings.Builder
	raw.Grow(5 * len(data))
	if _, err := io.Copy(&raw, io.LimitReader(z, maxText)); err != nil {
		return "", fmt.Errorf("reading a packed list: %w", err)
	}
	r := reader{numbers: raw.String()}
	numbers, names := r.uvarint(), r.uvarint()
	size := uint64(len(r.numbers))
	if r.bad || numbers > size || names > size-numbers {
		return "", errPacked
	}
	body := r.numbers[numbers:]
	r.numbers, r.names = r.numbers[:numbers], body[:names]
	r.text = make([]byte, 0, 3*raw.Len()/2)
	for r.numbers != "" && !r.bad {
		r.line()
	}
	if r.bad || r.names != "" {
		return "", errPacked
	}
	return string(append(r.text, body[names:]...)), nil
}

// reader unpacks the lines of the vendors, the devices and the cards.
type reader struct {
	// numbers and names hold what is left of the two parts.
	numbers, names string
	last           counters
	text           []byte
	// bad tells that a part is broken.
	bad bool
}

// line unpacks the next line.
func (r *reader) line() {
	level := r.numbers[0]
	r.numbers = r.numbers[1:]
	name, rest, ok := strings.Cut(r.names, "\n")
	if level > 2 || !ok {
		r.bad = true
		return
	}
	r.names = rest
	r.text = append(r.text, "\t\t"[:level]...)
	r.number(int(level))
	if level == 2 {
		r.text = append(r.text, ' ')
		r.number(3)
	}
	r.text = append(r.text, "  "...)
	r.text = append(r.text, name...)
	r.text = append(r.text, '\n')
}

// number unpacks a number of the kind i, and writes its four digits.
func (r *reader) number(i int) {
	const digits = "0123456789abcdef"
	n := r.last[i] + uint16(r.uvarint())
	r.last.set(i, n)
	r.text = append(r.text, digits[n>>12], digits[n>>8&15], digits[n>>4&15], digits[n&15])
}

// uvarint reads a uvarint from the numbers.
func (r *reader) uvarint() uint64 {
	var v uint64
	for i := range min(len(r.numbers), binary.MaxVarintLen32) {
		b := r.numbers[i]
		v |= uint64(b&0x7f) << (7 * i)
		if b < 0x80 {
			r.numbers = r.numbers[i+1:]
			return v
		}
	}
	r.bad = true
	return 0
}

// Pack packs the list text. The text holds no comment and no empty line. The
// vendors come first. Then come the other parts, from the first line that starts
// with neither a tab nor a number of four digits. The same text gives the same
// data with the same release of Go.
func Pack(text string) ([]byte, error) {
	var numbers, names []byte
	var last counters
	rest := text
	for rest != "" {
		line, after, ok := strings.Cut(rest, "\n")
		key := strings.TrimLeft(line, "\t")
		level := len(line) - len(key)
		key, name, named := strings.Cut(key, "  ")
		words := strings.Split(key, " ")
		if level == 0 && !isNumber(words[0]) {
			break
		}
		if !ok || !named || level > 2 || len(words) != 1+level/2 {
			return nil, fmt.Errorf("%w: %q", errLine, line)
		}
		numbers = append(numbers, byte(level))
		for i, word := range words {
			if !isNumber(word) {
				return nil, fmt.Errorf("%w: %q", errLine, line)
			}
			n, err := strconv.ParseUint(word, 16, 16)
			if err != nil {
				return nil, fmt.Errorf("packing %q: %w", line, err)
			}
			numbers = binary.AppendUvarint(numbers, uint64(uint16(n)-last[level+i]))
			last.set(level+i, uint16(n))
		}
		names = append(append(names, name...), '\n')
		rest = after
	}
	head := binary.AppendUvarint(nil, uint64(len(numbers)))
	head = binary.AppendUvarint(head, uint64(len(names)))
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("packing a list: %w", err)
	}
	for _, part := range [][]byte{head, numbers, names, []byte(rest)} {
		if _, err := w.Write(part); err != nil {
			return nil, fmt.Errorf("packing a list: %w", err)
		}
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("packing a list: %w", err)
	}
	return b.Bytes(), nil
}

// isNumber reports whether s is a number as the lists write it, with four digits
// of base 16 in lower case.
func isNumber(s string) bool {
	return len(s) == 4 && strings.Trim(s, "0123456789abcdef") == ""
}
