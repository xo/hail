package interp

// This file follows printf.rs of brush-builtins: printf. brush formats
// through the printf of uutils. hail formats by hand, as bash does,
// because the package fmt of Go has no %b, %q or %(fmt)T, does not reuse
// the format for more arguments, and reads numbers and widths otherwise
// (docs/DESIGN.md).

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// printfUsage is the usage of printf.
const printfUsage = "printf [-v var] format [arguments]"

// builtinPrintf is printf.
func builtinPrintf(s *Shell, args []string) (int, error) {
	args = args[1:]
	target, bad, invalid := "", "", false
	for len(args) > 0 && len(args[0]) > 1 && args[0][0] == '-' {
		a := args[0]
		if a == "--" {
			args = args[1:]
			break
		}
		if a[1] != 'v' {
			return s.usageError("printf", a[:2], printfUsage), nil
		}
		switch {
		case len(a) > 2:
			target, args = a[2:], args[1:]
		case len(args) > 1:
			target, args = args[1], args[2:]
		default:
			s.errorf("printf: -v: option requires an argument")
			_, _ = s.files.writer(2).Write([]byte("printf: usage: " + printfUsage + "\n"))
			return 2, nil
		}
		if !s.validTarget(target) && !invalid {
			bad, invalid = target, true
		}
	}
	if invalid {
		s.errorf("printf: `%s': not a valid identifier", bad)
		return 2, nil
	}
	if len(args) == 0 {
		_, _ = s.files.writer(2).Write([]byte("printf: usage: " + printfUsage + "\n"))
		return 2, nil
	}
	p := &printer{s: s, format: args[0], args: args[1:], utf8: s.utf8Locale(), enc: s.codeset(), lines: target == ""}
	p.run()
	if target != "" {
		if err := s.assignVar(target, p.out.String(), false); err != nil {
			return s.assignFailed(err)
		}
		return p.status, nil
	}
	if p.wrote {
		return p.wst, p.werr
	}
	if st, err := s.writeOut("printf", p.out.String()[p.flushed:]); st != 0 || err != nil {
		return st, err
	}
	return p.status, nil
}

// validAssignTarget reports whether name can be assigned by a builtin such
// as printf -v and read: the name of a variable, or of an element as in
// a[1].
func validAssignTarget(name string) bool {
	i := strings.IndexByte(name, '[')
	if i < 0 {
		return validName(name)
	}
	if !validName(name[:i]) {
		return false
	}
	end, ok := subscriptEnd(name, i)
	return ok && end == len(name)-1 && end > i+1
}

