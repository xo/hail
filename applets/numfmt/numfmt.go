// Package numfmt is the applet numfmt, which follows numfmt of GNU
// coreutils (D47, D51). It reads numbers in fields of lines, or in its
// operands, scales them to and from units such as K and Mi, and writes
// them again.
//
// numfmt computes in the long double of x86, as the reference does,
// through the package ldouble. The locale gives the decimal sign and the sign
// of the thousands, which --grouping writes. The locale C has none.
package numfmt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"math/big"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/ranges"
	"github.com/xo/hail/internal/ldouble"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Numfmt is the applet numfmt.
var Numfmt = &applet.Command{Name: "numfmt", Run: run}

// scale is a UNIT of --from and --to.
type scale int

// The units.
const (
	scaleNone scale = iota
	scaleAuto
	scaleSI
	scaleIEC
	scaleIECI
)

// rounding is a METHOD of --round.
type rounding int

// The methods.
const (
	roundUp rounding = iota
	roundDown
	roundFromZero
	roundTowardsZero
	roundNearest
)

// The modes of --invalid.
const (
	invalidAbort = iota
	invalidFail
	invalidWarn
	invalidIgnore
)

// The words of the flags that take one of a list.
var (
	fromWords    = []string{"none", "auto", "si", "iec", "iec-i"}
	fromValues   = []int{int(scaleNone), int(scaleAuto), int(scaleSI), int(scaleIEC), int(scaleIECI)}
	toWords      = []string{"none", "si", "iec", "iec-i"}
	toValues     = []int{int(scaleNone), int(scaleSI), int(scaleIEC), int(scaleIECI)}
	roundWords   = []string{"up", "down", "from-zero", "towards-zero", "nearest"}
	invalidWords = []string{"abort", "fail", "warn", "ignore"}
)

// options holds what the flags of numfmt ask for.
type options struct {
	from, to         scale
	fromUnit, toUnit uint64
	round            rounding
	invalid          int
	padding          int64
	header           uint64
	fields           ranges.List
	delim            string
	suffix           string
	unitSep          string
	format           string

	paddingSet, formatSet, fieldSet, delimSet, unitSepSet bool
	grouping, zero, debug                                 bool
}

// errAbort ends numfmt after a number that it cannot convert, with
// --invalid=abort.
var errAbort = errors.New("abort")

// numfmt is one run of numfmt.
type numfmt struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	f   format
	out *bufio.Writer
	// utf8 is true when the locale has characters of more than one byte.
	utf8 bool
	// numbers holds the signs of the locale of numbers.
	numbers numeric.Locale
	// failed is set when a number could not be converted.
	failed bool
}

