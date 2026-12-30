package lz4

// BlockWriter compresses single blocks that no frame holds, as rsync sends
// them. The zero value is ready to use.
type BlockWriter struct {
	m    *matcher
	base uint32
}

// Append adds the block of src to dst and returns it. A block that does not
// compress is a little larger than src.
func (w *BlockWriter) Append(dst, src []byte) []byte {
	if w.m == nil {
		w.m = newMatcher(1)
	}
	dst = w.m.encodeBlock(dst, src, 0, w.base)
	w.base += uint32(len(src))
	return dst
}

// DecodeBlock decodes the single block src into dst, and returns the number
// of bytes. ok is false for a damaged block, and for one that does not fit.
func DecodeBlock(dst, src []byte) (n int, ok bool) {
	return decodeBlock(dst, 0, src)
}