// subscriptEnd returns the offset of the "]" that closes the subscript
// that starts with the "[" at the offset open of s, as bash finds it: a
// "[" inside opens one more level, quotes and $(...) hide brackets, and a
// backslash escapes the byte after it.
func subscriptEnd(s string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			i++
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return 0, false
			}
			i += end + 1
		case '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return 0, false
			}
			i = j
		case '$':
			if i+1 < len(s) && s[i+1] == '(' {
				parens := 0
				j := i + 1
				for ; j < len(s); j++ {
					if s[j] == '(' {
						parens++
					} else if s[j] == ')' {
						parens--
						if parens == 0 {
							break
						}
					}
				}
				if j >= len(s) {
					return 0, false
				}
				i = j
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// assignFailed reports an assignment of a builtin that failed, such as one
// to a readonly variable, and returns status 1.
func (s *Shell) assignFailed(err error) (int, error) {
	var ro *errReadonly
	var bad *badSubscript
	var msg *expand.MessageError
	var circ *errCircular
	var inv *errInvalidRef
	if errors.As(err, &inv) {
		s.errorf("%s%s", s.cmdPrefix(), err.Error())
		return 1, nil
	}
	if errors.As(err, &ro) || errors.As(err, &bad) || errors.As(err, &msg) || errors.As(err, &circ) {
		s.errorf("%s", err.Error())
		return 1, nil
	}
	return 1, s.expandFailed(err)
}

// printer formats the arguments of printf.
type printer struct {
	s *Shell
	// enc writes the characters of \u and \U in the codeset of the
	// locale.
	enc    *syntax.Codeset
	format string
	args   []string
	// next is the index of the next argument.
	next int
	out  strings.Builder
	// status is 1 after an error in an argument.
	status int
	// stop is true after \c in an argument of %b, which ends the output.
	stop bool
	// utf8 is true in a locale of UTF-8, where %ls, %lc, %S and %C count
	// characters, and 'c gives the code of a character.
	utf8 bool
	// lines is true when the output goes to standard output, a line at a
	// time, as the output of bash does. flushed counts the bytes of out
	// written so far. A write that failed sets wrote, with its status
	// and error.
	lines   bool
	flushed int
	wrote   bool
	wst     int
	werr    error
}

// failf prints the error that ends printf, with status 1.
func (p *printer) failf(format string, args ...any) {
	p.errorf(format, args...)
	p.status = 1
}

// errorf prints an error of printf. The whole lines of the output come
// before it, as the line buffer of the output of bash gives them.
func (p *printer) errorf(format string, args ...any) {
	p.flushLines()
	p.s.errorf("printf: "+format, args...)
}

// flushLines writes the whole lines of the output that are not written
// yet.
func (p *printer) flushLines() {
	if !p.lines || p.wrote {
		return
	}
	text := p.out.String()[p.flushed:]
	i := strings.LastIndexByte(text, '\n')
	if i < 0 {
		return
	}
	p.flushed += i + 1
	if st, err := p.s.writeOut("printf", text[:i+1]); st != 0 || err != nil {
		p.wrote, p.wst, p.werr = true, st, err
	}
}

// run formats the arguments, and reuses the format while arguments remain,
// as bash does.
func (p *printer) run() {
	for {
		start := p.next
		if !p.once() || p.stop {
			return
		}
		if p.next >= len(p.args) || p.next == start {
			return
		}
	}
}

// arg returns the next argument, and false when none remains.
func (p *printer) arg() (string, bool) {
	if p.next >= len(p.args) {
		return "", false
	}
	p.next++
	return p.args[p.next-1], true
}

// once formats the format one time. It returns false after an error that
// ends printf.
func (p *printer) once() bool {
	f := p.format
	for i := 0; i < len(f); i++ {
		c := f[i]
		switch c {
		case '\\':
			text, n := formatEscape(f[i:], p.enc)
			p.escapeError(f[i:], n)
			p.out.WriteString(text)
			i += n - 1
		case '%':
			n, ok := p.spec(f[i:])
			if !ok || p.stop {
				return false
			}
			i += n - 1
		default:
			p.out.WriteByte(c)
		}
	}
	return true
}

// formatEscape expands the escape at the start of text, in the format of
// printf. It returns the text and the length of the escape.
func formatEscape(text string, enc *syntax.Codeset) (string, int) {
	if len(text) < 2 {
		return "\\", 1
	}
	c := text[1]
	switch c {
	case 'a':
		return "\a", 2
	case 'b':
		return "\b", 2
	case 'e', 'E':
		return "\x1b", 2
	case 'f':
		return "\f", 2
	case 'n':
		return "\n", 2
	case 'r':
		return "\r", 2
	case 't':
		return "\t", 2
	case 'v':
		return "\v", 2
	case '\\', '\'', '"', '?':
		return string(c), 2
	case '0', '1', '2', '3', '4', '5', '6', '7':
		n, v := 1, 0
		for n < 4 && n < len(text) && text[n] >= '0' && text[n] <= '7' {
			v = v*8 + int(text[n]-'0')
			n++
		}
		return string([]byte{byte(v)}), n
	case 'x':
		v, n := hexDigits(text[2:], 2)
		if n == 0 {
			// bash prints the backslash, and goes on with the x.
			return "\\", 1
		}
		return string([]byte{byte(v)}), 2 + n
	case 'u', 'U':
		max := 4
		if c == 'U' {
			max = 8
		}
		v, n := hexDigits(text[2:], max)
		if n == 0 {
			return "\\", 1
		}
		var b strings.Builder
		syntax.WriteChar(&b, rune(v), enc)
		return b.String(), 2 + n
	}
	return text[:2], 2
}

// escapeError prints the error of bash for the escape at the start of
// text, which formatEscape read as n bytes: \x, \u or \U with no digit.
func (p *printer) escapeError(text string, n int) {
	if n != 1 || len(text) < 2 {
		return
	}
	switch text[1] {
	case 'x':
		p.errorf("missing hex digit for \\x")
	case 'u', 'U':
		p.errorf("missing unicode digit for \\%c", text[1])
	}
}

// hexDigits reads up to max hex digits at the start of s, and returns
// their value and how many it read.
func hexDigits(s string, max int) (int, int) {
	v, n := 0, 0
	for n < max && n < len(s) {
		d, ok := hexValue(s[n])
		if !ok {
			break
		}
		v = v*16 + d
		n++
	}
	return v, n
}

// hexValue returns the value of the hex digit c.
func hexValue(c byte) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

// spec formats the conversion at the start of f, which starts with "%". It
// returns the length of the conversion, and false after an error that ends
// printf.
func (p *printer) spec(f string) (int, bool) {
	if len(f) > 1 && f[1] == '%' {
		p.out.WriteByte('%')
		return 2, true
	}
	i := 1
	var flags string
	for i < len(f) && strings.IndexByte("-+ #0'", f[i]) >= 0 {
		if f[i] != '\'' {
			flags += string(f[i])
		}
		i++
	}
	// A width or a precision past the range of an int of C is an error, as
	// in bash. One from an argument is dropped. bigWidth and bigPrec hold
	// one in the format, for after the conversion is known.
	width, hasWidth := 0, false
	var bigWidth, bigPrec string
	if i < len(f) && f[i] == '*' {
		i++
		n, ok := p.intArgC()
		width, hasWidth = n, true
		switch {
		case !ok:
			width = 0
		case width < 0:
			flags += "-"
			width = -width
		}
	} else {
		n, k, ok := printfDigits(f[i:])
		if k > 0 {
			width, hasWidth = n, true
			if !ok {
				width, bigWidth = 0, f[i:i+k]
			}
		}
		i += k
	}
	prec, hasPrec := 0, false
	if i < len(f) && f[i] == '.' {
		i++
		hasPrec = true
		if i < len(f) && f[i] == '*' {
			i++
			n, ok := p.intArgC()
			prec = n
			if !ok || prec < 0 {
				hasPrec, prec = false, 0
			}
		} else {
			n, k, ok := printfDigits(f[i:])
			prec = n
			if !ok {
				hasPrec, prec, bigPrec = false, 0, f[i:i+k]
			}
			i += k
		}
	}
	// The modifiers of length of C mean nothing here, but l, which makes
	// %c and %s count characters.
	long := false
	for i < len(f) && strings.IndexByte("hlLjzt", f[i]) >= 0 {
		long = long || f[i] == 'l'
		i++
	}
	if i >= len(f) {
		p.failf("`%s': missing format character", f)
		return i, false
	}
	conv := f[i]
	i++
	if bigWidth != "" || bigPrec != "" {
		p.status = 1
		switch conv {
		case 'b', 'q', 'Q', '(':
			// bash formats these conversions itself, and drops the width or
			// the precision.
			for _, big := range []string{bigWidth, bigPrec} {
				if big != "" {
					p.errorf("%s: Numerical result out of range", big)
				}
			}
		default:
			// bash hands the others to the printf of C, which fails with
			// EOVERFLOW, and printf ends.
			p.failf("Value too large for defined data type")
			return i, false
		}
	}
	spec := convSpec{flags: flags, width: width, hasWidth: hasWidth, prec: prec, hasPrec: hasPrec}
	switch conv {
	case 'd', 'i':
		p.pad(spec, formatInt(spec, p.intArg()))
	case 'o', 'u', 'x', 'X':
		p.pad(spec, formatUint(spec, conv, p.uintArg()))
	case 'e', 'E', 'f', 'F', 'g', 'G', 'a', 'A':
		p.pad(spec, formatFloat(spec, conv, p.floatArg()))
	case 'c', 'C':
		a, _ := p.arg()
		switch {
		case a == "":
			p.pad(spec, "\x00")
		case (long || conv == 'C') && p.utf8:
			_, size := utf8.DecodeRuneInString(a)
			p.padChars(spec, a[:size])
		default:
			p.pad(spec, a[:1])
		}
	case 's', 'S':
		a, _ := p.arg()
		if (long || conv == 'S') && p.utf8 {
			if spec.hasPrec {
				n := 0
				for j := range a {
					if n == spec.prec {
						a = a[:j]
						break
					}
					n++
				}
			}
			p.padChars(spec, a)
			break
		}
		p.pad(spec, precise(spec, a))
	case 'b':
		a, _ := p.arg()
		text, stop := p.printfB(a)
		p.pad(spec, precise(spec, text))
		if stop {
			p.stop = true
		}
	case 'q', 'Q':
		a, _ := p.arg()
		if conv == 'Q' {
			a = precise(spec, a)
		}
		q := printfQuote(a, spec.has('#'), p.utf8)
		if conv == 'q' {
			q = precise(spec, q)
		}
		p.pad(spec, q)
	case 'n':
		// %n assigns the count of bytes written so far to the variable
		// that the argument names.
		a, _ := p.arg()
		if a == "" {
			break
		}
		if !validName(a) {
			p.failf("`%s': not a valid identifier", a)
			return i, false
		}
		if err := p.s.assignVar(a, strconv.Itoa(p.out.Len()), false); err != nil {
			_, _ = p.s.assignFailed(err)
			p.status = 1
		}
	case '(':
		// The layout ends at the ) that closes the (, and a T must follow.
		end, depth := i, 1
		for ; end < len(f); end++ {
			if f[end] == '(' {
				depth++
			} else if f[end] == ')' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if end+1 >= len(f) || f[end+1] != 'T' {
			// bash warns, prints the %, and reads on after it.
			bad := "\x00"
			if end+1 < len(f) {
				bad = f[end+1 : end+2]
			}
			p.errorf("warning: `%s': invalid time format specification", bad)
			p.out.WriteByte('%')
			return 1, true
		}
		layout := f[i:end]
		i = end + 2
		p.pad(spec, precise(spec, p.timeArg(layout)))
	default:
		p.failf("`%c': invalid format character", conv)
		return i, false
	}
	return i, true
}

// convSpec holds the flags, the width and the precision of a conversion.
type convSpec struct {
	flags       string
	width, prec int
	hasWidth    bool
	hasPrec     bool
}

// has reports whether the spec has the flag c.
func (c convSpec) has(flag byte) bool {
	return strings.IndexByte(c.flags, flag) >= 0
}

// padChars writes text, padded with spaces to the width of the spec, in
// characters, as printwidestr of bash does for %ls and %lc.
func (p *printer) padChars(spec convSpec, text string) {
	fill := ""
	if n := utf8.RuneCountInString(text); spec.width > n {
		fill = strings.Repeat(" ", spec.width-n)
	}
	if spec.has('-') {
		p.out.WriteString(text + fill)
		return
	}
	p.out.WriteString(fill + text)
}

// pad writes text, padded with spaces to the width of the spec. A width
// counts bytes, as in the C locale.
func (p *printer) pad(spec convSpec, text string) {
	if n := spec.width - len(text); spec.hasWidth && n > 0 {
		if spec.has('-') {
			p.out.WriteString(text + strings.Repeat(" ", n))
			return
		}
		p.out.WriteString(strings.Repeat(" ", n) + text)
		return
	}
	p.out.WriteString(text)
}

// precise cuts text to the precision of the spec, in bytes.
func precise(spec convSpec, text string) string {
	if spec.hasPrec && spec.prec < len(text) {
		return text[:spec.prec]
	}
	return text
}

// intArg reads the next argument as an integer, as bash reads it: decimal,
// octal after a 0, hex after 0x, or the code of the character after a
// quote. A bad number prints an error and gives the part that was read.
func (p *printer) intArg() int64 {
	a, ok := p.arg()
	if !ok {
		return 0
	}
	n, msg := p.parseInt(a)
	if msg != "" {
		p.errorf("%s: %s", a, msg)
		p.status = 1
	}
	return n
}

// uintArg reads the next argument as an unsigned integer, as intArg does,
// for %o, %u, %x and %X.
func (p *printer) uintArg() uint64 {
	a, ok := p.arg()
	if !ok {
		return 0
	}
	var n uint64
	var msg string
	if r, ok := p.quotedRune(a); ok {
		n = uint64(r)
	} else {
		n, msg = parsePrintfUint(a)
	}
	if msg != "" {
		p.errorf("%s: %s", a, msg)
		p.status = 1
	}
	return n
}

// intArgC reads the next argument as a width or a precision. A number past
// the range of an int of C prints an error, and gives false.
func (p *printer) intArgC() (int, bool) {
	a, ok := p.arg()
	if !ok {
		return 0, true
	}
	n, msg := p.parseInt(a)
	big := n < math.MinInt32 || n > math.MaxInt32
	if big && msg == "" {
		msg = "Numerical result out of range"
	}
	if msg != "" {
		p.errorf("%s: %s", a, msg)
		p.status = 1
	}
	if big {
		return 0, false
	}
	return int(n), true
}

// printfDigits reads the digits at the start of f, as a width or a
// precision in a format. It returns the number, the count of digits, and
// false when the number is past the range of an int of C.
func printfDigits(f string) (int, int, bool) {
	n, k, ok := 0, 0, true
	for k < len(f) && f[k] >= '0' && f[k] <= '9' {
		if n = n*10 + int(f[k]-'0'); n > math.MaxInt32 {
			ok, n = false, math.MaxInt32
		}
		k++
	}
	return n, k, ok
}

// parseInt reads an integer argument of printf. In a locale of UTF-8, a
// quote before a character gives the code of the character, as asciicode
// of bash does with mbtowc.
func (p *printer) parseInt(a string) (int64, string) {
	if r, ok := p.quotedRune(a); ok {
		return int64(r), ""
	}
	return parsePrintfInt(a)
}

// quotedRune returns the character after the quote that starts a, in a
// locale of UTF-8, and false when there is none.
func (p *printer) quotedRune(a string) (rune, bool) {
	if p.utf8 && len(a) > 1 && (a[0] == '\'' || a[0] == '"') {
		if r, size := utf8.DecodeRuneInString(a[1:]); r != utf8.RuneError || size > 1 {
			return r, true
		}
	}
	return 0, false
}

// parsePrintfInt reads an integer argument of printf, as strtoimax of C
// reads it. The message is not empty when the argument is not a whole
// number, or is past the range of 64 bits, which gives the nearest end of
// the range.
func parsePrintfInt(a string) (int64, string) {
	if len(a) > 0 && (a[0] == '\'' || a[0] == '"') {
		if len(a) == 1 {
			return 0, ""
		}
		return int64(a[1]), ""
	}
	neg, u, big, msg := scanPrintfInt(a)
	switch {
	case big || !neg && u > math.MaxInt64:
		if neg {
			return math.MinInt64, rangeOr(msg)
		}
		return math.MaxInt64, rangeOr(msg)
	case neg && u > 1<<63:
		return math.MinInt64, rangeOr(msg)
	case neg:
		return -int64(u), msg
	}
	return int64(u), msg
}

// parsePrintfUint reads an argument of %o, %u, %x and %X, as strtoumax of
// C reads it: a negative number wraps around, and a number past the range
// of 64 bits gives the largest one, with a message.
func parsePrintfUint(a string) (uint64, string) {
	if len(a) > 0 && (a[0] == '\'' || a[0] == '"') {
		if len(a) == 1 {
			return 0, ""
		}
		return uint64(a[1]), ""
	}
	neg, u, big, msg := scanPrintfInt(a)
	switch {
	case big:
		return math.MaxUint64, rangeOr(msg)
	case neg:
		return -u, msg
	}
	return u, msg
}

// rangeOr returns msg, the message of a number that is not whole, or else
// the message of a number past the range of 64 bits, as chk_converror of
// bash chooses.
func rangeOr(msg string) string {
	if msg != "" {
		return msg
	}
	return "Numerical result out of range"
}

// scanPrintfInt reads the sign and the digits of an integer argument of
// printf: decimal, octal after a 0, or hex after 0x. It returns the sign,
// the value of the digits, true when they are past the range of 64 bits,
// and a message when the argument is not a whole number. The value is the
// part that it read.
func scanPrintfInt(a string) (neg bool, u uint64, big bool, msg string) {
	t := strings.TrimLeft(a, " \t\n\v\f\r")
	if t != "" && (t[0] == '-' || t[0] == '+') {
		neg = t[0] == '-'
		t = t[1:]
	}
	base := 10
	switch {
	case len(t) > 1 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X'):
		base = 16
		t = t[2:]
		if t == "" || !isDigitOf(t[0], 16) {
			return neg, 0, false, invalidNumber(a)
		}
	case len(t) > 1 && t[0] == '0':
		base = 8
	}
	end := 0
	for end < len(t) && isDigitOf(t[end], base) {
		end++
	}
	if end == 0 {
		return neg, 0, false, invalidNumber(a)
	}
	u, err := strconv.ParseUint(t[:end], base, 64)
	big = err != nil
	if end < len(t) {
		return neg, u, big, invalidNumber(a)
	}
	return neg, u, big, ""
}

// invalidNumber returns the message of the argument a that is not a whole
// number, as sh_invalidnum of bash words it from the start of a.
func invalidNumber(a string) string {
	switch {
	case len(a) > 1 && a[0] == '0' && a[1] >= '0' && a[1] <= '9':
		return "invalid octal number"
	case len(a) > 1 && a[0] == '0' && a[1] == 'x':
		return "invalid hex number"
	}
	return "invalid number"
}

// isDigitOf reports whether c is a digit in base.
func isDigitOf(c byte, base int) bool {
	switch base {
	case 8:
		return c >= '0' && c <= '7'
	case 16:
		_, ok := hexValue(c)
		return ok
	}
	return c >= '0' && c <= '9'
}

// floatArg reads the next argument as a floating point number.
func (p *printer) floatArg() float64 {
	a, ok := p.arg()
	if !ok {
		return 0
	}
	if len(a) > 0 && (a[0] == '\'' || a[0] == '"') {
		n, _ := p.parseInt(a)
		return float64(n)
	}
	t := strings.TrimLeft(a, " \t\n\v\f\r")
	end := floatPrefix(t)
	if end == 0 {
		p.errorf("%s: invalid number", a)
		p.status = 1
		return 0
	}
	v, err := strconv.ParseFloat(t[:end], 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		p.errorf("%s: invalid number", a)
		p.status = 1
		return 0
	}
	if end < len(t) {
		p.errorf("%s: invalid number", a)
		p.status = 1
	}
	return v
}

// floatPrefix returns the length of the number at the start of t, as
// strtod reads it: a decimal or hex number with an exponent, inf, or nan.
func floatPrefix(t string) int {
	i := 0
	if i < len(t) && (t[i] == '+' || t[i] == '-') {
		i++
	}
	lower := strings.ToLower(t[i:])
	for _, word := range []string{"infinity", "inf", "nan"} {
		if strings.HasPrefix(lower, word) {
			return i + len(word)
		}
	}
	base := 10
	if strings.HasPrefix(lower, "0x") {
		base = 16
		i += 2
	}
	start := i
	for i < len(t) && isDigitOf(t[i], base) {
		i++
	}
	if i < len(t) && t[i] == '.' {
		i++
		for i < len(t) && isDigitOf(t[i], base) {
			i++
		}
	}
	if i == start || i == start+1 && t[start] == '.' {
		if base == 16 {
			return start - 1
		}
		return 0
	}
	exp := byte('e')
	if base == 16 {
		exp = 'p'
	}
	if i < len(t) && (t[i]|0x20) == exp {
		j := i + 1
		if j < len(t) && (t[j] == '+' || t[j] == '-') {
			j++
		}
		k := j
		for k < len(t) && t[k] >= '0' && t[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	return i
}

// formatInt formats n as %d does in C.
func formatInt(spec convSpec, n int64) string {
	if spec.hasPrec && spec.prec == 0 && n == 0 {
		return signOf(spec, false)
	}
	digits := strconv.FormatUint(uint64(n), 10)
	neg := n < 0
	if neg {
		digits = strconv.FormatUint(-uint64(n), 10)
	}
	return zeroPad(spec, signOf(spec, neg), digits)
}

// signOf returns the sign that a number takes: "-" for a negative number,
// and "+" or " " with the flags + and space.
func signOf(spec convSpec, neg bool) string {
	switch {
	case neg:
		return "-"
	case spec.has('+'):
		return "+"
	case spec.has(' '):
		return " "
	}
	return ""
}

// zeroPad pads the digits of a number to its precision with zeros, or to
// its width with the flag 0, after its sign or prefix.
func zeroPad(spec convSpec, prefix, digits string) string {
	if spec.hasPrec && len(digits) < spec.prec {
		digits = strings.Repeat("0", spec.prec-len(digits)) + digits
	}
	if spec.has('0') && !spec.has('-') && !spec.hasPrec && spec.hasWidth {
		if n := spec.width - len(prefix) - len(digits); n > 0 {
			digits = strings.Repeat("0", n) + digits
		}
	}
	return prefix + digits
}

// formatUint formats n as %o, %u, %x or %X does in C.
func formatUint(spec convSpec, conv byte, n uint64) string {
	if spec.hasPrec && spec.prec == 0 && n == 0 {
		if conv == 'o' && spec.has('#') {
			return "0"
		}
		return ""
	}
	var digits, prefix string
	switch conv {
	case 'o':
		digits = strconv.FormatUint(n, 8)
		if spec.has('#') && digits[0] != '0' && (!spec.hasPrec || spec.prec <= len(digits)) {
			digits = "0" + digits
		}
	case 'u':
		digits = strconv.FormatUint(n, 10)
	case 'x', 'X':
		digits = strconv.FormatUint(n, 16)
		if spec.has('#') && n != 0 {
			prefix = "0x"
		}
		if conv == 'X' {
			digits, prefix = strings.ToUpper(digits), strings.ToUpper(prefix)
		}
	}
	return zeroPad(spec, prefix, digits)
}

// formatFloat formats v as a conversion of a floating point number does
// in C.
func formatFloat(spec convSpec, conv byte, v float64) string {
	upper := conv == 'E' || conv == 'F' || conv == 'G' || conv == 'A'
	neg := math.Signbit(v)
	sign := signOf(spec, neg)
	if math.IsInf(v, 0) || math.IsNaN(v) {
		text := "inf"
		if math.IsNaN(v) {
			text = "nan"
		}
		if upper {
			text = strings.ToUpper(text)
		}
		return sign + text
	}
	a := math.Abs(v)
	prec := 6
	if spec.hasPrec {
		prec = spec.prec
	}
	var body string
	switch conv | 0x20 {
	case 'f':
		body = strconv.FormatFloat(a, 'f', prec, 64)
		if spec.has('#') && prec == 0 {
			body += "."
		}
	case 'e':
		body = formatExp(a, prec, spec.has('#'))
	case 'g':
		body = formatG(a, prec, spec.has('#'))
	case 'a':
		body = formatHexFloat(a, spec)
	}
	if upper {
		body = strings.ToUpper(body)
	}
	if spec.has('0') && !spec.has('-') && spec.hasWidth {
		if n := spec.width - len(sign) - len(body); n > 0 {
			prefix := ""
			if conv|0x20 == 'a' {
				prefix, body = body[:2], body[2:]
			}
			body = prefix + strings.Repeat("0", n) + body
		}
	}
	return sign + body
}

// formatExp formats a as %e does in C, with at least two digits in the
// exponent.
func formatExp(a float64, prec int, alt bool) string {
	body := strconv.FormatFloat(a, 'e', prec, 64)
	if alt && prec == 0 {
		mant, exp, _ := strings.Cut(body, "e")
		body = mant + ".e" + exp
	}
	return body
}

// formatG formats a as %g does in C: as %e when the exponent is below -4
// or not below the precision, and as %f otherwise, without the zeros at
// the end unless alt is true.
func formatG(a float64, prec int, alt bool) string {
	if prec == 0 {
		prec = 1
	}
	exp := 0
	if a != 0 {
		e := strconv.FormatFloat(a, 'e', prec-1, 64)
		_, es, _ := strings.Cut(e, "e")
		exp, _ = strconv.Atoi(es)
	}
	var body string
	if exp < -4 || exp >= prec {
		body = strconv.FormatFloat(a, 'e', prec-1, 64)
		if !alt {
			mant, e, _ := strings.Cut(body, "e")
			body = trimZeros(mant) + "e" + e
		} else if !strings.Contains(body, ".") {
			mant, e, _ := strings.Cut(body, "e")
			body = mant + ".e" + e
		}
		return body
	}
	body = strconv.FormatFloat(a, 'f', prec-1-exp, 64)
	if !alt {
		return trimZeros(body)
	}
	if !strings.Contains(body, ".") {
		body += "."
	}
	return body
}

// trimZeros removes the zeros at the end of the fraction of a number, and
// the point when nothing follows it.
func trimZeros(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

// formatHexFloat formats a as %a does in bash, whose numbers are the long
// double of x86: the first hex digit holds the top four bits of the
// mantissa, from 8 to f.
func formatHexFloat(a float64, spec convSpec) string {
	if a == 0 {
		if spec.hasPrec && spec.prec > 0 {
			return "0x0." + strings.Repeat("0", spec.prec) + "p+0"
		}
		return "0x0p+0"
	}
	frac, exp := math.Frexp(a)
	// frac is in [0.5, 1). Its first hex digit holds four bits, from 8 to
	// f, and the exponent counts the other ones.
	mant := uint64(math.Ldexp(frac, 64))
	exp -= 4
	digits := strconv.FormatUint(mant, 16)
	first, rest := digits[:1], strings.TrimRight(digits[1:], "0")
	if spec.hasPrec {
		if spec.prec < len(rest) {
			rest = rest[:spec.prec]
		} else {
			rest += strings.Repeat("0", spec.prec-len(rest))
		}
	}
	body := "0x" + first
	if rest != "" || spec.has('#') {
		body += "." + rest
	}
	sign := "+"
	if exp < 0 {
		sign, exp = "-", -exp
	}
	return body + "p" + sign + strconv.Itoa(exp)
}

// printfB expands the escapes of an argument of %b, as echo -e does, with
// an octal number after \ or \0. It returns whether the text held \c,
// which ends the output of printf.
func (p *printer) printfB(text string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '\\' || i+1 >= len(text) {
			b.WriteByte(c)
			continue
		}
		e := text[i+1]
		switch {
		case e == 'c':
			return b.String(), true
		case e == '0':
			n, v := 2, 0
			for n < 5 && i+n < len(text) && text[i+n] >= '0' && text[i+n] <= '7' {
				v = v*8 + int(text[i+n]-'0')
				n++
			}
			b.WriteByte(byte(v))
			i += n - 1
		case e >= '1' && e <= '7':
			out, n := formatEscape(text[i:], p.enc)
			b.WriteString(out)
			i += n - 1
		case e == '\'' || e == '"' || e == '?':
			b.WriteByte('\\')
			b.WriteByte(e)
			i++
		default:
			out, n := formatEscape(text[i:], p.enc)
			p.escapeError(text[i:], n)
			b.WriteString(out)
			i += n - 1
		}
	}
	return b.String(), false
}

// printfQuote quotes text as %q does: as two single quotes when it is
// empty, as $'...' when it holds a character that does not print, and
// else with backslashes, or with alt, for %#q, in single quotes. In a
// locale of UTF-8, a character of UTF-8 prints, and a byte that is not
// valid UTF-8 does not. In another locale, no byte above 127 prints.
func printfQuote(text string, alt, utf8 bool) string {
	if text == "" {
		return "''"
	}
	if printfUnprintable(text, utf8) {
		return printfANSIQuote(text, utf8)
	}
	if alt {
		return expand.QuoteShell(text)
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch c {
		case ' ', '\'', '"', '\\', '|', '&', ';', '(', ')', '<', '>', '!', '{', '}',
			'*', '[', ']', '?', '^', '$', '`', ',':
			b.WriteByte('\\')
		case '#':
			if i == 0 {
				b.WriteByte('\\')
			}
		case '~':
			if i == 0 || text[i-1] == ':' || text[i-1] == '=' {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// printfUnprintable reports whether text holds a character that does not
// print, as ansic_shouldquote of bash finds it.
func printfUnprintable(text string, utf8Locale bool) bool {
	for i := 0; i < len(text); {
		r, size := rune(text[i]), 1
		if utf8Locale {
			r, size = utf8.DecodeRuneInString(text[i:])
		}
		if !printableRune(r, size, utf8Locale) {
			return true
		}
		i += size
	}
	return false
}

// printableRune reports whether the character r, of size bytes, prints:
// not a control character of ASCII or of Latin-1, not a byte that is not
// valid UTF-8, and outside UTF-8 not a byte above 127.
func printableRune(r rune, size int, utf8Locale bool) bool {
	switch {
	case r < 0x20 || r == 0x7f:
		return false
	case !utf8Locale:
		return r < 0x7f
	}
	return !(r >= 0x80 && r < 0xa0) && !(r == utf8.RuneError && size == 1)
}

// printfANSIQuote quotes text as $'...', as ansic_quote of bash: each byte
// of a character that does not print is an octal escape.
func printfANSIQuote(text string, utf8Locale bool) string {
	var b strings.Builder
	b.WriteString("$'")
	for i := 0; i < len(text); {
		r, size := rune(text[i]), 1
		if utf8Locale {
			r, size = utf8.DecodeRuneInString(text[i:])
		}
		switch c := text[i]; {
		case c == '\a':
			b.WriteString(`\a`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == 0x1b:
			b.WriteString(`\E`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\v':
			b.WriteString(`\v`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\'':
			b.WriteString(`\'`)
		case !printableRune(r, size, utf8Locale):
			for _, c := range []byte(text[i : i+size]) {
				b.WriteString(`\` + string('0'+c>>6) + string('0'+c>>3&7) + string('0'+c&7))
			}
		default:
			b.WriteString(text[i : i+size])
		}
		i += size
	}
	b.WriteByte('\'')
	return b.String()
}

// timeArg formats the next argument as a time with the layout of
// strftime, for %(layout)T. The argument is seconds since the epoch, -1
// for now, and -2 for the time when the shell started. No argument is
// now.
func (p *printer) timeArg(layout string) string {
	var t time.Time
	a, ok := p.arg()
	n := int64(-1)
	if ok {
		var msg string
		n, msg = p.parseInt(a)
		if msg != "" {
			p.errorf("%s: %s", a, msg)
			p.status = 1
		}
	}
	switch n {
	case -1:
		t = time.Now()
	case -2:
		t = p.s.started
	default:
		t = time.Unix(n, 0)
	}
	if layout == "" {
		layout = "%X"
	}
	text := strftime(layout, t.In(p.s.location(t)))
	if len(text) >= 128 {
		// bash formats the time into a buffer of 128 bytes, and strftime
		// of C gives nothing when the text and its NUL do not fit.
		return ""
	}
	return text
}

// location returns the time zone that $TZ names, as a name of the zone
// database or in the form of POSIX, or the local time zone, as it stands at
// the time t: a zone of POSIX with a time of summer has the offset of t.
// Only an exported TZ counts, as in bash, where the C library reads TZ from
// the environment.
func (s *Shell) location(t time.Time) *time.Location {
	v := s.vars.lookup("TZ")
	if v == nil || !v.exported || v.kind != expand.Scalar {
		return time.Local
	}
	tz, ok := v.scalar()
	if !ok {
		return time.Local
	}
	switch tz {
	case "", "UTC", "UTC0", "GMT", "GMT0", ":UTC":
		return time.UTC
	}
	if loc, err := time.LoadLocation(strings.TrimPrefix(tz, ":")); err == nil {
		return loc
	}
	if loc, ok := posixZone(tz, t); ok {
		return loc
	}
	return time.Local
}
