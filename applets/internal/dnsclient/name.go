//go:build !tinygo && !js && !wasip1

// Package dnsclient is the engine that the applets dig, drill and nslookup
// share (D89, W258, W259). It reads and writes messages with the module
// codeberg.org/miekg/dns, prints the records as each program prints them,
// finds the servers of the system, and asks a server over UDP, TCP, TLS and
// HTTPS through the parts of the host (D49).
//
// Every message can come from a hostile server. [Read] walks over a message
// before the module reads it, with bounds against loops, and gives the names
// as bytes. The module gives a name as text without an escape for a dot or
// for a control character.
//
// The module does not build with TinyGo, for js and for wasip1, and so this
// package and the three applets do not either (D89).
package dnsclient

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"unicode/utf8"
)

// The limits of RFC 1035 for a name and a label, in bytes on the wire.
const (
	maxName  = 255
	maxLabel = 63
)

// ErrName is the error of a text that is not a name of DNS.
var ErrName = errors.New("not a domain name")

// The faults of the text of a name. Each one wraps [ErrName].
var (
	ErrEmptyLabel   = fmt.Errorf("empty label: %w", ErrName)
	ErrLabelTooLong = fmt.Errorf("label too long: %w", ErrName)
	ErrNameTooLong  = fmt.Errorf("ran out of space: %w", ErrName)
	ErrNoName       = fmt.Errorf("unexpected end of input: %w", ErrName)
	ErrBadEscape    = fmt.Errorf("bad escape: %w", ErrName)
)

// Name is a domain name in the form of the wire, without compression. The
// root label ends it, as in "\x03com\x00". The zero value is no name.
type Name string

// Root is the name of the root.
const Root Name = "\x00"

// ParseName reads the text s as a name, with the escapes of RFC 1035. It
// adds the root label when s does not end in a dot. absolute reports whether
// s ended in a dot.
func ParseName(s string) (n Name, absolute bool, err error) {
	if s == "." {
		return Root, true, nil
	}
	if s == "" {
		return "", false, ErrNoName
	}
	var b, label []byte
	flush := func() error {
		if len(label) == 0 {
			return ErrEmptyLabel
		}
		b = append(b, byte(len(label)))
		b = append(b, label...)
		label = label[:0]
		return nil
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '.':
			if err := flush(); err != nil {
				return "", false, err
			}
			absolute = i == len(s)-1
			continue
		case '\\':
			i++
			if i >= len(s) {
				return "", false, ErrBadEscape
			}
			c = s[i]
			if isDigit(c) {
				if i+2 >= len(s) || !isDigit(s[i+1]) || !isDigit(s[i+2]) {
					return "", false, ErrBadEscape
				}
				v := int(c-'0')*100 + int(s[i+1]-'0')*10 + int(s[i+2]-'0')
				if v > 255 {
					return "", false, ErrBadEscape
				}
				c = byte(v)
				i += 2
			}
		}
		if len(label) == maxLabel {
			return "", false, ErrLabelTooLong
		}
		label = append(label, c)
	}
	if !absolute {
		if err := flush(); err != nil {
			return "", false, err
		}
	}
	if len(b)+1 > maxName {
		return "", false, ErrNameTooLong
	}
	return Name(b) + Root, absolute, nil
}

// isDigit reports whether c is a decimal digit.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// NameFault returns the text of BIND for the error err of [ParseName].
func NameFault(err error) string {
	s, _, _ := strings.Cut(err.Error(), ": ")
	return s
}

// Labels returns the number of the labels of n without the root label.
func (n Name) Labels() int {
	c := 0
	for i := 0; i < len(n) && n[i] != 0; i += int(n[i]) + 1 {
		c++
	}
	return c
}

// Parent returns n without its first label. The parent of the root is the
// root.
func (n Name) Parent() Name {
	if len(n) < 2 {
		return Root
	}
	return n[int(n[0])+1:]
}

