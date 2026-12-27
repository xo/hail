package lzo

import (
	"encoding/binary"
	"errors"
)

// ErrCorrupt says that a block is not a good stream of LZO1X, or that it
// does not give the number of bytes that its header names.
var ErrCorrupt = errors.New("compressed data violation")

// A block of LZO1X is a row of instructions. Each one copies a match, a run
// of bytes that is in the output already, or a run of literals, bytes that
// follow in the block. The first bits of an instruction say what it is:
//
//	1LLDDDSS H           5 to 8 bytes from up to 2048 back
//	01LDDDSS H           3 or 4 bytes from up to 2048 back
//	001LLLLL ... D D     from up to 16384 back
//	0001HLLL ... D D     from 16385 to 49151 back
//	0000LLLL ...         4 literals or more, after a match with no literals
//	0000DDSS H           2 bytes from up to 1024 back, after 1 to 3 literals
//	0000DDSS H           3 bytes from 2049 to 3072 back, after 4 or more
//
// The two bits S give the number of literals after a match. A block ends with
// a match of the fourth kind whose distance is 16384. Its length and its bits S
// have no meaning.
const (
	// near is the largest distance of an instruction of two bytes.
	near = 2048
	// middle is the largest distance of the third kind of a match.
	middle = 16384
	// maxDistance is the largest distance of a match.
	maxDistance = middle + 1<<15 - 1
	// pairs is the largest distance of a match of two bytes.
	pairs = 1024
	// farther is the largest distance of a match of three bytes that takes
	// two bytes, and that is not near.
	farther = near + 1024
	// firstRun is what the first byte of a block adds to a number of
	// literals, when the block starts with them.
	firstRun = 17
	// maxFirstRun is the largest number of literals in the first byte.
	maxFirstRun = 255 - firstRun
	// manyLiterals is the state after 4 literals or more.
	manyLiterals = 4
)

// Decompress decodes the block src into dst, whose length is the number of
// bytes that src must give. It reads no byte outside of src, and writes none
// outside of dst.
func Decompress(dst, src []byte) error {
	i, o := 0, 0
	// state is the number of literals that the last instruction copied, up
	// to manyLiterals.
	state := 0
	if len(src) > 0 && src[0] > firstRun {
		n := int(src[0]) - firstRun
		if n > len(src)-1 || n > len(dst) {
			return ErrCorrupt
		}
		copy(dst, src[1:1+n])
		i, o, state = 1+n, n, min(n, manyLiterals)
	}
	for i < len(src) {
		c := int(src[i])
		i++
		var n, dist int
		switch {
		case c >= 64:
			if i >= len(src) {
				return ErrCorrupt
			}
			n = c>>5 + 1
			dist = int(src[i])<<3 + c>>2&7 + 1
			i++
			state = c & 3
		case c >= 16:
			bits := 31
			if c < 32 {
				bits = 7
			}
			if n = c & bits; n == 0 {
				n, i = length(src, i, bits, len(dst))
			}
			n += 2
			if len(src)-i < 2 {
				return ErrCorrupt
			}
			v := int(binary.LittleEndian.Uint16(src[i:]))
			i += 2
			dist = v>>2 + 1
			if c < 32 {
				dist += middle - 1 + c&8<<11
				if dist == middle {
					if i != len(src) || o != len(dst) {
						return ErrCorrupt
					}
					return nil
				}
			}
			state = v & 3
		case state == 0:
			if n = c; n == 0 {
				n, i = length(src, i, 15, len(dst))
			}
			n += 3
			if n > len(src)-i || n > len(dst)-o {
				return ErrCorrupt
			}
			copy(dst[o:], src[i:i+n])
			i += n
			o += n
			state = manyLiterals
			continue
		default:
			if i >= len(src) {
				return ErrCorrupt
			}
			n = 2
			dist = int(src[i])<<2 + c>>2 + 1
			i++
			if state == manyLiterals {
				n, dist = 3, dist+near
			}
			state = c & 3
		}
		if dist > o || n > len(dst)-o {
			return ErrCorrupt
		}
		if dist >= 8 && n <= 16 && len(dst)-o >= 16 {
			// The copies of 8 bytes write more than the match, and the next
			// instruction writes over that.
			from := dst[o-dist : o-dist+16]
			to := dst[o : o+16]
			binary.LittleEndian.PutUint64(to, binary.LittleEndian.Uint64(from))
			binary.LittleEndian.PutUint64(to[8:], binary.LittleEndian.Uint64(from[8:]))
			o += n
		} else {
			// A match can overlap what it writes. Each copy doubles the
			// bytes that repeat.
			from, stop := o-dist, o+n
			for o < stop {
				o += copy(dst[o:stop], dst[from:o])
			}
		}
		switch {
		case state == 0:
		case len(src)-i >= 4 && len(dst)-o >= 4:
			binary.LittleEndian.PutUint32(dst[o:], binary.LittleEndian.Uint32(src[i:]))
			i += state
			o += state
		case state > len(src)-i || state > len(dst)-o:
			return ErrCorrupt
		default:
			copy(dst[o:], src[i:i+state])
			i += state
			o += state
		}
	}
	return ErrCorrupt
}

// length reads a length that starts at src[i], and adds it to n. Each byte of
// zero stands for 255, and another byte ends the length. It does not count
// above limit, because the callers refuse such a length and a sum must fit an
// int. The caller also finds the end of src.
func length(src []byte, i, n, limit int) (int, int) {
	for i < len(src) {
		c := int(src[i])
		i++
		if c != 0 {
			return n + c, i
		}
		if n <= limit {
			n += 255
		}
	}
	return n, i
}
