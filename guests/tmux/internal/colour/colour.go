/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2016 Avi Halachmi <avihpit@yahoo.com>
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

// This file translates colour.c of tmux, without its reader of X11 colours
// (D107).

// Package colour holds the colours and the attributes of a cell, and their
// names in the options of tmux.
//
// The applet btop turns an RGB value into one of the 256 colours too, as the
// program btop does. On 2026-12-26 it chose another one than tmux for 724,683 of
// the 16,777,216 values, so tmux keeps its own function (W285).
package colour

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Colour is a colour of a cell. It is one of the first 8 colours from 0 to 7,
// one of the 8 bright ones from 90 to 97, [Default], [Terminal] or [None]. With
// a flag, its low bits are one of the 256 colours, an RGB value or a colour of
// the theme.
type Colour int32

const (
	// None means that there is no colour.
	None Colour = -1
	// Default is the default colour of the pane.
	Default Colour = 8
	// Terminal is the default colour of the terminal.
	Terminal Colour = 9

	// Flag256 says that the low bits are one of the 256 colours.
	Flag256 Colour = 0x01000000
	// FlagRGB says that the low bits are an RGB value.
	FlagRGB Colour = 0x02000000
	// FlagTheme says that the low bits are a colour of the theme.
	FlagTheme Colour = 0x04000000
)

// The colours of a theme, for use with FlagTheme.
const (
	ThemeBlack Colour = iota
	ThemeWhite
	ThemeLightGrey
	ThemeDarkGrey
	ThemeGreen
	ThemeYellow
	ThemeRed
	ThemeBlue
	ThemeCyan
	ThemeMagenta

	// ThemeCount is the number of colours of a theme.
	ThemeCount = 10
)

// Theme says whether a terminal is light or dark.
type Theme uint8

// The themes.
const (
	ThemeUnknown Theme = iota
	ThemeLight
	ThemeDark
)

// themes holds the name of each colour of a theme, the end of the names of its
// two options, and the colour of a terminal that stands for it.
var themes = [ThemeCount]struct {
	name, option string
	terminal     Colour
}{
	{"themeblack", "black", 0},
	{"themewhite", "white", 7},
	{"themelightgrey", "light-grey", 7},
	{"themedarkgrey", "dark-grey", 0},
	{"themegreen", "green", 2},
	{"themeyellow", "yellow", 3},
	{"themered", "red", 1},
	{"themeblue", "blue", 4},
	{"themecyan", "cyan", 6},
	{"thememagenta", "magenta", 5},
}

// basic holds the names of the colours from 0 to 7.
var basic = [8]string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}

// IsDefault reports whether c is the default colour of the pane or of the
// terminal.
func (c Colour) IsDefault() bool {
	return c == Default || c == Terminal
}

// ThemeOption returns the name of the option that holds the colour n of the
// theme, or nothing when there is no such colour.
func ThemeOption(n int, theme Theme) string {
	switch {
	case n < 0 || n >= ThemeCount:
		return ""
	case theme == ThemeLight:
		return "light-theme-" + themes[n].option
	}
	return "dark-theme-" + themes[n].option
}

// ThemeTerminal returns the colour of a terminal that stands for the colour n
// of the theme.
func ThemeTerminal(n int) Colour {
	if n < 0 || n >= ThemeCount {
		return Default
	}
	return themes[n].terminal
}

// RGB returns the colour with these parts.
func RGB(r, g, b uint8) Colour {
	return Colour(r)<<16 | Colour(g)<<8 | Colour(b) | FlagRGB
}

// Split returns the parts of an RGB colour.
func (c Colour) Split() (r, g, b uint8) {
	return uint8(c >> 16), uint8(c >> 8), uint8(c)
}

