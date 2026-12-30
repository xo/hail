// Package printf is the applet printf, which follows printf of GNU
// coreutils (D47, D51). The shell keeps its builtin printf, which follows
// bash. This applet runs for a link to hail or as a standalone binary. The
// two share the formatting of numbers in internal/cformat (W81) and
// internal/ldouble.
//
// GNU printf takes no flags. --help and --version count only as the sole
// argument, and a first argument -- is skipped. The format is used again
// while arguments are left. A conversion can name its argument, as in
// %2$s. GNU reads and formats floating point numbers as a long double, and
// so does this applet.
package printf

import (
	"bufio"
	"context"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/cformat"
	"github.com/xo/hail/internal/ldouble"
	"github.com/xo/hail/internal/numeric"
)

// Printf is the applet printf.
var Printf = &applet.Command{Name: "printf", Run: run}

// run runs printf.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 1 && (args[0] == "--help" || args[0] == "--version") {
		_, res, _ := inv.Parse(applet.Spec{
			Usage:    "write the arguments under the control of the format",
			Operands: "FORMAT [ARGUMENT]...",
		})
		return res
	}
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		return inv.Usage(1, "missing operand")
	}
	p := &printer{
		inv:  inv,
		out:  bufio.NewWriter(inv.Stdout),
		args: args[1:],
		utf8: inv.UTF8(),
	}
	err := p.run(ctx, args[0])
	var fe *fatalError
	switch {
	case errors.As(err, &fe):
		if ferr := p.out.Flush(); ferr != nil {
			return inv.WriteError(ferr)
		}
		inv.Errorf("%s", fe.msg)
		return applet.Exit(1)
	case err != nil && !errors.Is(err, errStop):
		return applet.Exit(1)
	}
	if err := p.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(p.status)
}

// errStop ends the output after \c.
var errStop = errors.New("stop")

// fatalError is an error that ends printf at once, with status 1.
type fatalError struct {
	msg string
}

func (e *fatalError) Error() string {
	return e.msg
}

// printer writes the output of one run.
type printer struct {
	inv  *applet.Invocation
	out  *bufio.Writer
	args []string
	utf8 bool
	// signs holds the signs of the locale of numbers, once a conversion needs
	// them.
	signs *numeric.Locale
	// base is the index of the first argument of the current pass of the
	// format, next the index of the next argument without a number, from
	// base, and used the count of arguments that the pass used.
	base, next, used int
	// status is 1 after an error in an argument.
	status int
}

// run writes the format format once, and again while arguments are left.
func (p *printer) run(ctx context.Context, format string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.next, p.used = 0, 0
		if err := p.pass(format); err != nil {
			return err
		}
		if p.used == 0 {
			if p.base < len(p.args) {
				p.inv.Errorf("warning: ignoring excess arguments, starting with %s", p.inv.Quote(p.args[p.base]))
			}
			return nil
		}
		p.base += p.used
		if p.base >= len(p.args) {
			return nil
		}
	}
}

// arg returns the argument n of the pass, from 1, or the next one when n
// is 0, and whether it exists.
func (p *printer) arg(n int) (string, bool) {
	if n == 0 {
		p.next++
		n = p.next
	}
	p.used = max(p.used, n)
	if i := p.base + n - 1; i < len(p.args) {
		return p.args[i], true
	}
	return "", false
}

// pass writes the format once.
func (p *printer) pass(f string) error {
	for i := 0; i < len(f); {
		switch f[i] {
		case '\\':
			n, err := p.escape(f[i:], false)
			if err != nil {
				return err
			}
			i += n
		case '%':
			n, err := p.conversion(f[i:])
			if err != nil {
				return err
			}
			i += n
		default:
			j := i + 1
			for j < len(f) && f[j] != '\\' && f[j] != '%' {
				j++
			}
			p.out.WriteString(f[i:j])
			i = j
		}
	}
	return nil
}

