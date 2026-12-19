// Copyright 2015, Joe Tsai. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE.md file.

// hail: this file is common.go of the package internal of dsnet. It keeps
// only what the writer uses. The names start with a lower case letter,
// MoveToFront is byteMoveToFront, and its method Decode is gone with the
// reader.

package bzip2w

var (
	// identityLUT returns the input key itself.
	identityLUT = func() (lut [256]byte) {
		for i := range lut {
			lut[i] = uint8(i)
		}
		return lut
	}()

	// reverseLUT returns the input key with its bits reversed.
	reverseLUT = func() (lut [256]byte) {
		for i := range lut {
			b := uint8(i)
			b = (b&0xaa)>>1 | (b&0x55)<<1
			b = (b&0xcc)>>2 | (b&0x33)<<2
			b = (b&0xf0)>>4 | (b&0x0f)<<4
			lut[i] = b
		}
		return lut
	}()
)

// reverseUint32 reverses all bits of v.
func reverseUint32(v uint32) (x uint32) {
	x |= uint32(reverseLUT[byte(v>>0)]) << 24
	x |= uint32(reverseLUT[byte(v>>8)]) << 16
	x |= uint32(reverseLUT[byte(v>>16)]) << 8
	x |= uint32(reverseLUT[byte(v>>24)]) << 0
	return x
}

// reverseUint32N reverses the lower n bits of v.
func reverseUint32N(v uint32, n uint) (x uint32) {
	return reverseUint32(v << (32 - n))
}

// byteMoveToFront is a data structure that allows for more efficient
// move-to-front transformations. This specific implementation assumes that
// the alphabet is densely packed within 0..255.
type byteMoveToFront struct {
	dict [256]uint8 // Mapping from indexes to values
	tail int        // Number of tail bytes that are already ordered
}

func (m *byteMoveToFront) Encode(vals []uint8) {
	copy(m.dict[:], identityLUT[:256-m.tail]) // Reset dict to be identity

	var max int
	for i, val := range vals {
		var idx uint8 // Reverse lookup idx in dict
		for di, dv := range m.dict {
			if dv == val {
				idx = uint8(di)
				break
			}
		}
		vals[i] = idx

		max |= int(idx)
		copy(m.dict[1:], m.dict[:idx])
		m.dict[0] = val
	}
	m.tail = 256 - max - 1
}
