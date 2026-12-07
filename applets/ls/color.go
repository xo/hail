package ls

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
)

// The indicators of LS_COLORS, in the order of keys.
const (
	cLeft = iota
	cRight
	cEnd
	cReset
	cNormal
	cFile
	cDir
	cLink
	cFifo
	cSock
	cBlock
	cChar
	cMissing
	cOrphan
	cExec
	cDoor
	cSetuid
	cSetgid
	cSticky
	cOtherWritable
	cStickyOtherWritable
	cCap
	cMultiLink
	cClearEOL
	numIndicators
)

// keys are the names of the indicators in LS_COLORS.
var keys = [numIndicators]string{"lc", "rc", "ec", "rs", "no", "fi", "di", "ln",
	"pi", "so", "bd", "cd", "mi", "or", "ex", "do", "su", "sg", "st", "ow", "tw",
	"ca", "mh", "cl"}

// defaults are the sequences of the indicators when LS_COLORS does not set
// them, as GNU ls 9.12 writes them.
var defaults = [numIndicators]string{"\x1b[", "m", "", "0", "", "", "01;34", "01;36",
	"33", "01;35", "01;33", "01;33", "", "", "01;32", "01;35", "37;41", "30;43",
	"37;44", "34;42", "30;42", "", "", "\x1b[K"}

// suffix is a rule of LS_COLORS for the names that end in a suffix.
type suffix struct {
	ext, seq string
	// exact is true when another rule has the same suffix in another
	// case. Then the case counts.
	exact bool
}

// colors holds the sequences of LS_COLORS, and writes them.
type colors struct {
	ind [numIndicators]string
	// set is true for the indicators that have a sequence, even an empty
	// one. An empty sequence still writes lc and rc.
	set [numIndicators]bool
	// endSet is true when LS_COLORS sets ec.
	endSet bool
	// target colors a link as the file that it names, for ln=target.
	target bool
	// suffixes holds the rules of the suffixes, the last one first.
	suffixes []suffix
	// started is true after the first sequence was written.
	started bool
}

// errColors is the error of a value of LS_COLORS that ls cannot read.
var errColors = errors.New("unparsable value for LS_COLORS environment variable")

// errPrefix is the error of a key that ls does not know.
type errPrefix struct {
	key string
}

func (e *errPrefix) Error() string {
	return "unrecognized prefix: " + e.key
}

// newColors returns the colors of the value v of LS_COLORS. On an error it
// returns the errors to write: errPrefix first when there is one, then
// errColors.
func newColors(v string) (*colors, []error) {
	c := &colors{ind: defaults}
	for i, s := range defaults {
		c.set[i] = s != ""
	}
	for v != "" {
		var item string
		var ok bool
		switch v[0] {
		case ':':
			v = v[1:]
			continue
		case '*':
			var ext string
			ext, v, ok = readSeq(v[1:], true)
			if !ok || v == "" || v[0] != '=' {
				return nil, []error{errColors}
			}
			item, v, ok = readSeq(v[1:], false)
			if !ok {
				return nil, []error{errColors}
			}
			c.suffixes = append(c.suffixes, suffix{ext: ext, seq: item})
			continue
		}
		if len(v) < 3 || v[2] != '=' {
			return nil, []error{errColors}
		}
		key := v[:2]
		i := slices.Index(keys[:], key)
		item, v, ok = readSeq(v[3:], false)
		if i < 0 || !ok {
			return nil, []error{&errPrefix{key: key}, errColors}
		}
		if i == cLink && item == "target" {
			c.target = true
			continue
		}
		c.ind[i], c.set[i] = item, true
		if i == cEnd {
			c.endSet = true
		}
	}
	// The last rule wins, so search from the end. Two rules whose
	// suffixes differ only in case count the case.
	slices.Reverse(c.suffixes)
	for i := range c.suffixes {
		for j := range c.suffixes {
			a, b := c.suffixes[i].ext, c.suffixes[j].ext
			if i != j && a != b && strings.EqualFold(a, b) {
				c.suffixes[i].exact = true
			}
		}
	}
	return c, nil
}