// escape writes the escape at the start of s, and returns its length. In
// the argument of %b, b is true, and an octal number takes up to three
// digits after a 0.
func (p *printer) escape(s string, b bool) (int, error) {
	if len(s) == 1 {
		p.out.WriteByte('\\')
		return 1, nil
	}
	c := s[1]
	if v, ok := simpleEscape(c); ok {
		p.out.WriteByte(v)
		return 2, nil
	}
	switch c {
	case 'c':
		return 0, errStop
	case 'x':
		v, n := digits(s[2:], 16, 2)
		if n == 0 {
			return 0, &fatalError{"missing hexadecimal number in escape"}
		}
		p.out.WriteByte(byte(v))
		return 2 + n, nil
	case 'u', 'U':
		size := 4
		if c == 'U' {
			size = 8
		}
		v, n := digits(s[2:], 16, size)
		if n < size {
			return 0, &fatalError{"missing hexadecimal number in escape"}
		}
		if v >= 0xd800 && v <= 0xdfff {
			return 0, &fatalError{"invalid universal character name \\" + string(c) + pad0(strconv.FormatUint(v, 16), size)}
		}
		switch {
		case v < 0x80:
			p.out.WriteByte(byte(v))
		case p.utf8 && v <= utf8.MaxRune:
			p.out.WriteRune(rune(v))
		default:
			p.out.WriteString("\\" + string(c) + pad0(strings.ToUpper(strconv.FormatUint(v, 16)), size))
		}
		return 2 + size, nil
	}
	if c >= '0' && c <= '7' {
		v, n := digits(s[1:], 8, 3)
		if b && c == '0' {
			v, n = digits(s[2:], 8, 3)
			n++
		}
		p.out.WriteByte(byte(v))
		return 1 + n, nil
	}
	p.out.WriteByte('\\')
	p.out.WriteByte(c)
	return 2, nil
}

// simpleEscape returns the byte of the escape \c of one letter.
func simpleEscape(c byte) (byte, bool) {
	switch c {
	case '"', '\\':
		return c, true
	case 'a':
		return '\a', true
	case 'b':
		return '\b', true
	case 'e':
		return 0x1b, true
	case 'f':
		return '\f', true
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case 'v':
		return '\v', true
	}
	return 0, false
}

// digits reads up to max digits of the base base at the start of s, and
// returns their value and their count.
func digits(s string, base, max int) (uint64, int) {
	var v uint64
	n := 0
	for n < max && n < len(s) {
		d, ok := digitValue(s[n], base)
		if !ok {
			break
		}
		v = v*uint64(base) + uint64(d)
		n++
	}
	return v, n
}

// digitValue returns the value of the digit c in the base base.
func digitValue(c byte, base int) (int, bool) {
	var d int
	switch {
	case c >= '0' && c <= '9':
		d = int(c - '0')
	case c >= 'a' && c <= 'f':
		d = int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		d = int(c-'A') + 10
	default:
		return 0, false
	}
	return d, d < base
}

// pad0 pads s with zeros on the left to n digits.
func pad0(s string, n int) string {
	if len(s) < n {
		return strings.Repeat("0", n-len(s)) + s
	}
	return s
}

// flagsOf holds the flags that each conversion takes, as GNU printf
// checks them.
var flagsOf = map[byte]string{
	'd': "-+ 0'", 'i': "-+ 0'", 'u': "-+ 0'",
	'o': "-+ #0", 'x': "-+ #0", 'X': "-+ #0",
	'f': "-+ #0'", 'F': "-+ #0'", 'g': "-+ #0'", 'G': "-+ #0'",
	'e': "-+ #0", 'E': "-+ #0", 'a': "-+ #0", 'A': "-+ #0",
	'c': "-+ ", 's': "-+ ", 'b': "", 'q': "",
}

