package term

import (
	"unicode/utf16"
	"unicode/utf8"
)

// keyRecord is what the console of Windows says about a key
// (KEY_EVENT_RECORD).
type keyRecord struct {
	down    bool
	repeat  uint16
	virtual uint16
	unit    uint16 // of UTF-16
	control uint32
}

const (
	virtualMenu  = 0x12
	virtualSpace = 0x20
	virtualTwo   = 0x32

	// controlPressed has a bit for each of the two Ctrl keys, and altPressed
	// one for each of the two Alt keys.
	controlPressed = 0x8 | 0x4
	altPressed     = 0x2 | 0x1
)

// keyReader turns keys into the bytes that a terminal of Unix sends. The
// console makes the sequences for keys such as an arrow, one unit at a time.
type keyReader struct{ high uint16 }

func (r *keyReader) add(b []byte, k keyRecord) []byte {
	switch {
	case k.down && k.unit == 0:
		// Ctrl-Space and Ctrl-@ have no character of their own.
		if k.control&controlPressed == 0 || k.control&altPressed != 0 || k.virtual != virtualSpace && k.virtual != virtualTwo {
			return b
		}
	case !k.down && (k.virtual != virtualMenu || k.unit == 0):
		// Only Alt with digits gives its character when the key goes up.
		return b
	}
	for range max(k.repeat, 1) {
		b = r.unit(b, k.unit)
	}
	return b
}

func (r *keyReader) unit(b []byte, u uint16) []byte {
	high := r.high
	r.high = 0
	c := rune(u)
	switch {
	case high != 0:
		if c = utf16.DecodeRune(rune(high), rune(u)); c != utf8.RuneError {
			return utf8.AppendRune(b, c)
		}
		return r.unit(utf8.AppendRune(b, utf8.RuneError), u)
	case u >= 0xd800 && u < 0xdc00:
		r.high = u // the other half comes next
		return b
	}
	return utf8.AppendRune(b, c)
}