// Join returns n with the name suffix in place of its root label. It fails
// when the result is longer than a name can be.
func (n Name) Join(suffix Name) (Name, error) {
	if len(n) == 0 {
		return suffix, nil
	}
	j := n[:len(n)-1] + suffix
	if len(j) > maxName {
		return "", ErrNameTooLong
	}
	return j, nil
}

// lower returns the byte c in lower case, for a letter of ASCII.
func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// Lower returns n with its letters of ASCII in lower case. The length of a
// label is at most 63, so it is no letter.
func (n Name) Lower() Name {
	b := []byte(n)
	for i, c := range b {
		b[i] = lower(c)
	}
	return Name(b)
}

// Equal reports whether n and o are the same name. The case of the letters
// of ASCII does not matter.
func (n Name) Equal(o Name) bool {
	return len(n) == len(o) && n.Lower() == o.Lower()
}

// Within reports whether n is the name zone or a name below it.
func (n Name) Within(zone Name) bool {
	for i := 0; i < len(n); i += int(n[i]) + 1 {
		if n[i:].Equal(zone) {
			return true
		}
		if n[i] == 0 {
			break
		}
	}
	return false
}

// String returns the text of n as BIND writes it, such as "example.com.",
// with an escape for each byte that has a meaning in a zone file and for each
// byte that is not a printable character. So the text sends no control
// character to a terminal (D82).
func (n Name) String() string {
	return n.text(`".;\()@$`)
}

// Host returns the text of n without the dot at its end.
func (n Name) Host() string {
	if n == Root {
		return "."
	}
	return strings.TrimSuffix(n.String(), ".")
}

// LDNS returns the text of n as ldns writes it.
func (n Name) LDNS() string {
	return n.text(`.;()\\`)
}

// text returns the text of n, with a backslash before each byte of special.
func (n Name) text(special string) string {
	if len(n) <= 1 {
		return "."
	}
	var b strings.Builder
	for i := 0; i < len(n) && n[i] != 0; i += int(n[i]) + 1 {
		for _, c := range []byte(n[i+1 : i+1+int(n[i])]) {
			switch {
			case strings.IndexByte(special, c) >= 0:
				b.WriteByte('\\')
				b.WriteByte(c)
			case c > ' ' && c < 0x7f:
				b.WriteByte(c)
			default:
				fmt.Fprintf(&b, "\\%03d", c)
			}
		}
		b.WriteByte('.')
	}
	return b.String()
}

// readName reads the name at the offset off of the message msg, and follows
// the pointers of its compression. It returns the offset after the name.
// Each pointer must point before the place that the name reached, so a loop
// cannot happen, and a name ends at 255 bytes.
func readName(msg []byte, off int) (Name, int, error) {
	var arr [maxName]byte
	b := arr[:0]
	end, limit := -1, off
	for {
		if off >= len(msg) {
			return "", 0, errShort
		}
		c := int(msg[off])
		switch c & 0xc0 {
		case 0:
			if off+1+c > len(msg) {
				return "", 0, errShort
			}
			if len(b)+1+c > maxName {
				return "", 0, ErrNameTooLong
			}
			b = append(b, msg[off:off+1+c]...)
			off += 1 + c
			if c == 0 {
				if end < 0 {
					end = off
				}
				return Name(b), end, nil
			}
		case 0xc0:
			if off+2 > len(msg) {
				return "", 0, errShort
			}
			p := (c&0x3f)<<8 | int(msg[off+1])
			if end < 0 {
				end = off + 2
			}
			if p >= limit {
				return "", 0, errPointer
			}
			off, limit = p, p
		default:
			return "", 0, errLabelType
		}
	}
}

// ASCIIName returns the text s with each label that is not ASCII as an
// A-label of RFC 3492, such as "xn--bcher-kva" for "bücher". It turns the
// letters of such a label into lower case, and maps nothing else.
func ASCIIName(s string) (string, error) {
	if isASCII(s) {
		return s, nil
	}
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("not in UTF-8: %w", ErrName)
	}
	labels := strings.FieldsFunc(s, isDot)
	for i, l := range labels {
		if isASCII(l) {
			continue
		}
		p, err := punycode([]rune(strings.ToLower(l)))
		if err != nil {
			return "", err
		}
		labels[i] = "xn--" + p
	}
	out := strings.Join(labels, ".")
	if r, _ := utf8.DecodeLastRuneInString(s); isDot(r) {
		out += "."
	}
	return out, nil
}