// readSeq reads one sequence of LS_COLORS from the start of v, up to a ':'
// or the end, or up to a '=' when key is true. It reads the escapes \a,
// \b, \e, \f, \n, \r, \t, \v, \?, \_, octal digits after \ and hex digits
// after \x, and ^X for a control character. GNU ls 9.12 reads any number of
// digits and keeps the low byte of their value. It returns the rest of v
// after the ':', or from the '='.
func readSeq(v string, key bool) (string, string, bool) {
	var b strings.Builder
	for i := 0; i < len(v); {
		c := v[i]
		switch {
		case c == ':':
			return b.String(), v[i+1:], true
		case c == '=' && key:
			return b.String(), v[i:], true
		case c == '\\':
			i++
			if i == len(v) {
				return "", "", false
			}
			c = v[i]
			switch {
			case c >= '0' && c <= '7':
				n := 0
				for i < len(v) && v[i] >= '0' && v[i] <= '7' {
					n = (n*8 + int(v[i]-'0')) & 0xff
					i++
				}
				b.WriteByte(byte(n))
				continue
			case c == 'x' || c == 'X':
				i++
				n := 0
				for i < len(v) && hexDigit(v[i]) >= 0 {
					n = (n*16 + hexDigit(v[i])) & 0xff
					i++
				}
				b.WriteByte(byte(n))
				continue
			}
			if e := strings.IndexByte("abefnrtv?_", c); e >= 0 {
				b.WriteByte("\a\b\x1b\f\n\r\t\v\x7f "[e])
			} else {
				b.WriteByte(c)
			}
			i++
		case c == '^':
			i++
			if i == len(v) {
				return "", "", false
			}
			c = v[i]
			switch {
			case c == '?':
				// GNU ls 9.12 writes DEL for ^?, and then the ? as well.
				b.WriteByte(0x7f)
			case c >= '@' && c <= '~':
				b.WriteByte(c & 0x1f)
				i++
			default:
				return "", "", false
			}
		default:
			b.WriteByte(c)
			i++
		}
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

// colored reports whether the indicator i has a color: a sequence that is
// not empty, "0" or "00".
func (c *colors) colored(i int) bool {
	s := c.ind[i]
	return s != "" && s != "0" && s != "00"
}

// kind returns the indicator of a file of the mode mode with nlink links,
// without the rules of the suffixes.
func (c *colors) kind(mode fs.FileMode, nlink uint64) int {
	switch {
	case mode.IsRegular():
		switch {
		case mode&fs.ModeSetuid != 0 && c.colored(cSetuid):
			return cSetuid
		case mode&fs.ModeSetgid != 0 && c.colored(cSetgid):
			return cSetgid
		case mode&0o111 != 0 && c.colored(cExec):
			return cExec
		case nlink > 1 && c.colored(cMultiLink):
			return cMultiLink
		}
		return cFile
	case mode.IsDir():
		sticky, other := mode&fs.ModeSticky != 0, mode&0o002 != 0
		switch {
		case sticky && other && c.colored(cStickyOtherWritable):
			return cStickyOtherWritable
		case other && c.colored(cOtherWritable):
			return cOtherWritable
		case sticky && c.colored(cSticky):
			return cSticky
		}
		return cDir
	case mode&fs.ModeSymlink != 0:
		return cLink
	case mode&fs.ModeNamedPipe != 0:
		return cFifo
	case mode&fs.ModeSocket != 0:
		return cSock
	case mode&fs.ModeCharDevice != 0:
		return cChar
	case mode&fs.ModeDevice != 0:
		return cBlock
	}
	return cOrphan
}

// get returns the sequence of the indicator i, and whether it has one. An
// empty sequence that LS_COLORS sets still counts.
func (c *colors) get(i int) (string, bool) {
	return c.ind[i], c.set[i]
}

// seq returns the sequence of the file name of the mode mode, and false for
// no color.
func (c *colors) seq(name string, mode fs.FileMode, nlink uint64) (string, bool) {
	k := c.kind(mode, nlink)
	if k == cFile {
		for _, s := range c.suffixes {
			if len(name) < len(s.ext) {
				continue
			}
			end := name[len(name)-len(s.ext):]
			if end == s.ext || !s.exact && strings.EqualFold(end, s.ext) {
				return s.seq, true
			}
		}
	}
	return c.get(k)
}

// start writes the sequence that comes before the first color.
func (c *colors) start(b *strings.Builder) {
	if !c.started {
		c.started = true
		c.endName(b)
	}
}

// endName writes the sequence that ends a color: ec, or lc, rs and rc.
func (c *colors) endName(b *strings.Builder) {
	if c.endSet {
		b.WriteString(c.ind[cEnd])
		return
	}
	b.WriteString(c.ind[cLeft])
	b.WriteString(c.ind[cReset])
	b.WriteString(c.ind[cRight])
}

// normal writes the color of the text that is not a name, when no sets one.
func (c *colors) normal(b *strings.Builder) {
	if c.colored(cNormal) {
		c.start(b)
		b.WriteString(c.ind[cLeft])
		b.WriteString(c.ind[cNormal])
		b.WriteString(c.ind[cRight])
	}
}

// name writes the name t in the color seq when ok is true. col is the
// column where the name starts, and line the width of a line, or 0, to
// write the sequence that clears to the end of a line that the name may
// wrap.
func (c *colors) name(b *strings.Builder, t, seq string, ok bool, col, line int) {
	if ok {
		c.start(b)
		if c.colored(cNormal) {
			b.WriteString(c.ind[cLeft])
			b.WriteString(c.ind[cRight])
		}
		b.WriteString(c.ind[cLeft])
		b.WriteString(seq)
		b.WriteString(c.ind[cRight])
	}
	b.WriteString(t)
	if ok || c.colored(cNormal) {
		c.endName(b)
		if line > 0 && len(t) > 0 && col/line != (col+len(t)-1)/line {
			b.WriteString(c.ind[cClearEOL])
		}
	}
}

// finish writes the sequence that ends the output, after a color, unless
// lc and rc are the defaults, which need none.
func (c *colors) finish(b *strings.Builder) {
	if c.started && (c.ind[cLeft] != "\x1b[" || c.ind[cRight] != "m") {
		b.WriteString(c.ind[cLeft])
		b.WriteString(c.ind[cRight])
	}
}