// run runs numfmt.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{fromUnit: 1, toUnit: 1, round: roundFromZero}
	q := inv.Quote
	stop := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1}
	}
	usage := func(format string, a ...any) error {
		inv.Errorf(format, a...)
		return &applet.Stop{Status: 1, Usage: true}
	}
	choice := func(flag string, words []string, values []int, set func(int)) func(string) error {
		return func(s string) error {
			i := argmatch.Match(s, words, values)
			if i < 0 {
				return argmatch.Fail(inv, 1, flag, s, i, words, values)
			}
			if values != nil {
				set(values[i])
			} else {
				set(i)
			}
			return nil
		}
	}
	unitSize := func(p *uint64) func(string) error {
		return func(s string) error {
			v, ok := parseUnitSize(s)
			if !ok {
				return stop("invalid unit size: %s", q(s))
			}
			*p = v
			return nil
		}
	}
	padding := func(s string) error {
		v, k := strtol(s)
		if k == 0 || k != len(s) || v == 0 {
			return stop("invalid padding value %s", q(s))
		}
		o.padding, o.paddingSet = v, true
		return nil
	}
	header := func(s string) error {
		if s == "" && !argmatch.HasValue(inv.Args[1:], "header") {
			o.header = 1
			return nil
		}
		v, ok := parseCount(s)
		if !ok {
			return stop("invalid header value %s", q(s))
		}
		o.header = v
		return nil
	}
	field := func(s string) error {
		if o.fieldSet {
			return stop("multiple field specifications")
		}
		l, err := ranges.Parse(dashes(s))
		var re *ranges.Error
		if errors.As(err, &re) {
			return usage("%s", rangeMessage(re, q))
		}
		o.fields, o.fieldSet = l, true
		return nil
	}
	delimiter := func(s string) error {
		if _, size := utf8.DecodeRuneInString(s); len(s) > 1 && (!inv.UTF8() || size != len(s)) {
			return stop("the delimiter must be a single character")
		}
		o.delim, o.delimSet = s, true
		return nil
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write numbers again, scaled to or from units such as K and Mi",
		Operands: "[NUMBER]...",
		LongOptions: []string{"from", "from-unit", "to", "to-unit", "round", "padding", "suffix",
			"unit-separator", "grouping", "delimiter", "field", "debug", "format", "invalid",
			"header", "zero-terminated", "help", "version"},
		Flags: ox.Flags().
			Bool("debug", "warn about input that numfmt cannot convert well", ox.Bind(&o.debug)).
			Var("delimiter", "split fields at the character X, not at white space", ox.HookT,
				ox.Default(delimiter), ox.Short("d"), ox.Spec("X")).
			Var("field", "convert the numbers in the fields FIELDS, 1 by default", ox.HookT,
				ox.Default(field), ox.Spec("FIELDS")).
			String("format", "write each number with the printf FORMAT of one %f", ox.Spec("FORMAT"),
				ox.BindSet(&o.format, &o.formatSet)).
			Var("from", "read the units UNIT in the input: none, auto, si, iec or iec-i", ox.HookT,
				ox.Default(choice("--from", fromWords, fromValues, func(v int) { o.from = scale(v) })), ox.Spec("UNIT")).
			Var("from-unit", "count each number of the input in units of N", ox.HookT,
				ox.Default(unitSize(&o.fromUnit)), ox.Spec("N")).
			Bool("grouping", "put the sign of the locale between the thousands", ox.Bind(&o.grouping)).
			Var("header", "copy the first N lines, 1 by default, without a change", ox.HookT,
				ox.Default(header), ox.NoArg(true, ""), ox.OptionalValue("N"), ox.Spec("N")).
			Var("invalid", "on a number that numfmt cannot convert: abort, fail, warn or ignore", ox.HookT,
				ox.Default(choice("--invalid", invalidWords, nil, func(v int) { o.invalid = v })), ox.Spec("MODE")).
			Var("padding", "pad each number to N characters, on the left when N is negative", ox.HookT,
				ox.Default(padding), ox.Spec("N")).
			Var("round", "round with METHOD: up, down, from-zero, towards-zero or nearest", ox.HookT,
				ox.Default(choice("--round", roundWords, nil, func(v int) { o.round = rounding(v) })), ox.Spec("METHOD")).
			String("suffix", "add SUFFIX to each number, and take it in the input", ox.Spec("SUFFIX"), ox.Bind(&o.suffix)).
			String("unit-separator", "put SEP between a number and its unit, and take it in the input",
				ox.Spec("SEP"), ox.BindSet(&o.unitSep, &o.unitSepSet)).
			Var("to", "scale each number to the units UNIT: none, si, iec or iec-i", ox.HookT,
				ox.Default(choice("--to", toWords, toValues, func(v int) { o.to = scale(v) })), ox.Spec("UNIT")).
			Var("to-unit", "write each number in units of N", ox.HookT,
				ox.Default(unitSize(&o.toUnit)), ox.Spec("N")).
			Bool("zero-terminated", "end each line with a NUL byte, not a newline", ox.Short("z"), ox.Bind(&o.zero)),
	})
	if !ok {
		return res
	}
	n := &numfmt{ctx: ctx, inv: inv, o: o, utf8: inv.UTF8()}
	if !n.o.fieldSet {
		n.o.fields = ranges.List{{Lo: 1, Hi: 1}}
	}
	if n.o.formatSet {
		if n.o.grouping {
			inv.Errorf("--grouping cannot be combined with --format")
			return applet.Exit(1)
		}
		f, msg := parseFormat(n.o.format, q)
		if msg != "" {
			inv.Errorf("%s", msg)
			return applet.Exit(1)
		}
		n.f = f
	}
	group := n.o.grouping || n.f.group
	n.numbers = inv.Numbers()
	if group && n.o.to != scaleNone {
		inv.Errorf("grouping cannot be combined with --to")
		return applet.Exit(1)
	}
	if n.o.debug {
		if n.o.from == scaleNone && n.o.to == scaleNone && !n.o.paddingSet && !n.o.formatSet && !n.o.grouping {
			inv.Errorf("no conversion option specified")
		}
		if n.o.unitSepSet && !n.o.delimSet {
			inv.Errorf("field delimiters have higher precedence than unit separators")
		}
		if group && n.numbers.Thousands == "" {
			inv.Errorf("grouping has no effect in this locale")
		}
		if n.f.width != 0 && !n.f.zero && n.o.paddingSet {
			inv.Errorf("--format padding overriding --padding")
		}
		if n.o.header > 0 && len(operands) > 0 {
			inv.Errorf("--header ignored with command-line input")
		}
	}
	if n.f.width != 0 && !n.f.zero {
		// The width of --format pads as --padding does. With the flag
		// 0, it pads the digits with zeros instead.
		n.o.padding = n.f.width
	}
	n.out = bufio.NewWriterSize(inv.Stdout, 64*1024)
	err := n.all(operands)
	if ferr := n.out.Flush(); ferr != nil && err == nil {
		err = ferr
	}
	switch {
	case errors.Is(err, errAbort):
		return applet.Exit(2)
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		return inv.WriteError(err)
	}
	if n.failed && n.o.debug {
		inv.Errorf("failed to convert some of the input numbers")
	}
	if n.failed && n.o.invalid == invalidFail {
		return applet.Exit(2)
	}
	return applet.Exit(0)
}

