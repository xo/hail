package compat

// This file ports make_expectrl_output_readable, in src/util.rs of
// brush-test-harness, which cleans what a shell wrote to a pseudo-terminal.
// brush first decodes the bytes as UTF-8 with String::from_utf8_lossy. Then
// strip_str of the crate strip-ansi-escapes 0.2.1 runs the parser of the
// crate vte 0.14.1 over the text. It keeps each character that the parser
// prints, and each line feed, and drops all else: escape sequences, carriage
// returns, tabs, backspaces and the other control characters.

import (
	"bytes"
	"unicode/utf8"
)

// Readable returns what a shell wrote to a pseudo-terminal, cleaned as the
// harness of brush cleans it.
func Readable(out []byte) []byte {
	var p vtParser
	p.advance(lossyUTF8(out))
	return p.out.Bytes()
}

// lossyUTF8 returns b with each bad sequence of UTF-8 replaced by U+FFFD, as
// String::from_utf8_lossy of Rust does. A bad sequence is the longest start
// of a valid sequence, or one byte. strings.ToValidUTF8 differs, because it
// gives one U+FFFD for a run of bad sequences.
func lossyUTF8(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	out := make([]byte, 0, len(b)+8)
	for len(b) > 0 {
		n, ok, _ := utf8Prefix(b)
		if ok {
			out = append(out, b[:n]...)
		} else {
			out = utf8.AppendRune(out, utf8.RuneError)
		}
		b = b[n:]
	}
	return out
}

// utf8Prefix returns the length n of the sequence of UTF-8 at the start of
// b, and ok when it is valid. When it is not, n is the length of the longest
// start of a valid sequence, at least 1, as Rust measures an error, and cut
// is true when the end of b cut that start short. The ranges come from table
// 3-7 of the Unicode standard.
func utf8Prefix(b []byte) (n int, ok, cut bool) {
	c := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xbf)
	switch {
	case c < 0x80:
		return 1, true, false
	case c >= 0xc2 && c <= 0xdf:
		need = 1
	case c == 0xe0:
		need, lo = 2, 0xa0
	case c >= 0xe1 && c <= 0xec, c == 0xee, c == 0xef:
		need = 2
	case c == 0xed:
		need, hi = 2, 0x9f
	case c == 0xf0:
		need, lo = 3, 0x90
	case c >= 0xf1 && c <= 0xf3:
		need = 3
	case c == 0xf4:
		need, hi = 3, 0x8f
	default:
		return 1, false, false
	}
	for i := 1; i <= need; i++ {
		if i >= len(b) {
			return i, false, true
		}
		if b[i] < lo || b[i] > hi {
			return i, false, false
		}
		// Only the second byte has a narrower range.
		lo, hi = 0x80, 0xbf
	}
	return need + 1, true, false
}

// vtState is a state of the parser of vte.
type vtState int

// The states of the parser of vte, in src/lib.rs of that crate.
const (
	vtGround vtState = iota
	vtEscape
	vtEscapeIntermediate
	vtCsiEntry
	vtCsiParam
	vtCsiIntermediate
	vtCsiIgnore
	vtDcsEntry
	vtDcsParam
	vtDcsIntermediate
	vtDcsPassthrough
	vtDcsIgnore
	vtOscString
	vtSosPmApcString
)

// vtParser is the parser of vte with the actions of strip-ansi-escapes: it
// writes each printed character, and a line feed for each executed line
// feed. The parameters and the intermediate bytes of a sequence are left
// out, because no action of strip-ansi-escapes reads them.
type vtParser struct {
	state vtState
	out   bytes.Buffer
}

// isC0 reports whether b is a control byte that most states execute. It
// leaves out CAN (0x18), SUB (0x1a) and ESC (0x1b), which every state
// handles itself.
func isC0(b byte) bool {
	return b <= 0x17 || b == 0x19 || (b >= 0x1c && b <= 0x1f)
}

// execute runs a control byte. strip-ansi-escapes keeps only a line feed.
func (p *vtParser) execute(b byte) {
	if b == '\n' {
		p.out.WriteByte('\n')
	}
}

// advance runs the parser over b, as Parser::advance does with all the text
// in one call. A character that the end of b cuts in two is dropped, as vte
// keeps it for a next call that never comes.
func (p *vtParser) advance(b []byte) {
	for len(b) > 0 {
		if p.state == vtGround {
			b = b[p.ground(b):]
			continue
		}
		p.step(b[0])
		b = b[1:]
	}
}

// ground handles text in the ground state up to the next ESC, as
// advance_ground does, and returns how many bytes it used.
func (p *vtParser) ground(b []byte) int {
	plain := bytes.IndexByte(b, 0x1b)
	if plain < 0 {
		plain = len(b)
	}
	if plain == 0 {
		p.state = vtEscape
		return 1
	}
	text := b[:plain]
	i := 0
	for i < len(text) {
		n, ok, cut := utf8Prefix(text[i:])
		switch {
		case ok:
			r, _ := utf8.DecodeRune(text[i : i+n])
			if r <= 0x1f || (r >= 0x80 && r <= 0x9f) {
				p.execute(byte(r))
			} else {
				p.out.Write(text[i : i+n])
			}
			i += n
		case !cut:
			// A bad sequence: a lone C1 byte is executed, and anything else
			// prints U+FFFD. vte then starts again after the bad bytes.
			if n == 1 && text[i] <= 0x9f {
				p.execute(text[i])
			} else {
				p.out.WriteRune(utf8.RuneError)
			}
			return i + n
		case plain < len(b):
			// A sequence that the ESC cuts short prints U+FFFD, and the
			// ESC starts an escape sequence.
			p.out.WriteRune(utf8.RuneError)
			p.state = vtEscape
			return plain + 1
		default:
			// A sequence that the end of the text cuts short waits for
			// more text, which never comes.
			return len(b)
		}
	}
	if plain < len(b) {
		p.state = vtEscape
		return plain + 1
	}
	return plain
}

