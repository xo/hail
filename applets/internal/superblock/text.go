package superblock

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// space holds the characters that end a label and do not belong to it.
const space = " \t\n\v\f\r"

// label returns the text of b up to its first NUL, without the spaces at its
// end.
func label(b []byte) string {
	b, _, _ = bytes.Cut(b, []byte{0})
	return strings.TrimRight(string(b), space)
}

// label16 returns the text of b in UTF-16, up to its first NUL and without
// the spaces at its end. unit reads one unit.
func label16(b []byte, unit func([]byte) uint16) string {
	u := make([]uint16, 0, len(b)/2)
	for ; len(b) >= 2; b = b[2:] {
		c := unit(b)
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	return strings.TrimRight(string(utf16.Decode(u)), space)
}

// latin1 returns the text of b, whose bytes are the characters U+0000 to
// U+00FF.
func latin1(b []byte) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c == 0 {
			break
		}
		out = utf8.AppendRune(out, rune(c))
	}
	return strings.TrimRight(string(out), space)
}

// uuid returns the UUID b of 16 bytes, or "" for one of zeros.
func uuid(b []byte) string {
	if len(b) != 16 || allZero(b) {
		return ""
	}
	return FormatUUID(b)
}

// FormatUUID returns the text of the UUID b of 16 bytes.
func FormatUUID(b []byte) string {
	s := hex.EncodeToString(b)
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

// guid returns the GUID b, whose first three parts are little endian, or ""
// for one of zeros.
func guid(b []byte) string {
	if len(b) != 16 || allZero(b) {
		return ""
	}
	return fmt.Sprintf("%08x-%04x-%04x-%x-%x", le.Uint32(b), le.Uint16(b[4:]), le.Uint16(b[6:]), b[8:10], b[10:16])
}

// serial returns the number of a volume of FAT or exFAT, or "" for 0.
func serial(n uint32) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%04X-%04X", n>>16, n&0xffff)
}
