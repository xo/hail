package rsync

import (
	"hash"
	"io"
)

// This file holds the search for the blocks of the receiver in the file of
// the sender.

// blockSums holds the checksums of the blocks of the file that the receiver
// has.
type blockSums struct {
	count, block, strong, rest int32
	weak                       []uint32
	sums                       []byte
	// size is the number of bytes that the blocks cover.
	size int64

	// head finds the first block of a value of the rolling checksum, and
	// next the one after it.
	head []int32
	next []int32
	mask uint32
}

// maxStrong is the longest strong checksum of a block.
const maxStrong = 64

// readSumHead reads the four numbers before the checksums.
func readSumHead(c *conn) *blockSums {
	h := &blockSums{count: c.readInt(), block: c.readInt(), strong: c.readInt(), rest: c.readInt()}
	switch {
	case h.count < 0:
		failf(exitProtocol, "Invalid checksum count %d", h.count)
	case h.block < 0 || h.block > maxBlock || h.count > 0 && h.block == 0:
		failf(exitProtocol, "Invalid block length %d", h.block)
	case h.strong < 0 || h.strong > maxStrong:
		failf(exitProtocol, "Invalid checksum length %d", h.strong)
	case h.rest < 0 || h.rest > h.block:
		failf(exitProtocol, "Invalid remainder length %d", h.rest)
	}
	h.size = int64(h.count) * int64(h.block)
	if h.rest != 0 {
		h.size -= int64(h.block - h.rest)
	}
	return h
}

func (h *blockSums) writeHead(c *conn) {
	c.writeInt(h.count)
	c.writeInt(h.block)
	c.writeInt(h.strong)
	c.writeInt(h.rest)
}

// length returns the size of the block i.
func (h *blockSums) length(i int32) int32 {
	if i == h.count-1 && h.rest != 0 {
		return h.rest
	}
	return h.block
}

// read reads the checksums. The memory grows with what arrives, and not with
// the number that the other side names.
func (h *blockSums) read(c *conn, most int) {
	if int(h.strong) > most {
		failf(exitProtocol, "Invalid checksum length %d", h.strong)
	}
	room := min(int(h.count), 1<<14)
	h.weak, h.sums = make([]uint32, 0, room), make([]byte, 0, room*int(h.strong))
	var b [maxStrong]byte
	for range h.count {
		h.weak = append(h.weak, uint32(c.readInt()))
		c.readFull(b[:h.strong])
		h.sums = append(h.sums, b[:h.strong]...)
	}
}

// index makes the table of the rolling checksums.
func (h *blockSums) index() {
	size := 1 << 10
	for size < 2*len(h.weak) && size < 1<<26 {
		size <<= 1
	}
	h.head, h.next, h.mask = make([]int32, size), make([]int32, len(h.weak)), uint32(size-1)
	for i := range h.head {
		h.head[i] = -1
	}
	for i := len(h.weak) - 1; i >= 0; i-- {
		k := slot(h.weak[i]) & h.mask
		h.next[i] = h.head[k]
		h.head[k] = int32(i)
	}
}

// slot spreads the bits of a rolling checksum.
func slot(v uint32) uint32 {
	v *= 0x9E3779B1
	return v ^ v>>15
}

// window is the part of the file that is in memory.
type window struct {
	r    io.Reader
	hash hash.Hash
	buf  []byte
	// off is the place of buf[0] in the file, and left the rest of the
	// file that is not read.
	off, left int64
	// failed is the error of a read. The rest of the file is then zeros,
	// and the checksum of the file is wrong on purpose.
	failed error
	// after is called with the number of bytes that are read.
	after func(n int64)
}

// load reads more data and keeps the bytes from the place keep on.
func (w *window) load(keep int64) {
	if n := int(keep - w.off); n > 0 {
		w.buf = w.buf[:copy(w.buf, w.buf[n:])]
		w.off = keep
	}
	n := int(min(w.left, int64(cap(w.buf)-len(w.buf))))
	p := w.buf[len(w.buf) : len(w.buf)+n]
	if w.failed == nil {
		if m, err := io.ReadFull(w.r, p); err != nil {
			w.failed = err
			clear(p[m:])
		}
	} else {
		clear(p)
	}
	_, _ = w.hash.Write(p)
	w.buf = w.buf[:len(w.buf)+n]
	w.left -= int64(n)
	w.after(w.off + int64(len(w.buf)))
}

