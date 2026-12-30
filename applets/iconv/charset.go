package iconv

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// fault says why a decoder gave no character.
type fault int

const (
	// faultNone says that there is a character.
	faultNone fault = iota
	// faultShort says that the bytes end inside of a character.
	faultShort
	// faultIllegal says that the bytes are not a character.
	faultIllegal
)

// decoder reads the characters of a character set. decode returns the first
// character of p, which is not empty, and the number of its bytes. With
// faultIllegal, n is the number of bytes to leave out. r is negative for bytes
// that are valid and give no character, such as a byte order mark.
type decoder interface {
	decode(p []byte) (r rune, n int, f fault)
}

// encoder writes the characters of a character set. encode appends r to dst.
// It returns false when the set does not have the character.
type encoder interface {
	encode(dst []byte, r rune) ([]byte, bool)
}

// charset is a character set.
type charset struct {
	names    string
	newInput func() decoder
	// newOutput returns an encoder, for a new output.
	newOutput func() encoder
}

// unicodeSets holds the sets that can write every character of Unicode, or
// each of the first 65536 of them.
//
// A set whose name has no order of its bytes reads the byte order mark, and
// takes the little order without one. It writes the mark and the little order.
// UCS-4 has the big order and UCS-2 the little order, both without a mark.
// These are the answers of iconv of glibc on a machine of the little order,
// and hail gives them on every machine.
var unicodeSets = []charset{
	{"UTF-8 UTF8 ISO-10646/UTF8 ISO-10646/UTF-8 ISO-IR-193 CP1208",
		func() decoder { return utf8Set{} }, func() encoder { return utf8Set{} }},
	wide("UTF-16 UTF16", 2, binary.LittleEndian, true, true),
	wide("UTF-16LE UTF16LE", 2, binary.LittleEndian, true, false),
	wide("UTF-16BE UTF16BE", 2, binary.BigEndian, true, false),
	wide("UTF-32 UTF32", 4, binary.LittleEndian, true, true),
	wide("UTF-32LE UTF32LE UCS-4LE UCS4LE WCHAR_T INTERNAL", 4, binary.LittleEndian, true, false),
	wide("UTF-32BE UTF32BE UCS-4 UCS4 UCS-4BE UCS4BE ISO-10646 10646-1:1993 10646-1:1993/UCS4 ISO-10646/UCS4 OSF00010104 OSF00010105 OSF00010106", 4, binary.BigEndian, true, false),
	wide("UCS-2 UCS2 UCS-2LE UCS2LE UNICODELITTLE ISO-10646/UCS2 OSF00010100 OSF00010101 OSF00010102", 2, binary.LittleEndian, false, false),
	wide("UCS-2BE UCS2BE UNICODEBIG", 2, binary.BigEndian, false, false),
	wide("UNICODE CSUNICODE", 2, binary.LittleEndian, false, true),
	{"ASCII US-ASCII US ANSI_X3.4-1968 ANSI_X3.4-1986 ANSI_X3.4 ISO-IR-6 ISO646-US ISO_646.IRV:1991 646 IBM367 CP367 CSASCII",
		func() decoder { return asciiSet{} }, func() encoder { return asciiSet{} }},
}

// missing holds names of the character sets of East Asia, which need large
// tables. hail knows the names only to say why it does not have them.
const missing = " EUC-JP EUCJP EUC-JP-MS CP932 IBM943 SHIFT-JIS SHIFT_JIS SJIS MS_KANJI WINDOWS-31J ISO-2022-JP ISO2022JP" +
	" EUC-KR EUCKR CP949 UHC JOHAB ISO-2022-KR EUC-CN EUCCN GB2312 GBK GB18030 CP936 WINDOWS-936 ISO-2022-CN HZ" +
	" BIG5 BIG-5 BIG5-HKSCS BIG5HKSCS CP950 CP1361 EUC-TW EUCTW "

// find returns the character set name. The case of the letters does not count.
func find(name string) (charset, bool) {
	name = " " + strings.ToUpper(name) + " "
	if len(name) == 2 || strings.Contains(name[1:len(name)-1], " ") {
		return charset{}, false
	}
	for _, c := range unicodeSets {
		if strings.Contains(" "+c.names+" ", name) {
			return c, true
		}
	}
	for i := range tables {
		if t := &tables[i]; strings.Contains(" "+t.names+" ", name) {
			return charset{t.names,
				func() decoder { return newByteDecoder(t) }, func() encoder { return newByteEncoder(t) }}, true
		}
	}
	return charset{}, false
}

// allNames returns the names of the sets, in their order.
func allNames() []string {
	var names []string
	for _, c := range unicodeSets {
		names = append(names, strings.Fields(c.names)...)
	}
	for _, t := range tables {
		names = append(names, strings.Fields(t.names)...)
	}
	return names
}

// utf8Set is UTF-8.
type utf8Set struct{}

func (utf8Set) decode(p []byte) (rune, int, fault) {
	r, n := utf8.DecodeRune(p)
	switch {
	case r != utf8.RuneError || n > 1:
		return r, n, faultNone
	case !utf8.FullRune(p):
		return 0, 0, faultShort
	}
	// Leave out the bytes that belong to the first one.
	size := 1
	switch c := p[0]; {
	case c >= 0xf0 && c < 0xf8:
		size = 4
	case c >= 0xe0 && c < 0xf0:
		size = 3
	case c >= 0xc0 && c < 0xe0:
		size = 2
	}
	n = 1
	for n < size && n < len(p) && p[n]&0xc0 == 0x80 {
		n++
	}
	return 0, n, faultIllegal
}