// Nearest returns the nearest of the 256 colours of xterm. These are a cube of
// 6 levels for each part from 16 to 231, and 24 greys from 232 to 255.
func Nearest(r, g, b uint8) Colour {
	levels := [6]int{0x00, 0x5f, 0x87, 0xaf, 0xd7, 0xff}
	level := func(v uint8) int {
		switch {
		case v < 48:
			return 0
		case v < 114:
			return 1
		}
		return (int(v) - 35) / 40
	}
	far := func(r2, g2, b2 int) int {
		r2, g2, b2 = r2-int(r), g2-int(g), b2-int(b)
		return r2*r2 + g2*g2 + b2*b2
	}
	lr, lg, lb := level(r), level(g), level(b)
	cube := Colour(16+36*lr+6*lg+lb) | Flag256
	d := far(levels[lr], levels[lg], levels[lb])
	if d == 0 {
		return cube
	}
	i := 23
	if mean := (int(r) + int(g) + int(b)) / 3; mean <= 238 {
		i = (mean - 3) / 10
	}
	if grey := 8 + 10*i; far(grey, grey, grey) < d {
		return Colour(232+i) | Flag256
	}
	return cube
}

// ToRGB returns the RGB value of the colour with the number c of the 256.
func (c Colour) ToRGB() Colour {
	return Colour(palette[c&0xff]) | FlagRGB
}

// To16 returns the nearest of the first 16 colours to the colour with the
// number c of the 256.
func (c Colour) To16() Colour {
	return Colour(nearest16[c&0xff])
}

// ForceRGB returns c as an RGB colour, or None when it has no fixed value.
func (c Colour) ForceRGB() Colour {
	switch {
	case c&FlagRGB != 0:
		return c
	case c&Flag256 != 0, c >= 0 && c <= 7:
		return c.ToRGB()
	case c >= 90 && c <= 97:
		return (c - 90 + 8).ToRGB()
	}
	return None
}

// Dim returns c with less light, by a percentage. A default colour and one of
// the theme stay as they are.
func (c Colour) Dim(percent int) Colour {
	if percent <= 0 || c.IsDefault() || c&FlagTheme != 0 {
		return c
	}
	if percent >= 100 {
		return RGB(0, 0, 0)
	}
	if c = c.ForceRGB(); c == None {
		return None
	}
	r, g, b := c.Split()
	dim := func(v uint8) uint8 { return uint8(int(v) * (100 - percent) / 100) }
	return RGB(dim(r), dim(g), dim(b))
}

// String returns the name of c that Parse reads.
func (c Colour) String() string {
	switch {
	case c == None:
		return "none"
	case c&FlagTheme != 0:
		if n := c & 0xff; n < ThemeCount {
			return themes[n].name
		}
		return "invalid"
	case c&FlagRGB != 0:
		r, g, b := c.Split()
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	case c&Flag256 != 0:
		return "colour" + strconv.Itoa(int(c&0xff))
	case c == Default:
		return "default"
	case c == Terminal:
		return "terminal"
	case c >= 0 && c <= 7:
		return basic[c]
	case c >= 90 && c <= 97:
		return "bright" + basic[c-90]
	}
	return "invalid"
}

// Output says which colours a terminal can show.
type Output struct {
	// Has256 and HasRGB say that it knows the 256 colours and RGB.
	Has256, HasRGB bool
	// Colours is the number of its colours, when Has256 is false.
	Colours int
	// Theme holds the colours of its theme. Without it, a colour of the theme
	// is one of the first 8.
	Theme *[ThemeCount]Colour
}

