/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2026 Michael Grant <mgrant@grant.org>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates image-decode.c of tmux (D107).

package image

import (
	"bytes"
	"compress/zlib"
	"io"
	"math"
	"strings"
)

// maxExpansion is how many bytes one byte of a deflate stream can give at most:
// two bits copy 258 bytes. A size over that is wrong before anything is read, so
// a small input cannot ask for much memory.
const maxExpansion = 258 * 4

const base64Digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// decodeBase64 decodes data as b64_pton does, after it adds the padding that is
// missing. Spaces can be anywhere, and a NUL ends the data. The result has at
// most limit bytes. encoding/base64 has other rules.
func decodeBase64(data []byte, limit uint64) (out []byte, ok bool) {
	padding := (4 - len(data)%4) % 4
	needed := uint64(len(data)+padding) / 4 * 3
	if padding == 3 || needed > limit || needed > math.MaxInt32 {
		return nil, false
	}
	next := func() byte {
		if len(data) > 0 {
			c := data[0]
			data = data[1:]
			return c
		}
		if padding > 0 {
			padding--
			return '='
		}
		return 0
	}

	out = make([]byte, 0, needed)
	var bits uint32
	digits := 0
	c := next()
	for ; c != 0 && c != '='; c = next() {
		if isSpace(c) {
			continue
		}
		v := strings.IndexByte(base64Digits, c)
		if v < 0 {
			return nil, false
		}
		bits = bits<<6 | uint32(v)
		digits++
		// The first of four digits is not a whole byte.
		switch digits % 4 {
		case 2:
			out = append(out, byte(bits>>4))
		case 3:
			out = append(out, byte(bits>>2))
		case 0:
			out = append(out, byte(bits))
		}
	}
	if c == 0 {
		return out, digits%4 == 0
	}

	c = next()
	switch digits % 4 {
	case 0, 1:
		return nil, false
	case 2:
		for isSpace(c) {
			c = next()
		}
		if c != '=' {
			return nil, false
		}
		c = next()
		if bits&0xf != 0 {
			return nil, false
		}
	case 3:
		if bits&3 != 0 {
			return nil, false
		}
	}
	for ; c != 0; c = next() {
		if !isSpace(c) {
			return nil, false
		}
	}
	return out, true
}

// inflate returns what the zlib stream in data gives. It must be size bytes.
// Bytes after the stream do not matter, as for uncompress.
func inflate(data []byte, size, limit uint64) []byte {
	if size == 0 || size > limit || uint64(len(data)) > limit || size > uint64(len(data))*maxExpansion {
		return nil
	}
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	out := make([]byte, size)
	if _, err = io.ReadFull(r, out); err != nil {
		return nil
	}
	// The end of the stream must follow, and its checksum must agree.
	if n, err := io.ReadFull(r, make([]byte, 1)); n != 0 || err != io.EOF {
		return nil
	}
	return out
}

// decodeRaw returns the pixels of data, which has 24 or 32 bits for each pixel.
// data is a zlib stream if compressed is set. It returns nil for a bad size.
func decodeRaw(data []byte, limit uint64, format, width, height uint32, compressed bool) []byte {
	if format != 24 && format != 32 {
		return nil
	}
	count := uint64(width) * uint64(height)
	if count == 0 || uint64(len(data)) > limit || count > limit/4 {
		return nil
	}
	size := count * uint64(format/8)
	if compressed {
		if data = inflate(data, size, limit); data == nil {
			return nil
		}
	} else if uint64(len(data)) != size {
		return nil
	}
	if format == 32 {
		if compressed {
			return data
		}
		return bytes.Clone(data)
	}
	out := make([]byte, count*4)
	for i := range count {
		copy(out[i*4:], data[i*3:i*3+3])
		out[i*4+3] = 255
	}
	return out
}

// decodePNG returns the pixels of a PNG. size is the length of the PNG if data is
// a zlib stream of one. It returns nil if the PNG is not good or is too large.
func decodePNG(data []byte, limit uint64, compressed bool, size uint32) (pixels []byte, width, height uint32) {
	if len(data) == 0 || uint64(len(data)) > limit {
		return nil, 0, 0
	}
	if compressed {
		if data = inflate(data, uint64(size), limit); data == nil {
			return nil, 0, 0
		}
	}
	return readPNG(data, limit)
}
