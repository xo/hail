package csplit

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
)

// maxWidth is the largest width or precision of a suffix that csplit
// formats. A larger one makes a name that no system takes.
const maxWidth = 4096

// suffixFormat is the format of -b: text, one conversion of printf for an
// integer, and text.
type suffixFormat struct {
	before, after string
	// The flags of the conversion.
	minus, zero, alt bool
	width, prec      int
	hasPrec          bool
	// conv is one of d, o, x and X.
	conv byte
}

// parseFormat reads the format s of -b.
func parseFormat(s string) (*suffixFormat, error) {
	f := &suffixFormat{}
	var text strings.Builder
	found := false
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			text.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '%' {
			text.WriteByte('%')
			i++
			continue
		}
		if found {
			return nil, errors.New("too many % conversion specifications in suffix")
		}
		found = true
		f.before = text.String()
		text.Reset()
		i++
	flags:
		for ; i < len(s); i++ {
			switch s[i] {
			case '-':
				f.minus = true
			case '0':
				f.zero = true
			case '#':
				f.alt = true
			case '\'':
			default:
				break flags
			}
		}
		f.width, i = digits(s, i)
		if i < len(s) && s[i] == '.' {
			f.hasPrec = true
			f.prec, i = digits(s, i+1)
		}
		if i >= len(s) {
			return nil, errors.New("missing conversion specifier in suffix")
		}
		switch c := s[i]; c {
		case 'd', 'i', 'u':
			f.conv = 'd'
		case 'o', 'x', 'X':
			f.conv = c
		default:
			return nil, fmt.Errorf("invalid conversion specifier in suffix: %c", c)
		}
	}
	if !found {
		return nil, errors.New("missing % conversion specification in suffix")
	}
	f.after = text.String()
	return f, nil
}

// digits reads the digits of s from i on, and returns their value, at most
// maxWidth+1, and the index after them.
func digits(s string, i int) (int, int) {
	v := 0
	for ; i < len(s) && '0' <= s[i] && s[i] <= '9'; i++ {
		v = min(v*10+int(s[i]-'0'), maxWidth+1)
	}
	return v, i
}

// name returns the name of the file n with the prefix prefix.
func (f *suffixFormat) name(prefix string, n int) (string, error) {
	if f.width > maxWidth || f.prec > maxWidth {
		return "", &fs.PathError{Op: "open", Path: prefix + f.before, Err: syscall.ENAMETOOLONG}
	}
	var spec strings.Builder
	spec.WriteByte('%')
	if f.minus {
		spec.WriteByte('-')
	}
	// C ignores 0 with a precision, and C gives no 0x to the number 0.
	if f.zero && !f.hasPrec {
		spec.WriteByte('0')
	}
	if f.alt && !(n == 0 && f.conv != 'o') {
		spec.WriteByte('#')
	}
	if f.width > 0 {
		fmt.Fprintf(&spec, "%d", f.width)
	}
	if f.hasPrec {
		fmt.Fprintf(&spec, ".%d", f.prec)
	}
	spec.WriteByte(f.conv)
	return prefix + f.before + fmt.Sprintf(spec.String(), n) + f.after, nil
}
