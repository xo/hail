package lz4

import (
	"bytes"
	"testing"
)

// TestBlockWriter decodes single blocks that one BlockWriter made.
func TestBlockWriter(t *testing.T) {
	var w BlockWriter
	dst := make([]byte, 40000)
	for _, src := range [][]byte{
		nil, []byte("a"), bytes.Repeat([]byte("abcd"), 5000), bytes.Repeat([]byte("abcd"), 5000),
		[]byte("abcdabcdabcdabcdabcdabcd"), bytes.Repeat([]byte{0}, 32768),
	} {
		b := w.Append(nil, src)
		n, ok := DecodeBlock(dst, b)
		if !ok || !bytes.Equal(dst[:n], src) {
			t.Errorf("a block of %d bytes came back with %d, %v", len(src), n, ok)
		}
		if len(src) > 100 && len(b) > len(src)/10 {
			t.Errorf("a block of %d bytes has %d compressed", len(src), len(b))
		}
		if len(src) > 0 {
			if _, ok := DecodeBlock(dst[:len(src)-1], b); ok {
				t.Errorf("a block of %d bytes fits in less", len(src))
			}
		}
	}
}