// anywhere handles the bytes that act the same in most states.
func (p *vtParser) anywhere(b byte) {
	switch b {
	case 0x18, 0x1a:
		p.execute(b)
		p.state = vtGround
	case 0x1b:
		p.state = vtEscape
	}
}

// step handles one byte in a state other than the ground state, as
// change_state does.
func (p *vtParser) step(b byte) {
	switch p.state {
	case vtEscape:
		switch {
		case isC0(b):
			p.execute(b)
		case b >= 0x20 && b <= 0x2f:
			p.state = vtEscapeIntermediate
		case b == 0x50:
			p.state = vtDcsEntry
		case b == 0x58, b == 0x5e, b == 0x5f:
			p.state = vtSosPmApcString
		case b == 0x5b:
			p.state = vtCsiEntry
		case b == 0x5d:
			p.state = vtOscString
		case b >= 0x30 && b <= 0x7e:
			p.state = vtGround
		case b == 0x18, b == 0x1a:
			p.execute(b)
			p.state = vtGround
		}
		// ESC, DEL and the bytes from 0x80 leave the state as it is.
	case vtEscapeIntermediate:
		switch {
		case isC0(b):
			p.execute(b)
		case b >= 0x20 && b <= 0x2f, b == 0x7f:
		case b >= 0x30 && b <= 0x7e:
			p.state = vtGround
		default:
			p.anywhere(b)
		}
	case vtCsiEntry:
		switch {
		case isC0(b):
			p.execute(b)
		case b >= 0x20 && b <= 0x2f:
			p.state = vtCsiIntermediate
		case b >= 0x30 && b <= 0x3f:
			p.state = vtCsiParam
		case b >= 0x40 && b <= 0x7e:
			p.state = vtGround
		default:
			p.anywhere(b)
		}
	case vtCsiParam:
		switch {
		case isC0(b):
			p.execute(b)
		case b >= 0x20 && b <= 0x2f:
			p.state = vtCsiIntermediate
		case b >= 0x30 && b <= 0x3b, b == 0x7f:
		case b >= 0x3c && b <= 0x3f:
			p.state = vtCsiIgnore
		case b >= 0x40 && b <= 0x7e:
			p.state = vtGround
		default:
			p.anywhere(b)
		}
	case vtCsiIntermediate:
		switch {
		case isC0(b):
			p.execute(b)
		case b >= 0x20 && b <= 0x2f:
		case b >= 0x30 && b <= 0x3f:
			p.state = vtCsiIgnore
		case b >= 0x40 && b <= 0x7e:
			p.state = vtGround
		default:
			p.anywhere(b)
		}
	case vtCsiIgnore:
		switch {
		case isC0(b):
			p.execute(b)
		case b >= 0x20 && b <= 0x3f, b == 0x7f:
		case b >= 0x40 && b <= 0x7e:
			p.state = vtGround
		default:
			p.anywhere(b)
		}
	case vtDcsEntry:
		switch {
		case isC0(b), b == 0x7f:
		case b >= 0x20 && b <= 0x2f:
			p.state = vtDcsIntermediate
		case b >= 0x30 && b <= 0x3f:
			p.state = vtDcsParam
		case b >= 0x40 && b <= 0x7e:
			p.state = vtDcsPassthrough
		default:
			p.anywhere(b)
		}
	case vtDcsParam:
		switch {
		case isC0(b), b == 0x7f, b >= 0x30 && b <= 0x3b:
		case b >= 0x20 && b <= 0x2f:
			p.state = vtDcsIntermediate
		case b >= 0x3c && b <= 0x3f:
			p.state = vtDcsIgnore
		case b >= 0x40 && b <= 0x7e:
			p.state = vtDcsPassthrough
		default:
			p.anywhere(b)
		}
	case vtDcsIntermediate:
		switch {
		case isC0(b), b == 0x7f, b >= 0x20 && b <= 0x2f:
		case b >= 0x30 && b <= 0x3f:
			p.state = vtDcsIgnore
		case b >= 0x40 && b <= 0x7e:
			p.state = vtDcsPassthrough
		default:
			p.anywhere(b)
		}
	case vtDcsPassthrough:
		switch b {
		case 0x18, 0x1a:
			p.execute(b)
			p.state = vtGround
		case 0x1b:
			p.state = vtEscape
		case 0x9c:
			// The byte of ST in C1 ends the string, even inside a
			// character of UTF-8.
			p.state = vtGround
		}
	case vtOscString:
		switch b {
		case 0x07:
			p.state = vtGround
		case 0x18, 0x1a:
			p.execute(b)
			p.state = vtGround
		case 0x1b:
			p.state = vtEscape
		}
	case vtDcsIgnore, vtSosPmApcString:
		p.anywhere(b)
	}
}
