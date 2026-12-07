package basenc

import (
	"encoding/base32"
	"encoding/base64"
	"math/big"
	"strings"
)

// encoding is one alphabet of basenc. An encoding reads its input in
// blocks of block bytes, or whole when whole is set, and decodes its text
// in quanta of quantum characters.
type encoding struct {
	// name is the name of the flag of basenc, such as "base64".
	name string
	// usage is the text of the flag in the help.
	usage string

	// block is the number of bytes that encode as a unit.
	block int
	// exact is true when the input must be a whole number of blocks.
	exact bool
	// encode appends the text of src to dst. src holds whole blocks,
	// except at the end of the input.
	encode func(dst, src []byte) []byte

	// quantum is the number of characters that decode as a unit.
	quantum int
	// pad is true when the text ends with '=' to fill its last quantum.
	pad bool
	// alphabet holds the characters of the text, without '='.
	alphabet string
	// decode appends the bytes of the quantum q to dst. It reports false
	// when q does not decode, after it appends the bytes that came before
	// the fault.
	decode func(dst, q []byte) ([]byte, bool)

	// whole and unwhole encode and decode a whole input, for base58.
	whole   func(src []byte) []byte
	unwhole func(text []byte) ([]byte, bool)
}

// keep reports whether -i keeps the character c.
func (e *encoding) keep(c byte) bool {
	return e.pad && c == '=' || strings.IndexByte(e.alphabet, c) >= 0
}

