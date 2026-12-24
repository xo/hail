package gzip

import (
	"bytes"
	"testing"
)

// lzwWriter writes codes of the format of compress, in groups of 8.
type lzwWriter struct {
	out        bytes.Buffer
	size, bits int
	group      []byte
}

// code writes the code c.
func (l *lzwWriter) code(c int) {
	if l.bits == 0 {
		l.group = make([]byte, l.size)
	}
	for i := range l.size {
		l.group[l.bits/8] |= byte(c>>i&1) << (l.bits % 8)
		l.bits++
	}
	if l.bits == l.size*8 {
		l.out.Write(l.group)
		l.bits = 0
	}
}

// flush ends a group, at its full size unless it is the last.
func (l *lzwWriter) flush(last bool) {
	if l.bits > 0 && last {
		l.group = l.group[:(l.bits+7)/8]
	}
	if l.bits > 0 {
		l.out.Write(l.group)
	}
	l.bits = 0
}

// lzw compresses data in the format of compress, with codes of at most
// maxBits. It empties the table when it is full.
func lzw(data []byte, maxBits int) []byte {
	l := &lzwWriter{size: lzwBits}
	l.out.Write([]byte{0x1f, 0x9d, byte(maxBits) | lzwBlock})
	table := map[string]int{}
	free, reader := lzwClear+1, lzwClear+1
	// grow follows the table of the reader, which is one code late.
	grow := func() {
		if reader >= 1<<l.size && l.size < maxBits {
			l.flush(false)
			l.size++
		}
	}
	find := func(s []byte) (int, bool) {
		if len(s) == 1 {
			return int(s[0]), true
		}
		c, ok := table[string(s)]
		return c, ok
	}
	start, firstCode := 0, true
	for i := 1; i <= len(data); i++ {
		if i < len(data) {
			if _, ok := find(data[start : i+1]); ok {
				continue
			}
		}
		c, _ := find(data[start:i])
		grow()
		l.code(c)
		if !firstCode && reader < 1<<maxBits {
			reader++
		}
		firstCode = false
		if i < len(data) && free < 1<<maxBits {
			table[string(data[start:i+1])] = free
			free++
		} else if i < len(data) {
			grow()
			l.code(lzwClear)
			l.flush(false)
			l.size = lzwBits
			table = map[string]int{}
			// The first code after lzwClear makes an entry that no
			// code names.
			free, reader = lzwClear+1, lzwClear
		}
		start = i
	}
	l.flush(true)
	return l.out.Bytes()
}

// lzwInputs holds data for each path of the reader.
func lzwInputs() [][]byte {
	mixed := make([]byte, 0, 200000)
	x := uint32(1)
	for len(mixed) < cap(mixed) {
		x = x*1103515245 + 12345
		mixed = append(mixed, "abcdefgh"[x>>16&7], byte(x>>24))
	}
	return [][]byte{[]byte("a"), []byte("abababababab"), bytes.Repeat([]byte("a"), 5000), mixed[:3000], mixed}
}

// TestUnlzw reads what a small writer of the format of compress writes.
func TestUnlzw(t *testing.T) {
	for _, bits := range []int{10, 12, 16} {
		for i, data := range lzwInputs() {
			var out bytes.Buffer
			n, err := unlzw(&out, bytes.NewReader(lzw(data, bits)))
			if err != nil || n != int64(len(data)) || !bytes.Equal(out.Bytes(), data) {
				t.Errorf("%d bits, input %d: got %d bytes, %v, want %d", bits, i, out.Len(), err, len(data))
			}
		}
	}
}

// FuzzUnlzw reads random .Z files. A code gives at most the bytes of the
// table, so the length of the output has a bound.
func FuzzUnlzw(f *testing.F) {
	for _, data := range lzwInputs()[:4] {
		f.Add(lzw(data, 12))
	}
	f.Add([]byte("\x1f\x9d\x89\x00\x01\x02\x03"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1024 {
			return
		}
		var out bytes.Buffer
		n, err := unlzw(&out, bytes.NewReader(b))
		if n > int64(len(b)+1)<<lzwMaxBits {
			t.Errorf("%d bytes from %d, %v", n, len(b), err)
		}
	})
}
