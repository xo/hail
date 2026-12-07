package xxd

// The colors of -R. xxd colors each byte of the normal dump, and the same
// byte in the text column, by its kind. A run of bytes of one color in a
// group, or in the text column, shares one escape sequence. A short last
// line has a run of red spaces in its padding, as xxd writes it.

// The colors, as the numbers of their escape sequences.
const (
	colorNone   = 0
	colorRed    = '1'
	colorGreen  = '2'
	colorYellow = '3'
	colorBlue   = '4'
	colorWhite  = '7'
)

// byteColor returns the color of the byte c: white for 0, blue for 0xff,
// yellow for a tab, a newline and a carriage return, green for a printable
// character, and red for any other byte. With -E the characters are those
// of EBCDIC.
func (d *dumper) byteColor(c byte) byte {
	switch {
	case c == 0:
		return colorWhite
	case c == 0xff:
		return colorBlue
	case d.o.ebcdic && (c == 0x05 || c == 0x25 || c == 0x0d):
		return colorYellow
	case d.o.ebcdic && (ebcdic[c] != '.' || c == 0x4b):
		return colorGreen
	case d.o.ebcdic:
		return colorRed
	case c == '\t' || c == '\n' || c == '\r':
		return colorYellow
	case c >= 0x20 && c < 0x7f:
		return colorGreen
	}
	return colorRed
}

// colors returns the color of each position of a line of the normal dump
// of the bytes b, in colors. The line has cols bytes, in groups of g, w
// characters for each byte, and its area of digits starts at area and is
// width characters wide. The text column follows it after a space.
func (d *dumper) colors(colors, b []byte, cols, g, w, area, width int) []byte {
	text := area + width + 1
	colors = colors[:0]
	for range text + len(b) {
		colors = append(colors, colorNone)
	}
	little := d.o.kind == kindLittle
	for p, c := range b {
		k := d.byteColor(c)
		at := p*w + p/g
		if little {
			at = littleAt(p, g, w)
		}
		for len(colors) < area+at+w {
			colors = append(colors, colorNone)
		}
		for i := range w {
			colors[area+at+i] = k
		}
		colors[text+p] = k
	}
	n := len(b)
	missing := cols - n
	if missing == 0 || w == 8 {
		return colors
	}
	r := n % g
	end := text - 1
	switch {
	case little:
		if r != 0 {
			// The places of the missing bytes at the start of the last
			// group.
			start := area + n/g*(g*w+1)
			for i := range g - r {
				colors[start+i] = colorRed
			}
			missing -= g - r
		}
		if cols%g != 0 {
			// The rest end one place before the end of the digits of a
			// dump without -e, as in xxd.
			end = area + cols*w + (cols+g-1)/g - 1
		}
	case cols%g == 0 && r != 0:
		end--
	case cols%g != 0 && r <= cols%g:
		end--
	case cols%g != 0:
		end -= 2
	}
	for i := end - missing; i < end; i++ {
		colors[i] = colorRed
	}
	return colors
}

// paint appends to out the line line, which ends with a newline, with
// the escape sequences of the colors colors. A run of one color starts
// with ESC [1;3Nm and ends with ESC [0m before the next character. The
// end of the line, after the newline, has the ESC [0m only when colors
// has a color at that place, as in xxd. That place has a color only
// when digits of -e fall past the end of the line, so a run that holds
// the newline can stay on after it.
func paint(out, line, colors []byte) []byte {
	cur := byte(colorNone)
	for i, c := range line {
		k := byte(colorNone)
		if i < len(colors) {
			k = colors[i]
		}
		if k != cur {
			if cur != colorNone {
				out = append(out, "\x1b[0m"...)
			}
			if k != colorNone {
				out = append(out, "\x1b[1;3"...)
				out = append(out, k, 'm')
			}
			cur = k
		}
		out = append(out, c)
	}
	if len(line) < len(colors) && colors[len(line)] != colorNone {
		out = append(out, "\x1b[0m"...)
	}
	return out
}
