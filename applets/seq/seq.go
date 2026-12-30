// Package seq is the applet seq, which follows GNU seq (D47, D51). It
// computes as GNU seq does, in the long double of x86, which the package
// ldouble gives. Operands that are whole numbers without a sign count in
// big integers, which have no limit.
package seq

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/ldouble"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// fastStep is the largest INCREMENT that counts in big integers. GNU seq
// counts a larger one in long doubles.
const fastStep = 200

// Seq is the applet seq.
var Seq = &applet.Command{Name: "seq", Run: run}

// options holds the flags of seq.
type options struct {
	format    string
	formatSet bool
	sep       string
	width     bool
}

// operand is a number of the command line, with the precision and the
// width that its text shows.
type operand struct {
	text  string
	value *big.Float
	// prec is the number of digits after the point, and width the number
	// of characters, that the number has when it is written without an
	// exponent. known is false for a hexadecimal number or an infinity.
	prec  int
	width int
	known bool
}

// run runs seq.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{sep: "\n"}
	c := *inv
	// Most calls have whole numbers, but seq looks at the locale first,
	// because -,5 is a number in a locale with a comma.
	l := inv.Numbers()
	c.Args = splitArgs(inv.Args, l)
	operands, res, ok := c.Parse(applet.Spec{
		Usage:    "write the numbers from FIRST to LAST, INCREMENT apart",
		Operands: "[FIRST [INCREMENT]] LAST",
		Flags: ox.Flags().
			String("format", "write each number with the printf FORMAT, which has one conversion of a floating point number", ox.Short("f"), ox.Spec("FORMAT"), ox.BindSet(&o.format, &o.formatSet)).
			String("separator", "put STRING between the numbers, a newline by default", ox.Short("s"), ox.Spec("STRING"), ox.Bind(&o.sep)).
			Bool("equal-width", "pad the numbers with zeros to the same width", ox.Short("w"), ox.Bind(&o.width)),
	})
	if !ok {
		return res
	}
	switch {
	case len(operands) == 0:
		return inv.Usage(1, "missing operand")
	case len(operands) > 3:
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[3]))
	}
	var f *format
	if o.formatSet {
		var msg string
		f, msg = parseFormat(o.format)
		if msg != "" {
			inv.Errorf("format %s %s", inv.Quote(o.format), msg)
			return applet.Exit(1)
		}
	}
	if f != nil && f.spec.Has('\'') {
		l = inv.Numbers()
	}
	if o.formatSet && o.width {
		return inv.Usage(1, "format string may not be specified when printing equal width strings")
	}
	first := operand{text: "1", prec: 0, width: 1, known: true}
	step := first
	var last operand
	texts := []*operand{&last}
	switch len(operands) {
	case 2:
		texts = []*operand{&first, &last}
	case 3:
		texts = []*operand{&first, &step, &last}
	}
	for i, op := range texts {
		if res, ok := scan(inv, operands[i], op, l); !ok {
			return res
		}
		if op == &step && step.value.Sign() == 0 {
			return inv.Usage(1, "invalid Zero increment value: %s", inv.Quote(operands[i]))
		}
	}
	if first.value == nil {
		first.value = ldouble.New().SetInt64(1)
	}
	if step.value == nil {
		step.value = ldouble.New().SetInt64(1)
	}
	w := bufio.NewWriterSize(inv.Stdout, 32*1024)
	var err error
	if f == nil && !o.width && wholeNumbers(&first, &step, &last) {
		err = whole(ctx, w, first.text, step.text, last.text, o.sep)
	} else {
		if f == nil {
			f = defaultFormat(&first, &step, &last, o.width)
		}
		f.spec.Locale = l
		err = loop(ctx, w, f, first.value, step.value, last.value, o.sep)
	}
	if err == nil {
		err = w.Flush()
	}
	switch {
	case err != nil && ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// splitArgs returns the arguments with "--" before the first operand.
// seq reads its options up to the first word that is not an option, and a
// word such as -1 or -.5 is a negative number, not an option. The point of the
// second is the decimal sign of the locale l.
func splitArgs(args []string, l numeric.Locale) []string {
	i := 1
	for i < len(args) {
		a := args[i]
		if a == "--" {
			return args
		}
		if len(a) < 2 || a[0] != '-' || a[1] >= '0' && a[1] <= '9' || a[1] == '.' || strings.HasPrefix(a[1:], l.Decimal()) {
			break
		}
		i++
		if strings.HasPrefix(a, "--") {
			name, _, hasValue := strings.Cut(a[2:], "=")
			if !hasValue && name != "" && (strings.HasPrefix("format", name) || strings.HasPrefix("separator", name)) {
				i++
			}
			continue
		}
		for j := 1; j < len(a); j++ {
			if a[j] == 'f' || a[j] == 's' {
				if j == len(a)-1 {
					i++
				}
				break
			}
		}
	}
	if i >= len(args) {
		return args
	}
	out := append([]string{}, args[:i]...)
	out = append(out, "--")
	return append(out, args[i:]...)
}

// wholeNumbers reports whether the operands are whole numbers from 0 up, with
// a small step above 0, so that seq can count in integers. When an operand
// has a point or an exponent, such as 1e3, it writes the text of all of them
// from their values, which have the precision of a long double.
func wholeNumbers(first, step, last *operand) bool {
	if step.value.Sign() <= 0 || step.value.Cmp(big.NewFloat(fastStep)) > 0 {
		return false
	}
	plain := true
	for _, op := range []*operand{first, step, last} {
		if digits(op.text) {
			continue
		}
		plain = false
		if !op.known || op.prec != 0 || op.value.Signbit() || !op.value.IsInt() {
			return false
		}
	}
	if !plain {
		for _, op := range []*operand{first, step, last} {
			op.text = ldouble.Format(ldouble.Spec{HasPrec: true}, 'f', op.value)
		}
	}
	return true
}

// digits reports whether s is a whole number of decimal digits.
func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// scan reads the operand s into op. The number has the decimal sign of the
// locale l, or a point.
func scan(inv *applet.Invocation, s string, op *operand, l numeric.Locale) (applet.Result, bool) {
	t := l.Either(s)
	v, err := ldouble.Parse(t)
	switch {
	case errors.Is(err, ldouble.ErrNaN):
		return inv.Usage(1, "invalid %s argument: %s", inv.Quote("not-a-number"), inv.Quote(s)), false
	case err != nil:
		return inv.Usage(1, "invalid floating point argument: %s", inv.Quote(s)), false
	}
	op.text, op.value = t, v
	op.prec, op.width, op.known = measure(t, v)
	return applet.Result{}, true
}

// measure returns the number of digits after the point and the width of
// the number s, as GNU seq counts them for its default format and for
// -w. An exponent moves the point, and adds to the width as many digits
// as it moves the point by.
func measure(s string, v *big.Float) (prec, width int, known bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	t = strings.TrimPrefix(t, "+")
	if v.IsInf() || strings.ContainsAny(t, "xX") {
		return 0, 0, false
	}
	mant, exp, hasExp := strings.Cut(strings.ReplaceAll(t, "E", "e"), "e")
	width = len(mant)
	dot := strings.IndexByte(mant, '.')
	frac := 0
	if dot >= 0 {
		frac = len(mant) - dot - 1
		switch {
		case frac == 0:
			width--
		case dot == 0 || mant[dot-1] < '0' || mant[dot-1] > '9':
			width++
		}
	}
	prec = frac
	if hasExp {
		e := clampExp(exp)
		if e < 0 {
			prec += -e
			if dot < 0 || frac == 0 {
				width++
			}
			width += -e
		} else {
			moved := min(frac, e)
			prec -= moved
			width += e - moved
			if frac > 0 && frac <= e {
				width--
			}
		}
	}
	return prec, width, true
}

// clampExp reads the exponent s, held within ±10^6.
func clampExp(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n > 1e6 || n < -1e6 {
		if strings.HasPrefix(s, "-") {
			return -1e6
		}
		return 1e6
	}
	return n
}

// defaultFormat returns the format of seq without -f: "%.Pf" with the
// largest number of digits after the point of FIRST and INCREMENT, or
// "%g" when one of them is hexadecimal or infinite. With -w, the format
// pads with zeros to the width of the wider of FIRST and LAST.
func defaultFormat(first, step, last *operand, width bool) *format {
	if !first.known || !step.known {
		return &format{conv: 'g'}
	}
	p := max(first.prec, step.prec)
	f := &format{conv: 'f', spec: ldouble.Spec{Prec: p, HasPrec: true}}
	if width {
		f.spec.Flags = "0"
		f.spec.Width = max(outWidth(first, p), outWidth(last, p))
	}
	return f
}

// outWidth returns the width of the operand op written with p digits
// after the point.
func outWidth(op *operand, p int) int {
	w := op.width
	switch {
	case op.prec < p:
		w += p - op.prec
		if op.prec == 0 {
			w++
		}
	case op.prec > p:
		w -= op.prec - p
		if p == 0 {
			w--
		}
	}
	return w
}

// format is a format of printf with one conversion of a float.
type format struct {
	prefix, suffix string
	spec           ldouble.Spec
	conv           byte
}

// text formats v.
func (f *format) text(v *big.Float) string {
	return f.prefix + ldouble.Format(f.spec, f.conv, v) + f.suffix
}

// is reports whether the text t of f reads as the number v.
func (f *format) is(t string, v *big.Float) bool {
	t = strings.TrimSuffix(strings.TrimPrefix(t, f.prefix), f.suffix)
	if f.spec.Has('\'') {
		t = strings.ReplaceAll(t, f.spec.Locale.Thousands, "")
	}
	x, err := ldouble.Parse(strings.TrimSpace(f.spec.Locale.Swap(t)))
	return err == nil && x.Cmp(v) == 0
}

// parseFormat reads the format of -f. It returns the message of a bad
// format.
func parseFormat(s string) (*format, string) {
	f := &format{}
	var b strings.Builder
	i := 0
	found := false
	for i < len(s) {
		c := s[i]
		if c != '%' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '%' {
			b.WriteByte('%')
			i += 2
			continue
		}
		if found {
			return nil, "has too many % directives"
		}
		found = true
		f.prefix = b.String()
		b.Reset()
		i++
		start := i
		for i < len(s) && strings.IndexByte("-+ #0'", s[i]) >= 0 {
			i++
		}
		f.spec.Flags = s[start:i]
		start = i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		f.spec.Width, _ = strconv.Atoi(s[start:i])
		if i < len(s) && s[i] == '.' {
			i++
			start = i
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
			f.spec.Prec, _ = strconv.Atoi(s[start:i])
			f.spec.HasPrec = true
		}
		if i < len(s) && s[i] == 'L' {
			i++
		}
		if i == len(s) {
			return nil, "ends in %"
		}
		if strings.IndexByte("aAeEfFgG", s[i]) < 0 {
			return nil, "has unknown %" + string(s[i]) + " directive"
		}
		f.conv = s[i]
		i++
	}
	if !found {
		return nil, "has no % directive"
	}
	f.suffix = b.String()
	return f, ""
}

// loop writes the numbers first, first+step, first+2*step and so on, up
// to last, in long doubles. Each number is first+i*step, so errors do not
// add up. When the text of the number past last reads as last, and is not
// the text of the number before it, it is written too, as GNU seq does,
// because the rounding of the binary numbers can put it just past last.
func loop(ctx context.Context, w *bufio.Writer, f *format, first, step, last *big.Float, sep string) error {
	up := step.Sign() > 0
	past := func(x *big.Float) bool {
		if up {
			return x.Cmp(last) > 0
		}
		return x.Cmp(last) < 0
	}
	if past(first) {
		return nil
	}
	if first.IsInf() && step.IsInf() && first.Signbit() != step.Signbit() {
		// The sum of the two is no number.
		_, err := io.WriteString(w, f.text(first)+"\n")
		return err
	}
	x := first
	// A step that is too small to change FIRST gives one number.
	stuck := ldouble.Add(first, step).Cmp(first) == 0
	prev := f.text(x)
	for i := uint64(1); ; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := io.WriteString(w, prev); err != nil {
			return err
		}
		n := ldouble.New().SetUint64(i)
		next := ldouble.Add(first, ldouble.Mul(n, step))
		if stuck && first.Cmp(last) == 0 {
			break
		}
		if past(next) {
			if t := f.text(next); t != prev && f.is(t, last) {
				if _, err := io.WriteString(w, sep+t); err != nil {
					return err
				}
			}
			break
		}
		if _, err := io.WriteString(w, sep); err != nil {
			return err
		}
		x = next
		prev = f.text(x)
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// wholeInt64 is whole for numbers that fit in an int64, with a step above
// 0 and a last number that the step cannot carry past the limit.
func wholeInt64(ctx context.Context, w *bufio.Writer, x, d, end int64, sep string) error {
	var buf []byte
	for i := 0; ; i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		buf = strconv.AppendInt(buf[:0], x, 10)
		if _, err := w.Write(buf); err != nil {
			return err
		}
		x += d
		if x > end {
			break
		}
		if _, err := w.WriteString(sep); err != nil {
			return err
		}
	}
	_, err := w.WriteString("\n")
	return err
}

// whole writes whole numbers in big integers, without a limit.
func whole(ctx context.Context, w *bufio.Writer, first, step, last, sep string) error {
	x, _ := new(big.Int).SetString(first, 10)
	d, _ := new(big.Int).SetString(step, 10)
	end, _ := new(big.Int).SetString(last, 10)
	if x.Cmp(end) > 0 {
		return nil
	}
	if x.IsInt64() && d.IsInt64() && end.IsInt64() && d.Sign() > 0 && end.Int64() <= math.MaxInt64-d.Int64() {
		return wholeInt64(ctx, w, x.Int64(), d.Int64(), end.Int64(), sep)
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.WriteString(x.String()); err != nil {
			return err
		}
		x.Add(x, d)
		if x.Cmp(end) > 0 {
			break
		}
		if _, err := w.WriteString(sep); err != nil {
			return err
		}
	}
	_, err := w.WriteString("\n")
	return err
}