// rangeMessage returns the message of the reference for the error re in
// the list of --field.
func rangeMessage(re *ranges.Error, q func(string) string) string {
	switch re.Kind {
	case ranges.Decreasing:
		return "invalid decreasing range"
	case ranges.NoEndpoint:
		return "invalid range with no endpoint: -"
	case ranges.BadRange:
		return "invalid field range"
	case ranges.Invalid:
		return "invalid field value " + q(re.Text)
	case ranges.TooLarge:
		return "field number " + q(re.Text) + " is too large"
	}
	return "fields are numbered from 1"
}

// dashes returns the list s of --field with each item that is a dash
// alone, which means every field, written as "1-".
func dashes(s string) string {
	var b strings.Builder
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != ',' && s[i] != ' ' && s[i] != '\t' {
			continue
		}
		if s[start:i] == "-" {
			b.WriteString("1-")
		} else {
			b.WriteString(s[start:i])
		}
		if i < len(s) {
			b.WriteByte(s[i])
		}
		start = i + 1
	}
	return b.String()
}

// all converts the operands, or the lines of the standard input when there
// are none.
func (n *numfmt) all(operands []string) error {
	eol := byte('\n')
	if n.o.zero {
		eol = 0
	}
	for _, s := range operands {
		if err := n.ctx.Err(); err != nil {
			return err
		}
		if err := n.line([]byte(s), eol, true); err != nil {
			return err
		}
	}
	if len(operands) > 0 {
		return nil
	}
	r := bufio.NewReaderSize(n.inv.Stdin, 64*1024)
	for k := uint64(0); ; k++ {
		if err := n.ctx.Err(); err != nil {
			return err
		}
		line, err := r.ReadBytes(eol)
		if len(line) > 0 {
			var werr error
			if k < n.o.header {
				// The reference writes a line of the header up to its
				// first NUL byte, which drops the end of a line of -z.
				if i := bytes.IndexByte(line, 0); i >= 0 {
					line = line[:i]
				}
				_, werr = n.out.Write(line)
			} else {
				term := line[len(line)-1] == eol
				if term {
					line = line[:len(line)-1]
				}
				werr = n.line(line, eol, term)
			}
			if werr != nil {
				return werr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// blank returns the length of the character at the start of s when it
// separates fields that no delimiter splits, and 0 for another character.
func (n *numfmt) blank(s []byte) int {
	switch {
	case len(s) == 0:
		return 0
	case s[0] == ' ' || s[0] == '\t' || s[0] == '\n':
		return 1
	case s[0] < utf8.RuneSelf || !n.utf8:
		return 0
	}
	switch r, size := utf8.DecodeRune(s); {
	case noBreak(r):
		return 0
	case unicode.Is(unicode.Zs, r):
		return size
	}
	return 0
}

// noBreak reports whether r is a space that does not separate words.
func noBreak(r rune) bool {
	return r == 0xa0 || r == 0x2007 || r == 0x202f || r == 0x2060
}

// line converts the fields of one line, and ends it with eol when term is
// set. The line ends at its first NUL byte, as in the reference.
func (n *numfmt) line(line []byte, eol byte, term bool) error {
	if i := bytes.IndexByte(line, 0); i >= 0 {
		line = line[:i]
	}
	cur := n.o.fields.Cursor()
	pos := 0
	for idx := 1; ; idx++ {
		in, _ := cur.Next()
		end := pos
		if n.o.delimSet {
			// A NUL byte ends the line before, so an empty delimiter splits
			// nothing.
			end = len(line)
			if i := bytes.Index(line[pos:], []byte(n.o.delim)); n.o.delim != "" && i >= 0 {
				end = pos + i
			}
		} else {
			for end < len(line) && n.blank(line[end:]) > 0 {
				end += n.blank(line[end:])
			}
			for end < len(line) && n.blank(line[end:]) == 0 {
				end++
			}
		}
		text := line[pos:end]
		if in {
			if err := n.field(string(text), idx); err != nil {
				return err
			}
		} else if _, err := n.out.Write(text); err != nil {
			return err
		}
		if end >= len(line) {
			break
		}
		sep, size := " ", n.blank(line[end:])
		if n.o.delimSet {
			sep, size = n.o.delim, len(n.o.delim)
		}
		if _, err := n.out.WriteString(sep); err != nil {
			return err
		}
		pos = end + size
	}
	if term {
		return n.out.WriteByte(eol)
	}
	return nil
}

// field converts the number in the field text, which is field idx of its
// line, and writes it. A number that it cannot convert is written as it
// is, unless --invalid is abort.
func (n *numfmt) field(text string, idx int) error {
	s := trimSpace(text)
	width := len(text)
	if n.o.suffix != "" && strings.HasSuffix(s, n.o.suffix) {
		s = s[:len(s)-len(n.o.suffix)]
		width -= len(n.o.suffix)
	}
	// Without a padding, a field after white space pads to its width,
	// less the suffix.
	pad := n.o.padding
	if pad == 0 && !n.o.delimSet && (idx > 1 || text != "" && n.blank([]byte(text)) > 0) {
		pad = int64(width)
	}
	var msg string
	num, ok := n.fast(s)
	if !ok {
		num, msg = n.slow(s)
	}
	if msg != "" {
		n.failed = true
		if n.o.invalid != invalidIgnore {
			if err := n.out.Flush(); err != nil {
				return err
			}
			n.inv.Errorf("%s", msg)
		}
		if n.o.invalid == invalidAbort {
			return errAbort
		}
		_, err := n.out.WriteString(text)
		return err
	}
	num.unit += n.o.suffix
	return n.write(num, pad)
}

// slow converts the number s, which has no white space at its start and no
// suffix of --suffix at its end, in a long double. It returns the message
// of the reference for a number that it cannot convert.
func (n *numfmt) slow(s string) (number, string) {
	p, msg := n.parse(s)
	if msg != "" {
		return number{}, msg
	}
	v := p.v
	if n.o.fromUnit != 1 {
		v = ldouble.Mul(v, ldouble.New().SetUint64(n.o.fromUnit))
	}
	if n.o.toUnit != 1 {
		v = ldouble.Quo(v, ldouble.New().SetUint64(n.o.toUnit))
	}
	return n.render(v, p.prec)
}

// number is a number ready to write: a sign, digits, more zeros after
// them and a unit, from the largest part to the end.
type number struct {
	neg    bool
	digits string
	// zeros is the count of zeros of the flag 0 before the digits, and
	// more the count of zeros after them, for a precision too long to
	// format at once.
	zeros, more int64
	unit        string
}

// length returns the number of characters of x, where the sign of the thousands
// can have more than one byte. It counts the bytes of the unit.
func (x number) length() int64 {
	l := int64(utf8.RuneCountInString(x.digits)+len(x.unit)) + x.zeros + x.more
	if x.neg {
		l++
	}
	return l
}

// write writes the number x with the prefix and the suffix of --format,
// padded with spaces to the width pad.
func (n *numfmt) write(x number, pad int64) error {
	var before, after int64
	if l := x.length(); pad > l {
		before = pad - l
	} else if pad < 0 && -pad > l {
		after = -pad - l
	}
	n.out.WriteString(n.f.prefix)
	if err := n.repeat(' ', before); err != nil {
		return err
	}
	if x.neg {
		n.out.WriteByte('-')
	}
	if err := n.repeat('0', x.zeros); err != nil {
		return err
	}
	n.out.WriteString(x.digits)
	if err := n.repeat('0', x.more); err != nil {
		return err
	}
	n.out.WriteString(x.unit)
	if err := n.repeat(' ', after); err != nil {
		return err
	}
	_, err := n.out.WriteString(n.f.suffix)
	return err
}

// repeat writes the byte c k times, in pieces, and stops when the context
// ends.
func (n *numfmt) repeat(c byte, k int64) error {
	if k <= 0 {
		return nil
	}
	var buf [4096]byte
	fill := buf[:min(k, int64(len(buf)))]
	for i := range fill {
		fill[i] = c
	}
	for k > 0 {
		if err := n.ctx.Err(); err != nil {
			return err
		}
		m := min(k, int64(len(fill)))
		if _, err := n.out.Write(fill[:m]); err != nil {
			return err
		}
		k -= m
	}
	return nil
}

// maxPrintPrec is the most digits after the point that numfmt formats at
// once. A long double that numfmt writes has fewer digits than this, so
// that the digits after it are zeros.
const maxPrintPrec = 4096

// digitsOf returns |v| with prec digits after the point, as a number to
// write, with the zeros of the flag 0 of --format.
func (n *numfmt) digitsOf(v *big.Float, prec int64) number {
	x := number{neg: v.Signbit()}
	p := min(prec, maxPrintPrec)
	x.digits = n.localize(new(big.Float).Abs(v).Text('f', int(p)))
	x.more = prec - p
	return n.padZeros(x)
}

// localize returns digits, a number with a point, with the signs of the locale.
// It puts the digits in groups when --grouping or the flag ' asks for it.
func (n *numfmt) localize(digits string) string {
	whole, frac, point := strings.Cut(digits, ".")
	if n.o.grouping || n.f.group {
		whole = n.numbers.Group(whole)
	}
	if !point {
		return whole
	}
	return whole + n.numbers.Decimal() + frac
}

// padZeros returns x with the zeros of the flag 0 of --format.
func (n *numfmt) padZeros(x number) number {
	if n.f.zero && n.f.width > 0 {
		if l := x.length(); n.f.width > l {
			x.zeros = n.f.width - l
		}
	}
	return x
}

// render formats the value v, which came from an input with prec digits
// after the point. It returns the message of the reference for a value
// that it cannot write.
func (n *numfmt) render(v *big.Float, prec int) (number, string) {
	if n.o.to == scaleNone {
		return n.renderPlain(v, int64(prec))
	}
	return n.renderScaled(v)
}

// renderPlain formats v without a unit.
func (n *numfmt) renderPlain(v *big.Float, prec int64) (number, string) {
	if n.f.hasPrec {
		prec = n.f.prec
	}
	if tooLarge(v, prec) {
		g := ldouble.Format(ldouble.Spec{Locale: n.numbers}, 'g', v)
		if prec == 0 {
			return number{}, "value too large to be printed: " + n.inv.QuoteAlways(g) + " (consider using --to)"
		}
		return number{}, "value/precision too large to be printed: " + n.inv.QuoteAlways(g+"/"+strconv.FormatInt(prec, 10)) + " (consider using --to)"
	}
	return n.digitsOf(roundAt(v, int(prec), n.o.round), prec), ""
}

// tooLarge reports whether v with prec digits after the point has more
// digits than the integers of 64 bits that the reference rounds with.
func tooLarge(v *big.Float, prec int64) bool {
	if prec > exactDigits {
		return true
	}
	x := new(big.Float).SetPrec(256).Abs(v)
	x.Mul(x, new(big.Float).SetPrec(256).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(prec), nil)))
	return x.Cmp(new(big.Float).SetPrec(256).SetFloat64(1e19)) >= 0
}

// maxScaled returns the smallest value that --to refuses, 1e33.
func maxScaled() *big.Float {
	v, _ := ldouble.Parse("1e33")
	return v
}

// renderScaled formats v with the unit of --to. A value that rounds up to
// a unit past Q is too large.
func (n *numfmt) renderScaled(v *big.Float) (number, string) {
	base := int64(1024)
	if n.o.to == scaleSI {
		base = 1000
	}
	fb := ldouble.New().SetInt64(base)
	orig := v
	tooBig := func() (number, string) {
		g := ldouble.Format(ldouble.Spec{Locale: n.numbers}, 'g', orig)
		return number{}, "value too large to be printed: " + n.inv.QuoteAlways(g) + " (cannot handle values > 999Q)"
	}
	if new(big.Float).Abs(v).Cmp(maxScaled()) >= 0 {
		return tooBig()
	}
	pow := 0
	for new(big.Float).Abs(v).Cmp(fb) >= 0 {
		v = ldouble.Quo(v, fb)
		pow++
	}
	small := new(big.Float).Abs(v).Cmp(big.NewFloat(10)) < 0
	var prec int64
	switch {
	case n.f.hasPrec:
		prec = min(n.f.prec, int64(3*pow))
	case small:
		prec = 1
	}
	v = roundAt(v, int(prec), n.o.round)
	if new(big.Float).Abs(v).Cmp(fb) >= 0 {
		v = ldouble.Quo(v, fb)
		pow++
	}
	if pow > len(units) {
		return tooBig()
	}
	var show int64
	switch {
	case n.f.hasPrec:
		show = n.f.prec
	case pow > 0 && new(big.Float).Abs(v).Cmp(big.NewFloat(10)) < 0:
		show = 1
	}
	x := n.digitsOf(v, show)
	x.unit = n.unit(pow)
	return x, ""
}

// unit returns the unit of --to for the power pow, with the separator of
// --unit-separator, or "" for the power 0.
func (n *numfmt) unit(pow int) string {
	if pow == 0 {
		return ""
	}
	u := units[pow-1 : pow]
	if n.o.to == scaleSI && pow == 1 {
		u = "k"
	}
	u = n.o.unitSep + u
	if n.o.to == scaleIECI {
		u += "i"
	}
	return u
}

// roundAt rounds v to prec digits after the point with the method m. As
// in the reference, the digits pass through an integer, so that a result
// of 0 has no sign.
func roundAt(v *big.Float, prec int, m rounding) *big.Float {
	pw := powerld(10, prec)
	x := ldouble.Mul(v, pw)
	neg := x.Signbit()
	mag := new(big.Float).Abs(x)
	i, _ := mag.Int(nil)
	frac := new(big.Float).SetPrec(256).Sub(mag, new(big.Float).SetPrec(256).SetInt(i))
	up := false
	switch m {
	case roundUp:
		up = !neg && frac.Sign() > 0
	case roundDown:
		up = neg && frac.Sign() > 0
	case roundFromZero:
		up = frac.Sign() > 0
	case roundNearest:
		up = frac.Cmp(big.NewFloat(0.5)) >= 0
	}
	if up {
		i.Add(i, big.NewInt(1))
	}
	r := ldouble.New().SetInt(i)
	if neg && i.Sign() != 0 {
		r.Neg(r)
	}
	return ldouble.Quo(r, pw)
}