// conversion writes the conversion at the start of f, which starts with
// %, and returns its length.
func (p *printer) conversion(f string) (int, error) {
	if len(f) > 1 && f[1] == '%' {
		p.out.WriteByte('%')
		return 2, nil
	}
	i := 1
	invalid := func() (int, error) {
		end := min(i+1, len(f))
		return 0, &fatalError{f[:end] + ": invalid conversion specification"}
	}
	argNum, n, ok := position(f[i:])
	if !ok {
		return 0, &fatalError{f[:i+n] + ": invalid conversion specification"}
	}
	i += n
	start := i
	for i < len(f) && strings.IndexByte("-+ #0'", f[i]) >= 0 {
		i++
	}
	spec := cformat.Spec{Flags: f[start:i]}
	starWidth, starPrec := false, false
	widthArg, precArg := 0, 0
	if i < len(f) && f[i] == '*' {
		i++
		starWidth = true
		m, n, ok := position(f[i:])
		i += n
		if !ok {
			return invalid()
		}
		widthArg = m
	} else {
		j := i
		for i < len(f) && f[i] >= '0' && f[i] <= '9' {
			i++
		}
		if i > j {
			spec.HasWidth = true
			spec.Width = atoiClamp(f[j:i])
		}
	}
	if i < len(f) && f[i] == '.' {
		i++
		spec.HasPrec = true
		if i < len(f) && f[i] == '*' {
			i++
			starPrec = true
			m, n, ok := position(f[i:])
			i += n
			if !ok {
				return invalid()
			}
			precArg = m
		} else {
			j := i
			for i < len(f) && f[i] >= '0' && f[i] <= '9' {
				i++
			}
			spec.Prec = atoiClamp(f[j:i])
		}
	}
	// sized is true after a letter of the size of a type of C, which the
	// conversions of the shell do not take.
	sized := false
	for i < len(f) && strings.IndexByte("hlLjzt", f[i]) >= 0 {
		i++
		sized = true
	}
	if i >= len(f) {
		return invalid()
	}
	conv := f[i]
	allowed, ok := flagsOf[conv]
	if !ok || strings.Trim(spec.Flags, allowed) != "" {
		return invalid()
	}
	if (conv == 'b' || conv == 'q') && (sized || spec.HasWidth || spec.HasPrec || starWidth) ||
		conv == 'c' && spec.HasPrec {
		return invalid()
	}
	if starWidth {
		a, _ := p.arg(widthArg)
		w, ok := p.starValue(a)
		if !ok {
			return 0, &fatalError{"invalid field width: " + p.inv.Quote(a)}
		}
		spec.HasWidth = true
		spec.Width = w
		if w < 0 {
			spec.Flags += "-"
			spec.Width = -w
		}
	}
	if starPrec {
		a, _ := p.arg(precArg)
		v, ok := p.starValue(a)
		if !ok {
			return 0, &fatalError{"invalid precision: " + p.inv.Quote(a)}
		}
		spec.Prec = v
		if v < 0 {
			spec.HasPrec = false
			spec.Prec = 0
		}
	}
	if strings.IndexByte("fFeEgGaA", conv) >= 0 || spec.Has('\'') {
		spec.Locale = p.numbers()
	}
	a, have := p.arg(argNum)
	switch conv {
	case 'd', 'i':
		p.pad(spec, cformat.Int(spec, p.intArg(a, have)))
	case 'o', 'u', 'x', 'X':
		p.pad(spec, cformat.Uint(spec, conv, p.uintArg(a, have)))
	case 'f', 'F', 'e', 'E', 'g', 'G', 'a', 'A':
		v, nan := p.floatArg(a, have, spec.Locale)
		if nan {
			p.out.WriteString(ldouble.FormatNaN(spec, conv, v.Signbit()))
			break
		}
		p.out.WriteString(ldouble.Format(spec, conv, v))
	case 'c':
		c := "\x00"
		if a != "" {
			c = a[:1]
		}
		p.pad(spec, c)
	case 's':
		if spec.HasPrec && spec.Prec < len(a) {
			a = a[:spec.Prec]
		}
		p.pad(spec, a)
	case 'q':
		p.out.WriteString(applet.QuoteFile(a, p.utf8))
	case 'b':
		for j := 0; j < len(a); {
			if a[j] != '\\' {
				p.out.WriteByte(a[j])
				j++
				continue
			}
			n, err := p.escape(a[j:], true)
			if err != nil {
				return 0, err
			}
			j += n
		}
	}
	return i + 1, nil
}

// position reads the number N of N$ at the start of s. It returns 0 and
// a length of 0 when s does not start with one, and false for 0$.
func position(s string) (int, int, bool) {
	j := 0
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == 0 || j >= len(s) || s[j] != '$' {
		return 0, 0, true
	}
	n := atoiClamp(s[:j])
	return n, j + 1, n > 0
}

// atoiClamp reads the digits s, and gives math.MaxInt32 for a larger
// number.
func atoiClamp(s string) int {
	n := 0
	for _, c := range []byte(s) {
		n = n*10 + int(c-'0')
		if n > math.MaxInt32 {
			return math.MaxInt32
		}
	}
	return n
}

// numbers returns the signs of the locale of numbers. It asks for them once.
func (p *printer) numbers() numeric.Locale {
	if p.signs == nil {
		l := p.inv.Numbers()
		p.signs = &l
	}
	return *p.signs
}

// starValue reads the argument a of a width or a precision of *. It is not
// ok when the value does not fit an int of C.
func (p *printer) starValue(a string) (int, bool) {
	v := p.intArg(a, true)
	if v < math.MinInt32 || v > math.MaxInt32 {
		return 0, false
	}
	return int(v), true
}

// pad writes text, padded with spaces to the width of spec, in bytes.
func (p *printer) pad(spec cformat.Spec, text string) {
	n := spec.Width - len(text)
	switch {
	case !spec.HasWidth || n <= 0:
		p.out.WriteString(text)
	case spec.Has('-'):
		p.out.WriteString(text)
		p.out.WriteString(strings.Repeat(" ", n))
	default:
		p.out.WriteString(strings.Repeat(" ", n))
		p.out.WriteString(text)
	}
}

// fail writes the error of the argument a and the text text, and sets the
// status to 1.
func (p *printer) fail(a, text string) {
	p.inv.Errorf("%s: %s", p.inv.Quote(a), text)
	p.status = 1
}