// windowSize is the data that a search holds beside one block.
const windowSize = 256 << 10

// newWindow returns the window of size bytes of r.
func newWindow(r io.Reader, h hash.Hash, size int64, block int32) *window {
	return &window{r: r, hash: h, left: size, buf: make([]byte, 0, int(min(size, windowSize+3*int64(block)))), after: func(int64) {}}
}

// sendWhole sends all of the window as data.
func (w *window) sendWhole(out tokenWriter, idle func()) {
	for w.left > 0 {
		w.load(w.off + int64(len(w.buf)))
		out.literal(w.buf)
		idle()
	}
}

// matchStats counts what a search does.
type matchStats struct {
	literal, matched           int64
	matches, hits, falseAlarms int64
}

// search sends the file of size bytes in w as blocks of h and as data. strong
// hashes a block. When inPlace is true, the receiver writes over the blocks,
// so only a block that it did not reach yet counts.
func (w *window) search(h *blockSums, size int64, strong func(dst, p []byte) []byte, inPlace bool, out tokenWriter, st *matchStats) {
	var (
		off, last int64
		want      int32
		sum       [maxStrong]byte
		// shortest is the size of the smallest block.
		shortest = int64(h.length(h.count - 1))
		block    = int64(h.block)
	)
	flush := func(to int64) {
		if to > last {
			out.literal(w.buf[last-w.off : to-w.off])
			st.literal += to - last
			last = to
		}
	}
	need := func(to int64) {
		if to = min(to, size); to > w.off+int64(len(w.buf)) {
			if off-last >= chunk {
				flush(off)
			}
			w.load(last)
		}
	}
	need(block)
	roll := newRolling(w.buf[:min(block, size)])
	for size-off >= shortest {
		n := min(block, size-off)
		// The usual case is a run of bytes in which no block starts.
		if n == block && off+n < size {
			need(off + n + 1)
			at := int(off - w.off)
			b := w.buf[at:]
			steps := min(len(b)-int(n), chunk)
			a, s := roll.a, roll.b
			i := 0
			head, mask, width := h.head, h.mask, uint32(n)
			tail := b[n:]
			for ; i < steps; i++ {
				if head[slot(a&0xffff|s<<16)&mask] >= 0 {
					break
				}
				gone := uint32(int8(b[i]))
				a += uint32(int8(tail[i])) - gone
				s += a - width*gone
			}
			roll.a, roll.b = a, s
			off += int64(i)
			if i == steps {
				if off-last >= chunk {
					flush(off)
				}
				continue
			}
		}
		at := off - w.off
		p := w.buf[at : at+n]
		found := int32(-1)
		v := roll.sum()
		var have []byte
		try := func(i int32) bool {
			if h.weak[i] != v || int64(h.length(i)) != n || inPlace && int64(i)*block < off {
				return false
			}
			if have == nil {
				have = strong(sum[:0], p)
				st.hits++
			}
			k := int(i) * int(h.strong)
			if string(h.sums[k:k+int(h.strong)]) == string(have[:h.strong]) {
				return true
			}
			st.falseAlarms++
			return false
		}
		// The block after the last one comes first, so that a file that
		// did not change gives one run.
		if want < h.count && try(want) {
			found = want
		} else {
			tries := 0
			for i := h.head[slot(v)&h.mask]; i >= 0 && tries < maxTries; i = h.next[i] {
				tries++
				if i != want && try(i) {
					found = i
					break
				}
			}
		}
		if found >= 0 {
			flush(off)
			out.block(found, p)
			st.matched += n
			st.matches++
			off += n
			last, want = off, found+1
			need(off + block)
			roll = newRolling(w.buf[off-w.off : off-w.off+min(block, size-off)])
			continue
		}
		gone := uint32(int8(p[0]))
		roll.a -= gone
		roll.b -= uint32(n) * gone
		if off+n < size {
			need(off + n + 1)
			roll.a += uint32(int8(w.buf[off+n-w.off]))
			roll.b += roll.a
		}
		off++
	}
	for last < size {
		off = last
		need(last + chunk)
		flush(min(size, w.off+int64(len(w.buf))))
	}
}

// maxTries is the number of blocks with one rolling checksum that a search
// compares at one place. A file with many equal blocks has long chains.
const maxTries = 64
