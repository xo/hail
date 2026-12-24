package gzip

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// This file reads the format of the program compress, the .Z files, which
// gzip decompresses too. The format is LZW with codes that grow from 9 bits
// up to a limit that the header gives.

const (
	// lzwBits is the size of the first codes, and lzwMaxBits the largest
	// size of a code.
	lzwBits    = 9
	lzwMaxBits = 16
	// lzwClear is the code that empties the table, in a file with
	// lzwBlock in the third byte of its header.
	lzwClear = 256
	lzwBlock = 0x80
)

var (
	// errCorrupt is the error of a code that is not in the table.
	errCorrupt = errors.New("corrupt input")
)

// bitsError is the error of codes of more than lzwMaxBits.
type bitsError int

// Error satisfies the error interface.
func (e bitsError) Error() string {
	return fmt.Sprintf("compressed with %d bits, can only handle %d bits", int(e), lzwMaxBits)
}

// lzwReader reads the codes of a .Z file. The writer puts out codes in
// groups of 8, so that a change of the size of the codes starts on a new
// group, and the rest of the group before it has no meaning.
type lzwReader struct {
	r    io.Reader
	size int
	// group holds the codes of a group, bits their count of bits, and
	// next the first bit of the next code.
	group      [lzwMaxBits]byte
	bits, next int
}

// resize changes the size of the codes to n bits, from the next group on.
func (l *lzwReader) resize(n int) {
	l.size, l.bits, l.next = n, 0, 0
}

// code returns the next code, and io.EOF at the end. A part of a code at
// the end of the file has no meaning.
func (l *lzwReader) code() (int, error) {
	if l.next+l.size > l.bits {
		n, err := io.ReadFull(l.r, l.group[:l.size])
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, err
		}
		if l.bits, l.next = n*8, 0; l.size > l.bits {
			return 0, io.EOF
		}
	}
	code := 0
	for i := range l.size {
		at := l.next + i
		code |= int(l.group[at/8]>>(at%8)&1) << i
	}
	l.next += l.size
	return code, nil
}

// unlzw writes the data of the .Z file in to w, and returns its length. The
// 2 bytes of the magic number are the first bytes of in.
func unlzw(w io.Writer, in io.Reader) (int64, error) {
	var h [3]byte
	if _, err := io.ReadFull(in, h[:]); err != nil {
		return 0, io.ErrUnexpectedEOF
	}
	maxBits, block := int(h[2]&0x1f), h[2]&lzwBlock != 0
	if maxBits > lzwMaxBits {
		return 0, bitsError(maxBits)
	}
	maxBits = max(maxBits, lzwBits)
	// Entry i of the table is the text of prefix[i], and then suffix[i].
	prefix, suffix := make([]uint16, 1<<maxBits), make([]byte, 1<<maxBits)
	for i := range lzwClear {
		suffix[i] = byte(i)
	}
	free := lzwClear
	if block {
		free++
	}
	out := bufio.NewWriterSize(w, 32*1024)
	codes := &lzwReader{r: in}
	codes.resize(lzwBits)
	// text holds the text of a code, from its end. In a good file an
	// entry is one byte longer than its prefix, so the table bounds the
	// length. After lzwClear, a bad file can make a loop of entries.
	text := make([]byte, 0, 1<<maxBits)
	old, first, total := -1, byte(0), int64(0)
	for {
		// compress and gzip go from 9 bits to 10 even when the limit is
		// 9, so that such a file is good only while the table has room.
		if free >= 1<<codes.size && (codes.size < maxBits || codes.size == lzwBits) {
			codes.resize(codes.size + 1)
		}
		code, err := codes.code()
		if errors.Is(err, io.EOF) {
			return total, out.Flush()
		}
		if err != nil {
			return total, err
		}
		if old < 0 {
			if code >= lzwClear {
				return total, errCorrupt
			}
			old, first = code, byte(code)
			total++
			if err := out.WriteByte(first); err != nil {
				return total, err
			}
			continue
		}
		if code == lzwClear && block {
			// The entry that the next code makes is the one of
			// lzwClear, which no code names.
			free = lzwClear
			codes.resize(lzwBits)
			continue
		}
		at := code
		text = text[:0]
		if code >= free {
			// The code names the entry that it makes.
			if code > free {
				_ = out.Flush()
				return total, errCorrupt
			}
			text = append(text, first)
			at = old
		}
		for at >= lzwClear {
			if len(text) == 1<<maxBits {
				_ = out.Flush()
				return total, errCorrupt
			}
			text = append(text, suffix[at])
			at = int(prefix[at])
		}
		first = byte(at)
		text = append(text, first)
		for i := len(text) - 1; i >= 0; i-- {
			if err := out.WriteByte(text[i]); err != nil {
				return total, err
			}
		}
		total += int64(len(text))
		if free < 1<<maxBits {
			prefix[free], suffix[free] = uint16(old), first
			free++
		}
		old = code
	}
}
