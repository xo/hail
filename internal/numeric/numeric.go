// Package numeric gives the signs that a locale writes in a number: the
// decimal sign, the sign between the thousands, and the sizes of the groups.
// The shell and the applets follow the category LC_NUMERIC with it, where bash
// and the reference of the applet do (D132).
//
// The signs come from the locales of the system, so hail and the programs of
// the system agree. Windows has no such files, and there they come from
// table.go, which internal/cmd/numericgen writes from golang.org/x/text. See
// Find.
package numeric

import (
	"slices"
	"strconv"
	"strings"
)

// Locale holds the signs of a locale. The zero value is the locale C: a point,
// and nothing between the thousands. The signs are bytes in the character set
// of the locale.
type Locale struct {
	// Point is the decimal sign, or "" for a point. It is a comma in most
	// locales that have another one, and U+066B in some of Arabic.
	Point string
	// Thousands is the sign between the groups of digits, or "" for none.
	Thousands string
	// Groups holds the size of each group of digits, one for each byte, from
	// the right. The last one repeats, unless noGroup follows it. "" stands for
	// groups of 3.
	Groups string
}

// noGroup is the size that ends the groups: the digits before it stay
// together. It is CHAR_MAX of C.
const noGroup = 0x7f

// Decimal returns the decimal sign.
func (l Locale) Decimal() string {
	if l.Point == "" {
		return "."
	}
	return l.Point
}

// Swap puts the decimal sign of l in the place of each point of s, and a point
// in the place of each decimal sign.
//
// It works in both directions. A number that Go wrote becomes one of the
// locale. A number of the user becomes one that a parser of the locale C can
// read, and a point in it becomes another sign, which no parser takes as a part
// of a number. Offset gives the place in s of an offset in the result.
func (l Locale) Swap(s string) string {
	if l.Point == "" || strings.IndexByte(s, '.') < 0 && !strings.Contains(s, l.Point) {
		return s
	}
	if len(l.Point) > 1 {
		return strings.NewReplacer(".", l.Point, l.Point, ".").Replace(s)
	}
	b := []byte(s)
	for i, c := range b {
		switch c {
		case '.':
			b[i] = l.Point[0]
		case l.Point[0]:
			b[i] = '.'
		}
	}
	return string(b)
}

// Offset returns the offset in s of the byte at n in Swap(s).
func (l Locale) Offset(s string, n int) int {
	if len(l.Point) <= 1 {
		return n
	}
	i := 0
	for n > 0 && i < len(s) {
		switch {
		case s[i] == '.':
			i++
			n -= len(l.Point)
		case strings.HasPrefix(s[i:], l.Point):
			i += len(l.Point)
			n--
		default:
			i++
			n--
		}
	}
	return i
}

// Fixed returns v with prec digits after the decimal sign of l, as %.*f of C
// writes it.
func (l Locale) Fixed(v float64, prec int) string {
	return l.Swap(strconv.FormatFloat(v, 'f', prec, 64))
}

// Either returns s in the form of the locale C, for a program that reads the
// decimal sign of the locale and a point too, as sleep of GNU does with 0,5 and
// with 0.5. A number with both signs stays as it is, and is no number.
func (l Locale) Either(s string) string {
	if strings.IndexByte(s, '.') >= 0 {
		return s
	}
	return l.Swap(s)
}

// Group puts the sign of the thousands between the groups of digits, which
// holds only digits, as the flag ' of printf does in C.
func (l Locale) Group(digits string) string {
	if l.Thousands == "" {
		return digits
	}
	groups := l.Groups
	if groups == "" {
		groups = "\x03"
	}
	var parts []string
	for rest := digits; ; {
		size := int(groups[0])
		if size == 0 || size >= noGroup || len(rest) <= size {
			parts = append(parts, rest)
			break
		}
		parts = append(parts, rest[len(rest)-size:])
		rest = rest[:len(rest)-size]
		if len(groups) > 1 {
			groups = groups[1:]
		}
	}
	slices.Reverse(parts)
	return strings.Join(parts, l.Thousands)
}

// lookup returns the signs of the locale name in the table, for a system
// without files of locales. A name is such as
// "de_DE.UTF-8@euro". lookup takes the country before the language, and the
// locale C for a name that the table does not have.
func lookup(name string) Locale {
	name, codeset := split(name)
	lang, _, _ := strings.Cut(name, "_")
	if lang == "" || strings.IndexByte(name, ' ') >= 0 {
		return Locale{}
	}
	for _, key := range [...]string{" " + name + " ", " " + lang + " "} {
		for _, r := range table {
			if strings.Contains(r.names, key) {
				return r.signs.in(codeset)
			}
		}
	}
	return Locale{}
}

// row holds the names of the locales that write numbers in one way.
type row struct {
	signs Locale
	names string
}

// split cuts the name of a locale into the language with its country, such as
// de_DE, and the codeset in small letters, such as utf-8. It drops a modifier,
// such as @euro.
func split(name string) (lang, codeset string) {
	name, _, _ = strings.Cut(name, "@")
	name, codeset, _ = strings.Cut(name, ".")
	return name, strings.ToLower(codeset)
}

// in returns l for a locale of the codeset codeset. The table holds UTF-8. A
// codeset of one byte for each character has the no-break space at 0xa0 in
// each set of ISO 8859 and in most of Windows, and an apostrophe takes the
// place of the quotation mark of Switzerland.
func (l Locale) in(codeset string) Locale {
	if codeset == "utf-8" || codeset == "utf8" {
		return l
	}
	switch l.Thousands {
	case "\u00a0":
		l.Thousands = "\xa0"
	case "\u2019":
		l.Thousands = "'"
	}
	return l
}