func (utf8Set) encode(dst []byte, r rune) ([]byte, bool) {
	return utf8.AppendRune(dst, r), true
}

// asciiSet is ASCII.
type asciiSet struct{}

func (asciiSet) decode(p []byte) (rune, int, fault) {
	if p[0] >= utf8.RuneSelf {
		return 0, 1, faultIllegal
	}
	return rune(p[0]), 1, faultNone
}

func (asciiSet) encode(dst []byte, r rune) ([]byte, bool) {
	if r >= utf8.RuneSelf {
		return dst, false
	}
	return append(dst, byte(r)), true
}

// byteOrder is an order of bytes that can read and append numbers.
type byteOrder interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

// wideSet is a set whose characters are numbers of size bytes.
type wideSet struct {
	order byteOrder
	size  int
	// pairs is true for a set of two bytes that writes a character over
	// U+FFFF as two numbers.
	pairs bool
	// mark is true while the set has to read or write the byte order mark.
	mark bool
}

// wide returns a set of numbers of size bytes.
func wide(names string, size int, order byteOrder, pairs, mark bool) charset {
	return charset{names,
		func() decoder { return &wideSet{order, size, pairs, mark} },
		func() encoder { return &wideSet{order, size, pairs, mark} }}
}

const byteOrderMark = 0xfeff

func (w *wideSet) decode(p []byte) (rune, int, fault) {
	if len(p) < w.size {
		return 0, 0, faultShort
	}
	if w.mark {
		w.mark = false
		switch {
		case w.number(p, binary.LittleEndian) == byteOrderMark:
			w.order = binary.LittleEndian
			return -1, w.size, faultNone
		case w.number(p, binary.BigEndian) == byteOrderMark:
			w.order = binary.BigEndian
			return -1, w.size, faultNone
		}
	}
	c := w.number(p, w.order)
	switch {
	case c < 0xd800 || c >= 0xe000 && c <= utf8.MaxRune:
		return rune(c), w.size, faultNone
	case w.size == 4 || !w.pairs || c >= 0xdc00:
		return 0, w.size, faultIllegal
	case len(p) < 4:
		return 0, 0, faultShort
	}
	low := w.number(p[2:], w.order)
	if low < 0xdc00 || low >= 0xe000 {
		return 0, 2, faultIllegal
	}
	return rune((c-0xd800)<<10+(low-0xdc00)) + 0x10000, 4, faultNone
}

// number returns the first number of p.
func (w *wideSet) number(p []byte, order binary.ByteOrder) uint32 {
	if w.size == 2 {
		return uint32(order.Uint16(p))
	}
	return order.Uint32(p)
}

func (w *wideSet) encode(dst []byte, r rune) ([]byte, bool) {
	if r > 0xffff && w.size == 2 && !w.pairs {
		return dst, false
	}
	if w.mark {
		w.mark = false
		dst = w.put(dst, byteOrderMark)
	}
	if r > 0xffff && w.size == 2 {
		r -= 0x10000
		return w.put(w.put(dst, 0xd800+uint32(r>>10)), 0xdc00+uint32(r&0x3ff)), true
	}
	return w.put(dst, uint32(r)), true
}

// put appends the number c to dst.
func (w *wideSet) put(dst []byte, c uint32) []byte {
	if w.size == 2 {
		return w.order.AppendUint16(dst, uint16(c))
	}
	return w.order.AppendUint32(dst, c)
}

// runes returns the characters of the 256 bytes of t.
func (t *table) runes() (list [256]rune) {
	i := 256 - utf8.RuneCountInString(t.high)
	for c := range i {
		list[c] = rune(c)
	}
	for _, r := range t.high {
		list[i] = r
		i++
	}
	return list
}

// byteDecoder reads a set of one byte.
type byteDecoder [256]rune

func newByteDecoder(t *table) *byteDecoder {
	d := byteDecoder(t.runes())
	return &d
}

func (d *byteDecoder) decode(p []byte) (rune, int, fault) {
	r := d[p[0]]
	if r == utf8.RuneError {
		return 0, 1, faultIllegal
	}
	return r, 1, faultNone
}

// byteEncoder writes a set of one byte.
type byteEncoder map[rune]byte

func newByteEncoder(t *table) byteEncoder {
	e := make(byteEncoder, 256)
	for c, r := range t.runes() {
		if _, ok := e[r]; !ok && r != utf8.RuneError {
			e[r] = byte(c)
		}
	}
	return e
}

func (e byteEncoder) encode(dst []byte, r rune) ([]byte, bool) {
	if c, ok := e[r]; ok {
		return append(dst, c), true
	}
	if r < utf8.RuneSelf {
		return dst, false
	}
	// CP1255 and CP1258 write some characters as a letter and a mark after
	// it.
	parts := []rune(norm.NFD.String(string(r)))
	if len(parts) < 2 {
		return dst, false
	}
	last := len(parts) - 1
	letter := []rune(norm.NFC.String(string(parts[:last])))
	if len(letter) != 1 {
		return dst, false
	}
	a, ok1 := e[letter[0]]
	b, ok2 := e[parts[last]]
	if !ok1 || !ok2 {
		return dst, false
	}
	return append(dst, a, b), true
}
