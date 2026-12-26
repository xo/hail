/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates format_find of format.c of tmux, with the forms of a
// time and the quoting (D107).

package format

import (
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/strftime"
)

const (
	// maxTime is the size of the buffer that C has for one time.
	maxTime = 512
	// lastSecond is the last second of a year that fits in 32 bits.
	lastSecond = 67768036191676799
)

// quoting is a way to quote a value.
type quoting uint8

const (
	// quoteShell puts a backslash before each character that is special in a
	// shell.
	quoteShell quoting = 1 << iota
	// quoteSingle uses the single quotes of a shell.
	quoteSingle
	// quoteStyle doubles each #.
	quoteStyle
	// quoteArgument makes an argument of a command of tmux.
	quoteArgument
)

// timeForm is a way to show a time.
type timeForm uint8

const (
	timeFull timeForm = iota
	timePretty
	timeRelative
	timeDifference
)

// lookup says how to show the value of a variable.
type lookup struct {
	base, dir bool
	quote     quoting

	time     bool
	timeForm timeForm
	// timeFormat is a format of strftime for timeFull.
	timeFormat    string
	hasTimeFormat bool
}

// value returns the value of an option, a variable of tmux, a variable of the
// tree or a variable of the environment. The first one with the name wins, also
// when it has no value.
func (t *Tree) value(name string, environ bool) Value {
	for _, which := range [...]OptionSet{
		ServerOptions, PaneOptions, WindowOptions, GlobalWindowOptions, SessionOptions, GlobalSessionOptions,
	} {
		set := t.Source.Options(which)
		if set == nil {
			continue
		}
		if o, key := set.Find(name, false); o != nil {
			return Text(o.Format(key, true))
		}
	}
	if v, ok := t.Source.Variable(name); ok {
		return v
	}
	if e, ok := t.entries[name]; ok {
		return e.get()
	}
	if !environ {
		return Value{}
	}
	for _, which := range [...]EnvironSet{SessionEnviron, GlobalEnviron} {
		env := t.Source.Environ(which)
		if env == nil {
			continue
		}
		if e, ok := env.Find(name); ok {
			if e.Cleared {
				break
			}
			return Text(e.Value)
		}
	}
	return Value{}
}

// find returns the value of a variable in the form that l asks for.
func (t *Tree) find(name string, l *lookup) (string, bool) {
	v := t.value(name, !l.time)
	if l.time {
		seconds := v.seconds
		if v.kind == kindText {
			seconds, _ = number(v.text, 0, math.MaxInt64)
		}
		if seconds == 0 {
			return "", false
		}
		return t.showTime(seconds, l)
	}
	if v.kind == kindNone || v.kind == kindTime && v.seconds == 0 {
		return "", false
	}

	text := cut(v.String())
	if l.base {
		text = path.Base(text)
	}
	if l.dir {
		text = dirname(text)
	}
	if l.quote&quoteShell != 0 {
		text = shellQuote(text)
	}
	if l.quote&quoteSingle != 0 {
		text = "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
	}
	if l.quote&quoteStyle != 0 {
		text = strings.ReplaceAll(text, "#", "##")
	}
	if l.quote&quoteArgument != 0 {
		text = cmdlang.Escape(text)
	}
	return text, true
}

// showTime returns a time in the form that l asks for.
func (t *Tree) showTime(seconds int64, l *lookup) (string, bool) {
	now := t.engine.now()
	switch l.timeForm {
	case timeRelative:
		return relative(seconds, now.Unix())
	case timeDifference:
		return strconv.FormatInt(now.Unix()-seconds, 10), true
	case timePretty:
		return PrettyTime(seconds, now, false), true
	}
	if seconds > lastSecond {
		return "", false
	}
	when := time.Unix(seconds, 0).In(now.Location())
	if l.hasTimeFormat {
		return timeText(l.timeFormat, when, maxTime), true
	}
	if when.Year() > 9999 {
		// The buffer of ctime_r has no place for a longer year.
		return "", false
	}
	return when.Format("Mon Jan _2 15:04:05 2006"), true
}

// timeText returns a time in a format of strftime, or nothing when the text does
// not fit in the buffer that C has for it.
func timeText(format string, when time.Time, size int) string {
	// A width that is too large must not take the memory first.
	for rest := format; ; {
		_, after, ok := strings.Cut(rest, "%")
		if !ok {
			break
		}
		digits := strings.TrimLeft(after, "_-0^#+")
		rest = strings.TrimLeft(digits, "0123456789")
		if digits != rest {
			width, err := strconv.Atoi(digits[:len(digits)-len(rest)])
			if err != nil || width >= size {
				return ""
			}
		}
		if rest != "" && (rest[0] == 'E' || rest[0] == 'O') {
			rest = rest[1:]
		}
		if rest != "" {
			rest = rest[1:]
		}
	}
	text := strftime.Format(format, when)
	if len(text) >= size {
		return ""
	}
	return text
}

// PrettyTime returns a short text for a time in the past, in seconds of Unix:
// the time of the day, the day of the week and the month, the day and the
// month, or the month and the year. The zone is the one of now.
func PrettyTime(seconds int64, now time.Time, withSeconds bool) string {
	current := max(now.Unix(), seconds)
	if current > lastSecond {
		return ""
	}
	now = time.Unix(current, 0).In(now.Location())
	when := time.Unix(seconds, 0).In(now.Location())
	age := current - seconds

	// A month as a number, so that two of them can be compared.
	month := func(t time.Time) int { return t.Year()*12 + int(t.Month()) }
	format := "%h%y"
	switch between := month(now) - month(when); {
	case age < 24*3600 && withSeconds:
		format = "%H:%M:%S"
	case age < 24*3600:
		format = "%H:%M"
	case between == 0 || age < 28*24*3600:
		format = "%a%d"
	case between > 0 && between < 12:
		format = "%d%b"
	}
	return strftime.Format(format, when)
}