// isDot reports whether r separates two labels, as RFC 3490 says.
func isDot(r rune) bool {
	return r == '.' || r == '\u3002' || r == '\uff0e' || r == '\uff61'
}

// isASCII reports whether s holds only ASCII.
func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// The parameters of Punycode, from section 5 of RFC 3492.
const (
	punyBase  = 36
	punyMin   = 1
	punyMax   = 26
	punySkew  = 38
	punyDamp  = 700
	punyBias  = 72
	punyStart = 128
)

// punycode returns the label as section 6.3 of RFC 3492 encodes it.
func punycode(label []rune) (string, error) {
	if len(label) > maxLabel {
		return "", ErrLabelTooLong
	}
	var out []byte
	for _, r := range label {
		if r < punyStart {
			out = append(out, byte(r))
		}
	}
	basic := len(out)
	done := basic
	if basic > 0 {
		out = append(out, '-')
	}
	n, delta, bias := rune(punyStart), 0, punyBias
	for done < len(label) {
		next := rune(utf8.MaxRune + 1)
		for _, r := range label {
			if r >= n && r < next {
				next = r
			}
		}
		// A label has at most 63 characters, so delta stays far below the
		// limit of an int32.
		delta += int(next-n) * (done + 1)
		n = next
		for _, r := range label {
			if r < n {
				delta++
			}
			if r != n {
				continue
			}
			q := delta
			for k := punyBase; ; k += punyBase {
				t := min(max(k-bias, punyMin), punyMax)
				if q < t {
					break
				}
				out = append(out, punyDigit(t+(q-t)%(punyBase-t)))
				q = (q - t) / (punyBase - t)
			}
			out = append(out, punyDigit(q))
			bias = punyAdapt(delta, done+1, done == basic)
			delta = 0
			done++
		}
		delta++
		n++
	}
	return string(out), nil
}

// punyDigit returns the character of the digit d of base 36.
func punyDigit(d int) byte {
	if d < 26 {
		return byte('a' + d)
	}
	return byte('0' + d - 26)
}

// punyAdapt returns the next bias, as section 6.1 of RFC 3492 says.
func punyAdapt(delta, points int, first bool) int {
	if first {
		delta /= punyDamp
	} else {
		delta /= 2
	}
	delta += delta / points
	k := 0
	for delta > (punyBase-punyMin)*punyMax/2 {
		delta /= punyBase - punyMin
		k += punyBase
	}
	return k + (punyBase-punyMin+1)*delta/(delta+punySkew)
}

// WireName returns the name that b holds alone, without compression.
func WireName(b []byte) (Name, bool) {
	n, end, err := readName(b, 0)
	return n, err == nil && end == len(b)
}

// ReverseName returns the name that holds the PTR of the address a.
func ReverseName(a netip.Addr) Name {
	var s strings.Builder
	b := a.AsSlice()
	for i := range b {
		c := b[len(b)-1-i]
		if a.Is4() {
			fmt.Fprintf(&s, "%d.", c)
		} else {
			fmt.Fprintf(&s, "%x.%x.", c&0xf, c>>4)
		}
	}
	zone := "ip6.arpa."
	if a.Is4() {
		zone = "in-addr.arpa."
	}
	n, _, err := ParseName(s.String() + zone)
	if err != nil {
		return Root
	}
	return n
}

// CutName returns the name at the start of b, which is not compressed, and
// the bytes after it.
func CutName(b []byte) (n Name, rest []byte, ok bool) {
	n, end, err := readName(b, 0)
	if err != nil || end != len(n) {
		return "", nil, false
	}
	return n, b[end:], true
}