// SGR returns the escape sequence that selects c as the colour of the text, or
// of the background. The result is empty when there is none. A nil o is a
// terminal with every colour and no theme.
func (c Colour) SGR(o *Output, background bool) string {
	if o == nil {
		o = &Output{Has256: true, HasRGB: true}
	}
	base := Colour(30)
	if background {
		base = 40
	}
	// C tmux takes a negative number of colours for a very large one.
	colours := uint32(256)
	if !o.Has256 {
		colours = uint32(o.Colours)
	}
	if c&FlagTheme != 0 {
		if n := int(c & 0xff); o.Theme != nil && n < ThemeCount {
			c = o.Theme[n]
		} else {
			c = ThemeTerminal(n)
		}
	}
	if c.IsDefault() {
		return fmt.Sprintf("\x1b[%dm", base+9)
	}
	if !o.HasRGB && c&FlagRGB != 0 {
		c = Nearest(c.Split())
	}
	if colours < 256 && c&Flag256 != 0 {
		c = c.To16()
		if c&8 != 0 {
			c &= 7
			if colours >= 16 {
				c += 90
			}
		}
	} else if colours < 16 && c >= 90 && c <= 97 {
		c -= 90
	}
	switch {
	case c&FlagRGB != 0:
		r, g, b := c.Split()
		return fmt.Sprintf("\x1b[%d;2;%d;%d;%dm", base+8, r, g, b)
	case c&Flag256 != 0:
		return fmt.Sprintf("\x1b[%d;5;%dm", base+8, c&0xff)
	case c >= 0 && c <= 7:
		return fmt.Sprintf("\x1b[%dm", c+base)
	case c >= 90 && c <= 97:
		return fmt.Sprintf("\x1b[%dm", c+base-30)
	}
	return ""
}

// Theme returns whether c, the colour of a background, is light or dark.
func (c Colour) Theme() Theme {
	if c == 90 {
		// Its RGB value is light by a little, but tmux takes it for dark.
		return ThemeDark
	}
	if c = c.ForceRGB(); c == None {
		return ThemeUnknown
	}
	if r, g, b := c.Split(); int(r)+int(g)+int(b) > 382 {
		return ThemeLight
	}
	return ThemeDark
}

// Parse returns the colour that s names in an option. It reports false when
// there is no such colour.
func Parse(s string) (Colour, bool) {
	if len(s) == 7 && s[0] == '#' {
		n, err := strconv.ParseUint(s[1:], 16, 32)
		if err != nil {
			return None, false
		}
		return Colour(n) | FlagRGB, true
	}
	for _, prefix := range []string{"colour", "color"} {
		if hasPrefixFold(s, prefix) {
			n, ok := parseNumber(s[len(prefix):], 255)
			if !ok {
				return None, false
			}
			return n | Flag256, true
		}
	}
	switch {
	case equalFold(s, "default"):
		return Default, true
	case equalFold(s, "terminal"):
		return Terminal, true
	}
	for i := range themes {
		if equalFold(s, themes[i].name) {
			return Colour(i) | FlagTheme, true
		}
	}
	bright := hasPrefixFold(s, "bright")
	for i, name := range basic {
		n := Colour(i)
		if equalFold(s, name) || s == strconv.Itoa(i) {
			return n, true
		}
		if bright && equalFold(s[len("bright"):], name) || s == strconv.Itoa(90+i) {
			return 90 + n, true
		}
	}
	return ByName(s)
}

// ByName returns the colour with a name of X11. The name grey or gray can have
// a number from 0 to 100 after it. It reports false when there is no such
// colour.
func ByName(name string) (Colour, bool) {
	if hasPrefixFold(name, "grey") || hasPrefixFold(name, "gray") {
		if len(name) == 4 {
			return 0xbebebe | FlagRGB, true
		}
		n, ok := parseNumber(name[4:], 100)
		if !ok {
			return None, false
		}
		v := uint8(math.Round(2.55 * float64(n)))
		return RGB(v, v, v), true
	}
	name = lower(name)
	i := sort.Search(len(names), func(i int) bool { return names[i].name >= name })
	if i == len(names) || names[i].name != name {
		return None, false
	}
	return Colour(names[i].rgb) | FlagRGB, true
}

// parseNumber reads a number from 0 to limit as strtonum(3) does.
func parseNumber(s string, limit int64) (Colour, bool) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, spaces), 10, 64)
	if err != nil || n < 0 || n > limit {
		return 0, false
	}
	return Colour(n), true
}

// spaces holds the white space of the C library.
const spaces = " \t\n\v\f\r"

// lower changes only the letters of ASCII, as C does in a locale of UTF-8.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// equalFold reports whether s is name, which is in lower case.
func equalFold(s, name string) bool {
	return len(s) == len(name) && lower(s) == name
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && lower(s[:len(prefix)]) == prefix
}