// charValue returns the value of an argument that starts with a quote: the
// code of the character after it. It is not ok when no character follows.
func (p *printer) charValue(a string) (int64, bool) {
	rest := a[1:]
	if rest == "" {
		return 0, false
	}
	v, n := int64(rest[0]), 1
	if p.utf8 {
		if r, size := utf8.DecodeRuneInString(rest); r != utf8.RuneError || size > 1 {
			v, n = int64(r), size
		}
	}
	if n < len(rest) {
		p.inv.Errorf("warning: %s: character(s) following character constant have been ignored", p.inv.Quote(rest[n:]))
	}
	return v, true
}

// intArg reads the argument a as a signed integer, as strtoimax reads it
// with the base 0.
func (p *printer) intArg(a string, have bool) int64 {
	if !have {
		return 0
	}
	if a != "" && (a[0] == '\'' || a[0] == '"') {
		v, ok := p.charValue(a)
		if !ok {
			p.fail(a, "expected a numeric value")
		}
		return v
	}
	neg, u, end, over := scanInt(a)
	var v int64
	switch {
	case neg && (over || u > 1<<63):
		v, over = math.MinInt64, true
	case !neg && (over || u > math.MaxInt64):
		v, over = math.MaxInt64, true
	case neg:
		v = -int64(u)
	default:
		v = int64(u)
	}
	p.check(a, end, over)
	return v
}

// uintArg reads the argument a as an unsigned integer, as strtoumax reads
// it with the base 0: a minus sign negates the value modulo 2^64.
func (p *printer) uintArg(a string, have bool) uint64 {
	if !have {
		return 0
	}
	if a != "" && (a[0] == '\'' || a[0] == '"') {
		v, ok := p.charValue(a)
		if !ok {
			p.fail(a, "expected a numeric value")
		}
		return uint64(v)
	}
	neg, u, end, over := scanInt(a)
	if over {
		u = math.MaxUint64
	} else if neg {
		u = -u
	}
	p.check(a, end, over)
	return u
}

// check writes the error of a number read from the argument a up to the
// index end, or that overflowed.
func (p *printer) check(a string, end int, over bool) {
	switch {
	case end == 0:
		p.fail(a, "expected a numeric value")
	case over:
		p.fail(a, "Numerical result out of range")
	case end < len(a):
		p.fail(a, "value not completely converted")
	}
}

// scanInt reads an integer at the start of a as strtoumax does with the
// base 0: white space, a sign, and a decimal, octal or hex number. end is
// the index after the number, or 0 when a holds no number.
func scanInt(a string) (neg bool, u uint64, end int, over bool) {
	i := 0
	for i < len(a) && strings.IndexByte(" \t\n\v\f\r", a[i]) >= 0 {
		i++
	}
	if i < len(a) && (a[i] == '+' || a[i] == '-') {
		neg = a[i] == '-'
		i++
	}
	base := 10
	switch {
	case i+1 < len(a) && a[i] == '0' && (a[i+1]|0x20) == 'x':
		if i+2 < len(a) {
			if _, ok := digitValue(a[i+2], 16); ok {
				base, i = 16, i+2
				break
			}
		}
		// "0x" with no hex digit is the number 0, and x is left.
		return neg, 0, i + 1, false
	case i < len(a) && a[i] == '0':
		base = 8
	}
	start := i
	for i < len(a) {
		d, ok := digitValue(a[i], base)
		if !ok {
			break
		}
		if u > (math.MaxUint64-uint64(d))/uint64(base) {
			over = true
		}
		u = u*uint64(base) + uint64(d)
		i++
	}
	if i == start {
		return false, 0, 0, false
	}
	return neg, u, i, over
}

// floatArg reads the argument a as a long double, as strtold reads it. nan
// is true for a value that is not a number, such as "nan", and the value
// then holds only its sign. The number has the decimal sign of the locale l, or a
// point.
func (p *printer) floatArg(a string, have bool, l numeric.Locale) (v *big.Float, nan bool) {
	if !have {
		return ldouble.New(), false
	}
	if a != "" && (a[0] == '\'' || a[0] == '"') {
		c, ok := p.charValue(a)
		if !ok {
			p.fail(a, "expected a numeric value")
		}
		return ldouble.New().SetInt64(c), false
	}
	v, n, err := ldouble.Long.Scan(l.Swap(a))
	n = l.Offset(a, n)
	if n < len(a) && l.Point != "" {
		// GNU printf then reads the argument with a point, and takes the
		// reading that ends later.
		if v2, n2, err2 := ldouble.Long.Scan(a); n2 > n {
			v, n, err = v2, n2, err2
		}
	}
	p.check(a, n, errors.Is(err, ldouble.ErrRange))
	return v, errors.Is(err, ldouble.ErrNaN)
}
