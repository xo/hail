package sysstat

import (
	"strings"

	"github.com/xo/hail/applet"
)

// Kind says how a number gets its color.
type Kind int

// The kinds of numbers.
const (
	// Count is a number without a limit.
	Count Kind = iota
	// Load is a percentage that is bad when it is high.
	Load
	// Rest is a percentage that is bad when it is low, such as the time
	// without work.
	Rest
	// Merge is a percentage that is bad when it is low, but not when it
	// is 0.
	Merge
)

// The limits of a percentage.
const (
	warnHigh, extremeHigh = 75, 90
	warnLow, extremeLow   = 25, 10
)

// Palette holds the colors of S_COLORS_SGR by their letter, or nil for a
// report without colors.
type Palette map[byte]string

// NewPalette returns the colors for the standard output, as S_COLORS and
// S_COLORS_SGR ask for them.
func NewPalette(inv *applet.Invocation) Palette {
	switch inv.Env.Get("S_COLORS") {
	case "never":
		return nil
	case "always":
	default:
		if !inv.IsTerminal(1) {
			return nil
		}
	}
	p := Palette{'I': "32;22", 'N': "34;1", 'W': "35;1", 'X': "31;1", 'Z': "34;22"}
	for f := range strings.SplitSeq(inv.Env.Get("S_COLORS_SGR"), ":") {
		if len(f) < 3 || f[1] != '=' || strings.Trim(f[2:], "0123456789;") != "" {
			continue
		}
		switch f[0] {
		case 'H':
			p['X'] = f[2:]
		case 'M':
			p['W'] = f[2:]
		case 'I', 'N', 'W', 'X', 'Z':
			p[f[0]] = f[2:]
		}
	}
	return p
}

// paint returns text in the color of letter.
func (p Palette) paint(letter byte, text string) string {
	if p == nil {
		return text
	}
	return "\x1b[" + p[letter] + "m" + text + "\x1b[0m"
}

// Item returns the name of a processor or of a device in its color.
func (p Palette) Item(name string) string {
	return p.paint('I', name)
}

// Number returns text, which shows the number v, in the color of its kind.
func (p Palette) Number(text string, v float64, kind Kind) string {
	if p == nil {
		return text
	}
	zero := strings.Trim(text, " 0.%kMGTPBE") == ""
	letter := byte('N')
	switch {
	case kind == Rest && v <= extremeLow, kind == Load && v >= extremeHigh:
		letter = 'X'
	case kind == Rest && v <= warnLow, kind == Load && v >= warnHigh:
		letter = 'W'
	case zero:
		letter = 'Z'
	case kind == Merge && v <= extremeLow:
		letter = 'X'
	case kind == Merge && v <= warnLow:
		letter = 'W'
	}
	return p.paint(letter, text)
}
