package diff

import "strings"

// color names a part of the output that --color colors.
type color int

// The parts of the output that --color colors.
const (
	colorNone color = iota
	colorHeader
	colorHunk
	colorDelete
	colorAdd
)

// palette holds the escape sequences of --color, which --palette changes.
type palette struct {
	// codes holds the code of each part, by color.
	codes [colorAdd + 1]string
	// left and right go around a code, and reset is the code that ends a
	// color.
	left, right, reset string
}

// defaultPalette returns the colors of diff without --palette.
func defaultPalette() *palette {
	return &palette{
		codes: [...]string{colorHeader: "1", colorHunk: "36", colorDelete: "31", colorAdd: "32"},
		left:  "\x1b[",
		right: "m",
		reset: "0",
	}
}

// start returns the escape that starts the color c under --color, or "".
func (o *options) start(c color) string {
	if !o.paint || c == colorNone {
		return ""
	}
	return o.pal.left + o.pal.codes[c] + o.pal.right
}

// end returns the escape that ends the color c under --color, or "".
func (o *options) end(c color) string {
	if !o.paint || c == colorNone {
		return ""
	}
	return o.pal.left + o.pal.reset + o.pal.right
}

// colors starts the output of the differences of two files. It reads
// --palette before the first output in color, as diff does, so that a bad
// palette gives no message when nothing is in color. A bad palette turns
// the colors off for those two files. The files after them take the
// colors of the entries before the bad one.
func (d *differ) colors() {
	o := d.o
	if !o.color {
		return
	}
	o.paint = true
	if o.pal != nil {
		return
	}
	pal, bad, ok := parsePalette(o.palette)
	o.pal = pal
	if !ok {
		if bad != "" {
			d.inv.Errorf("unrecognized prefix: %s", bad)
		}
		d.inv.Errorf("unparsable value for --palette")
		o.paint = false
	}
}

// parsePalette reads the value s of --palette over the default colors.
// On an error, pal holds the entries before the bad one.
// It is a list of entries separated by colons. An entry is a key of two
// letters, =, and a value, or an entry of ls of the form *NAME=VALUE,
// which diff reads and ignores. The keys are hd, ad, de and ln for the
// header, the added lines, the deleted lines and the lines of a hunk, rs
// for the code that ends a color, lc and rc for the text around a code,
// and ec, which diff reads and does not use. A value takes the escapes of
// dircolors(1). It returns the key that is not known, or whose value does
// not parse, and false when s does not parse.
func parsePalette(s string) (pal *palette, bad string, ok bool) {
	pal = defaultPalette()
	for {
		switch {
		case s == "":
			return pal, "", true
		case s[0] == ':':
			s = s[1:]
			continue
		case s[0] == '*':
			var rest string
			if _, rest, ok = funky(s[1:], true); !ok || rest == "" || rest[0] != '=' {
				return pal, "", false
			}
			if _, s, ok = funky(rest[1:], false); !ok {
				return pal, "", false
			}
			continue
		}
		if len(s) < 3 || s[2] != '=' {
			return pal, "", false
		}
		key := s[:2]
		var dst *string
		switch key {
		case "hd":
			dst = &pal.codes[colorHeader]
		case "ad":
			dst = &pal.codes[colorAdd]
		case "de":
			dst = &pal.codes[colorDelete]
		case "ln":
			dst = &pal.codes[colorHunk]
		case "rs":
			dst = &pal.reset
		case "lc":
			dst = &pal.left
		case "rc":
			dst = &pal.right
		case "ec":
			dst = new(string)
		}
		v, rest, vok := funky(s[3:], false)
		if dst == nil || !vok {
			return pal, key, false
		}
		*dst, s = v, rest
	}
}

// funky reads a value of --palette from the start of s, up to a colon or
// the end, or an equals sign when equals is true, and returns it and the
// rest of s from that colon or sign. A value takes the escapes of
// dircolors(1): a backslash before a letter, one to three octal digits or
// x and hex digits, and a caret before a character for a control
// character. It returns false for a backslash or a caret at the end, and
// for a caret before a character that has no control character. A caret
// before ? gives DEL and then the ?.
func funky(s string, equals bool) (string, string, bool) {
	var b strings.Builder
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ':' || equals && c == '=':
			return b.String(), s[i:], true
		case c == '\\':
			i++
			if i == len(s) {
				return "", "", false
			}
			c = s[i]
			switch {
			case c >= '0' && c <= '7':
				n := c - '0'
				for i++; i < len(s) && s[i] >= '0' && s[i] <= '7'; i++ {
					n = n<<3 + s[i] - '0'
				}
				b.WriteByte(n)
				continue
			case c == 'x':
				var n byte
				for i++; i < len(s) && hexDigit(s[i]) >= 0; i++ {
					n = n<<4 + byte(hexDigit(s[i]))
				}
				b.WriteByte(n)
				continue
			}
			if j := strings.IndexByte("abefnrtv?_", c); j >= 0 {
				c = "\a\b\x1b\f\n\r\t\v\x7f "[j]
			}
			b.WriteByte(c)
		case c == '^':
			i++
			if i == len(s) {
				return "", "", false
			}
			switch c = s[i]; {
			case c >= '@' && c <= '~':
				b.WriteByte(c & 0o37)
			case c == '?':
				// diff writes DEL, and then reads the ? again as a
				// character of its own.
				b.WriteByte(0x7f)
				continue
			default:
				return "", "", false
			}
		default:
			b.WriteByte(c)
		}
		i++
	}
	return b.String(), "", true
}

// hexDigit returns the value of the hex digit c, or -1.
func hexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