// relative returns the time since then with its two largest units, or false for
// a time in the future.
func relative(seconds, now int64) (string, bool) {
	if seconds > now {
		return "", false
	}
	age := now - seconds
	units := [...]struct {
		n    int64
		name string
	}{
		{int64(uint32(age / 86400)), "d"},
		{age % 86400 / 3600, "h"},
		{age % 3600 / 60, "m"},
		{age % 60, "s"},
	}
	for i, u := range units {
		if u.n == 0 {
			continue
		}
		text := strconv.FormatInt(u.n, 10) + u.name
		if i+1 < len(units) && units[i+1].n != 0 {
			text += strconv.FormatInt(units[i+1].n, 10) + units[i+1].name
		}
		return text, true
	}
	return "0s", true
}

// dirname returns the folder of a path as dirname(3) of glibc does.
func dirname(p string) string {
	end := strings.TrimRight(p, "/")
	if end != "" {
		i := strings.LastIndexByte(end, '/')
		if i < 0 {
			return "."
		}
		end = strings.TrimRight(end[:i+1], "/")
		if end != "" {
			return end
		}
	}
	switch {
	case p == "":
		return "."
	case strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///"):
		// POSIX gives a path that starts with exactly two slashes a meaning of
		// its own.
		return "//"
	}
	return "/"
}

// shellQuote puts a backslash before each character that is special in a shell.
func shellQuote(s string) string {
	out := make([]byte, 0, len(s))
	for i := range len(s) {
		if strings.IndexByte("|&;<>(){}$`\\\"'*?[# =%\n\t", s[i]) >= 0 {
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return string(out)
}

// numberError is the reason that a text is not a number, as strtonum(3) gives
// it.
type numberError string

func (e numberError) Error() string { return string(e) }

// number returns the number in s, as strtonum(3) reads it. The result is 0 with
// an error.
func number(s string, low, high int64) (int64, error) {
	digits := strings.TrimLeft(s, " \t\n\v\f\r")
	if i := strings.TrimLeft(digits, "+-"); len(digits)-len(i) > 1 || strings.Trim(i, "0123456789") != "" || i == "" {
		return 0, numberError("invalid")
	}
	// Only a number that is too large for 64 bits is an error here, and the
	// result is then the nearest one.
	n, _ := strconv.ParseInt(digits, 10, 64)
	switch {
	case n < low || n == math.MinInt64 && outOfRange(digits):
		return 0, numberError("too small")
	case n > high || n == math.MaxInt64 && outOfRange(digits):
		return 0, numberError("too large")
	}
	return n, nil
}

func outOfRange(digits string) bool {
	_, err := strconv.ParseInt(digits, 10, 64)
	return err != nil
}

// float returns the number in s, as strtod(3) reads it. All of s must be the
// number, and an empty s is 0.
func float(s string) (float64, bool) {
	if s == "" {
		return 0, true
	}
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	rest, sign := s, 1.0
	if rest != "" && (rest[0] == '-' || rest[0] == '+') {
		if rest[0] == '-' {
			sign = -1
		}
		rest = rest[1:]
	}
	switch lower := strings.ToLower(rest); {
	case lower == "inf" || lower == "infinity":
		return math.Inf(int(sign)), true
	case lower == "nan" || strings.HasPrefix(lower, "nan(") && isPayload(lower[4:]):
		return math.Copysign(math.NaN(), sign), true
	case strings.HasPrefix(lower, "0x"):
		if !isReal(lower[2:], "0123456789abcdef", 'p') {
			return 0, false
		}
		if !strings.Contains(lower, "p") {
			s += "p0"
		}
	case !isReal(lower, "0123456789", 'e'):
		return 0, false
	}
	// A number that is too large is infinite, as in C.
	v, _ := strconv.ParseFloat(s, 64)
	return v, true
}

// isPayload reports whether s is the rest of nan(TEXT).
func isPayload(s string) bool {
	text, ok := strings.CutSuffix(s, ")")
	return ok && strings.Trim(text, "0123456789abcdefghijklmnopqrstuvwxyz_") == ""
}

// isReal reports whether s has digits, with a point and an exponent or without.
func isReal(s, digits string, exponent byte) bool {
	rest := strings.TrimLeft(s, digits)
	n := len(s) - len(rest)
	if fraction, ok := strings.CutPrefix(rest, "."); ok {
		rest = strings.TrimLeft(fraction, digits)
		n += len(fraction) - len(rest)
	}
	if n == 0 {
		return false
	}
	if rest == "" {
		return true
	}
	if rest[0] != exponent {
		return false
	}
	rest = rest[1:]
	if rest != "" && (rest[0] == '+' || rest[0] == '-') {
		rest = rest[1:]
	}
	return rest != "" && strings.Trim(rest, "0123456789") == ""
}

// fixed returns v with a number of digits after the point, as the conversion
// %.*f of C does. A negative precision counts as none, which is 6.
func fixed(v float64, precision int) string {
	switch {
	case math.IsNaN(v) && math.Signbit(v):
		return "-nan"
	case math.IsNaN(v):
		return "nan"
	case math.IsInf(v, 0):
		return strings.ToLower(strings.TrimPrefix(fmt.Sprintf("%f", v), "+"))
	}
	if precision < 0 {
		precision = 6
	}
	return strconv.FormatFloat(v, 'f', precision, 64)
}