// The alphabets.
const (
	alphaBase64    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	alphaBase64URL = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	alphaBase32    = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	alphaBase32Hex = "0123456789ABCDEFGHIJKLMNOPQRSTUV"
	alphaBase16    = "0123456789ABCDEFabcdef"
	alphaBase58    = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	alphaZ85       = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ.-:+=^!/*?&<>()[]{}@%$#"
)

var base64Std = encoding{
	name: "base64", usage: "the alphabet of base64, RFC 4648 section 4",
	block: 3, encode: base64Encoder(base64.StdEncoding),
	quantum: 4, pad: true, alphabet: alphaBase64, decode: decode64(alphaBase64),
}

var base64URL = encoding{
	name: "base64url", usage: "the alphabet of base64 that is safe in names of files and URLs, RFC 4648 section 5",
	block: 3, encode: base64Encoder(base64.URLEncoding),
	quantum: 4, pad: true, alphabet: alphaBase64URL, decode: decode64(alphaBase64URL),
}

var base58 = encoding{
	name: "base58", usage: "the alphabet of base58, without characters that look alike",
	alphabet: alphaBase58, whole: encode58, unwhole: decode58,
}

var base32Std = encoding{
	name: "base32", usage: "the alphabet of base32, RFC 4648 section 6",
	block: 5, encode: base32Encoder(base32.StdEncoding),
	quantum: 8, pad: true, alphabet: alphaBase32, decode: decode32(alphaBase32),
}

var base32Hex = encoding{
	name: "base32hex", usage: "the extended hex alphabet of base32, RFC 4648 section 7",
	block: 5, encode: base32Encoder(base32.HexEncoding),
	quantum: 8, pad: true, alphabet: alphaBase32Hex, decode: decode32(alphaBase32Hex),
}

var base16 = encoding{
	name: "base16", usage: "hexadecimal, RFC 4648 section 8",
	block: 1, encode: encode16,
	quantum: 2, alphabet: alphaBase16, decode: decode16,
}

var base2MSB = encoding{
	name: "base2msbf", usage: "a string of bits, the most significant bit first",
	block: 1, encode: func(dst, src []byte) []byte { return encode2(dst, src, true) },
	quantum: 8, alphabet: "01", decode: func(dst, q []byte) ([]byte, bool) { return decode2(dst, q, true) },
}

var base2LSB = encoding{
	name: "base2lsbf", usage: "a string of bits, the least significant bit first",
	block: 1, encode: func(dst, src []byte) []byte { return encode2(dst, src, false) },
	quantum: 8, alphabet: "01", decode: func(dst, q []byte) ([]byte, bool) { return decode2(dst, q, false) },
}

var z85 = encoding{
	name: "z85", usage: "the Z85 alphabet of ZeroMQ, like ascii85; the input of an encoding is a multiple of 4 bytes, and of a decoding a multiple of 5 characters",
	block: 4, exact: true, encode: encodeZ85,
	quantum: 5, alphabet: alphaZ85, decode: decodeZ85,
}

// base64Encoder returns the encoder of the encoding e.
func base64Encoder(e *base64.Encoding) func(dst, src []byte) []byte {
	return func(dst, src []byte) []byte {
		return e.AppendEncode(dst, src)
	}
}

// base32Encoder returns the encoder of the encoding e.
func base32Encoder(e *base32.Encoding) func(dst, src []byte) []byte {
	return func(dst, src []byte) []byte {
		return e.AppendEncode(dst, src)
	}
}

// value returns the value of the character c in the alphabet alpha, or -1.
func value(alpha string, c byte) int {
	return strings.IndexByte(alpha, c)
}

// values returns the value of each byte in the alphabet alpha, or -1, as
// value gives it, so that a decoder finds a value without a search.
func values(alpha string) *[256]int8 {
	t := new([256]int8)
	for c := range t {
		t[c] = int8(value(alpha, byte(c)))
	}
	return t
}

// decode64 returns the decoder of a quantum of base64 in the alphabet
// alpha. A quantum that ends in padding must leave its unused bits zero.
func decode64(alpha string) func(dst, q []byte) ([]byte, bool) {
	tab := values(alpha)
	return func(dst, q []byte) ([]byte, bool) {
		if len(q) < 2 {
			return dst, false
		}
		v0, v1 := int(tab[q[0]]), int(tab[q[1]])
		if v0 < 0 || v1 < 0 {
			return dst, false
		}
		dst = append(dst, byte(v0<<2|v1>>4))
		if len(q) == 2 {
			return dst, false
		}
		if q[2] == '=' {
			return dst, len(q) == 4 && q[3] == '=' && v1&0xf == 0
		}
		v2 := int(tab[q[2]])
		if v2 < 0 {
			return dst, false
		}
		dst = append(dst, byte(v1<<4|v2>>2))
		if len(q) == 3 {
			return dst, false
		}
		if q[3] == '=' {
			return dst, v2&3 == 0
		}
		v3 := int(tab[q[3]])
		if v3 < 0 {
			return dst, false
		}
		return append(dst, byte(v2<<6|v3)), true
	}
}

// padded reports whether q is all padding.
func padded(q []byte) bool {
	for _, c := range q {
		if c != '=' {
			return false
		}
	}
	return true
}

// decode32 returns the decoder of a quantum of base32 in the alphabet
// alpha. A quantum that ends in padding must leave its unused bits zero.
func decode32(alpha string) func(dst, q []byte) ([]byte, bool) {
	tab := values(alpha)
	return func(dst, q []byte) ([]byte, bool) {
		if len(q) < 8 {
			return dst, false
		}
		// The values are read first, and not in closures, which TinyGo
		// would put on the heap for each quantum. A value below 0 is a
		// byte outside the alphabet, such as the padding.
		var v [8]int
		for i := range v {
			v[i] = int(tab[q[i]])
		}
		if v[0] < 0 || v[1] < 0 {
			return dst, false
		}
		dst = append(dst, byte(v[0]<<3|v[1]>>2))
		if q[2] == '=' {
			return dst, padded(q[2:]) && v[1]&3 == 0
		}
		if v[2] < 0 || v[3] < 0 {
			return dst, false
		}
		dst = append(dst, byte(v[1]<<6|v[2]<<1|v[3]>>4))
		if q[4] == '=' {
			return dst, padded(q[4:]) && v[3]&0xf == 0
		}
		if v[4] < 0 {
			return dst, false
		}
		dst = append(dst, byte(v[3]<<4|v[4]>>1))
		if q[5] == '=' {
			return dst, padded(q[5:]) && v[4]&1 == 0
		}
		if v[5] < 0 || v[6] < 0 {
			return dst, false
		}
		dst = append(dst, byte(v[4]<<7|v[5]<<2|v[6]>>3))
		if q[7] == '=' {
			return dst, v[6]&7 == 0
		}
		if v[7] < 0 {
			return dst, false
		}
		return append(dst, byte(v[6]<<5|v[7])), true
	}
}

// encode16 appends src in upper case hexadecimal to dst.
func encode16(dst, src []byte) []byte {
	const digits = "0123456789ABCDEF"
	for _, b := range src {
		dst = append(dst, digits[b>>4], digits[b&0xf])
	}
	return dst
}

// hexValue returns the value of the hexadecimal digit c, in either case,
// or -1.
func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

// decode16 decodes a pair of hexadecimal digits.
func decode16(dst, q []byte) ([]byte, bool) {
	if len(q) != 2 {
		return dst, false
	}
	h, l := hexValue(q[0]), hexValue(q[1])
	if h < 0 || l < 0 {
		return dst, false
	}
	return append(dst, byte(h<<4|l)), true
}

// encode2 appends each byte of src as 8 bits to dst, the most significant
// bit first when msb is true.
func encode2(dst, src []byte, msb bool) []byte {
	for _, b := range src {
		for i := range 8 {
			bit := b >> (7 - i) & 1
			if !msb {
				bit = b >> i & 1
			}
			dst = append(dst, '0'+bit)
		}
	}
	return dst
}

// decode2 decodes 8 bits, the most significant bit first when msb is true.
func decode2(dst, q []byte, msb bool) ([]byte, bool) {
	if len(q) != 8 {
		return dst, false
	}
	var b byte
	for i, c := range q {
		if c != '0' && c != '1' {
			return dst, false
		}
		if msb {
			b |= (c - '0') << (7 - i)
		} else {
			b |= (c - '0') << i
		}
	}
	return append(dst, b), true
}

// encodeZ85 appends src, a multiple of 4 bytes, in Z85 to dst.
func encodeZ85(dst, src []byte) []byte {
	for ; len(src) >= 4; src = src[4:] {
		v := uint32(src[0])<<24 | uint32(src[1])<<16 | uint32(src[2])<<8 | uint32(src[3])
		var c [5]byte
		for i := 4; i >= 0; i-- {
			c[i] = alphaZ85[v%85]
			v /= 85
		}
		dst = append(dst, c[:]...)
	}
	return dst
}

// decodeZ85 decodes 5 characters of Z85 into 4 bytes.
func decodeZ85(dst, q []byte) ([]byte, bool) {
	if len(q) != 5 {
		return dst, false
	}
	var v uint64
	for _, c := range q {
		d := value(alphaZ85, c)
		if d < 0 {
			return dst, false
		}
		v = v*85 + uint64(d)
	}
	if v > 0xffffffff {
		return dst, false
	}
	return append(dst, byte(v>>24), byte(v>>16), byte(v>>8), byte(v)), true
}

// encode58 returns src in base58. Each zero byte at the start becomes a 1.
func encode58(src []byte) []byte {
	zeros := 0
	for zeros < len(src) && src[zeros] == 0 {
		zeros++
	}
	n := new(big.Int).SetBytes(src[zeros:])
	var digits []byte
	radix := big.NewInt(58)
	mod := new(big.Int)
	for n.Sign() > 0 {
		n.DivMod(n, radix, mod)
		digits = append(digits, alphaBase58[mod.Int64()])
	}
	out := make([]byte, 0, zeros+len(digits))
	for range zeros {
		out = append(out, '1')
	}
	for i := len(digits) - 1; i >= 0; i-- {
		out = append(out, digits[i])
	}
	return out
}

// decode58 decodes the base58 text text.
func decode58(text []byte) ([]byte, bool) {
	zeros := 0
	for zeros < len(text) && text[zeros] == '1' {
		zeros++
	}
	n := new(big.Int)
	radix := big.NewInt(58)
	d := new(big.Int)
	for _, c := range text[zeros:] {
		v := value(alphaBase58, c)
		if v < 0 {
			return nil, false
		}
		n.Mul(n, radix)
		n.Add(n, d.SetInt64(int64(v)))
	}
	out := make([]byte, zeros, zeros+len(text))
	return append(out, n.Bytes()...), true
}
