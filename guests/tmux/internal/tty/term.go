/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates tty-term.c and a part of tty-features.c of tmux (D107).

package tty

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/fnmatch"
	"github.com/xo/hail/guests/tmux/internal/grid"
)

var (
	// ErrNoClear is the error of a terminal that cannot clear its screen.
	ErrNoClear = errors.New("terminal does not support clear")
	// ErrNoCUP is the error of a terminal that cannot move its cursor.
	ErrNoCUP = errors.New("terminal does not support cup")
)

// maxOverride is the size of a buffer of C tmux. An override that does not fit
// ends the list, and a capability of the database loses the rest.
const maxOverride = 8192 - 1

// defaultACS is the character set for lines of a terminal that has none.
const defaultACS = "a#j+k+l+m+n+o-p-q-r-s-t+u+v+w+x|y<z>~."

// Options are the options of a server that change what a terminal does. The
// terminals of a server share one value, and the server changes it when an
// option changes.
type Options struct {
	// Overrides is terminal-overrides, and Features is terminal-features. Each
	// entry starts with a pattern for the name of the terminal.
	Overrides, Features []string
	// DefaultTerminal is default-terminal.
	DefaultTerminal string
	// UserKeys is user-keys, with the number of the key.
	UserKeys map[int]string
	// EscapeTime is escape-time in milliseconds.
	EscapeTime int

	ClearOnAttach  bool
	ExtendedKeys   bool
	FocusEvents    bool
	DisableBackoff bool
}

// Features are the features that a client has. They come from its flag -T,
// from the options and from the answers of the terminal.
type Features struct {
	// On holds the features, and Off those that never apply.
	On, Off feature.Set
	// UTF8 says that the terminal shows UTF-8 (CLIENT_UTF8).
	UTF8 bool
}

// Parse adds the features of a list.
func (f *Features) Parse(list, separators string) {
	feature.Parse(list, separators, &f.On, &f.Off)
}

// value is the value of a capability. kind is capNone when the terminal does
// not have it.
type value struct {
	kind capKind
	text string
	// number is 1 for a flag that is on.
	number int
}

// Term is the description of a terminal: its capabilities, after the options
// and the features changed them.
type Term struct {
	name     string
	options  *Options
	features *Features

	flags   feature.Flags
	applied feature.Set
	values  [NumCaps]value

	// italics is the capability that turns italics on, and separateReset holds
	// the attributes that the terminal can turn off one by one.
	italics       Cap
	separateReset grid.Attr
	// acs maps the characters of the alternative set. 0 means that there is
	// none.
	acs [256]byte
	// setaf and setab keep the sequences of the 256 colours, which most cells
	// need.
	setaf, setab [256]string
}

// NewTerm returns the description of the terminal name. caps holds its
// capabilities as [termcap.Read] returns them, and colorterm is the variable
// COLORTERM of the client. NewTerm adds to features what the options and the
// capabilities tell.
func NewTerm(name string, caps []string, colorterm string, o *Options, features *Features) (*Term, error) {
	t := &Term{name: name, options: o, features: features, flags: feature.DirectCUP}
	for _, c := range caps {
		name, value, _ := strings.Cut(c, "=")
		if i, ok := findCap(name); ok {
			t.setCap(i, value)
		}
	}

	for _, s := range o.Features {
		if rest, ok := t.matches(s); ok {
			features.Parse(rest, ":")
		}
	}
	switch {
	case strings.EqualFold(colorterm, "truecolor"), strings.EqualFold(colorterm, "24bit"):
		features.Parse("RGB", ",")
	case strings.Contains(colorterm, "256"):
		features.Parse("256", ",")
	}

	// The features can use a capability that an override changes.
	t.applyOverrides()
	switch {
	case !t.Has(CapCLEAR):
		return nil, ErrNoClear
	case !t.Has(CapCUP):
		return nil, ErrNoCUP
	}

	// A terminal that is like a VT100 also gets questions about itself, and it
	// supports these features or ignores their sequences.
	if t.flags&feature.LikeVT100 != 0 {
		features.Parse("bpaste,focus,title", ",")
	}
	if (t.Flag(CapTC) || t.Has(CapRGB)) && (!t.Has(CapSETRGBF) || !t.Has(CapSETRGBB)) {
		features.Parse("RGB", ",")
	}
	if t.applyFeatures() {
		t.applyOverrides()
	}
	return t, nil
}

// findCap returns the capability with a name.
func findCap(name string) (Cap, bool) {
	for i := range caps {
		if caps[i].name == name {
			return Cap(i), true
		}
	}
	return 0, false
}

// setCap sets a capability that the client sent.
func (t *Term) setCap(c Cap, s string) {
	switch caps[c].kind {
	case capString:
		t.values[c] = value{kind: capString, text: stripPadding(s)}
	case capNumber:
		t.values[c] = value{}
		if n, ok := parseNumber(s); ok {
			t.values[c] = value{kind: capNumber, number: n}
		}
	case capFlag:
		t.values[c] = value{kind: capFlag}
		if strings.HasPrefix(s, "1") {
			t.values[c].number = 1
		}
	}
}

// parseNumber reads a number from 0 to the largest int of C, as strtonum(3)
// does.
func parseNumber(s string) (int, bool) {
	n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 64)
	return int(n), err == nil && n >= 0 && n <= math.MaxInt32
}

// stripPadding removes the delays, such as $<5>, from a capability.
func stripPadding(s string) string {
	if strings.IndexByte(s, '$') < 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < maxOverride; i++ {
		if strings.HasPrefix(s[i:], "$<") {
			n := strings.IndexByte(s[i:], '>')
			if n < 0 || i+n+1 == len(s) {
				break
			}
			// As in C, the character after a delay is always text.
			i += n + 1
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// nextOverride splits the first part from a list with colons. Two colons stand
// for one. ok is false at the end of the list, or when the part is too long.
func nextOverride(s string) (part, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	var b strings.Builder
	i := 0
	for ; i < len(s); i++ {
		if s[i] == ':' {
			if !strings.HasPrefix(s[i:], "::") {
				break
			}
			i++
		}
		if b.WriteByte(s[i]); b.Len() == maxOverride {
			return "", "", false
		}
	}
	if i < len(s) {
		i++
	}
	return b.String(), s[i:], true
}

// matches reports whether the pattern at the start of an entry of an option
// matches the name of the terminal, and returns the rest of the entry.
func (t *Term) matches(entry string) (string, bool) {
	first, rest, ok := nextOverride(entry)
	return rest, ok && fnmatch.Match(first, t.name, false)
}

// apply changes the capabilities as an entry of terminal-overrides says. With
// keep, a capability that the terminal has does not change.
func (t *Term) apply(list string, keep bool) {
	for {
		s, rest, ok := nextOverride(list)
		if !ok {
			return
		}
		if list = rest; s == "" {
			continue
		}
		name, text, assign := strings.Cut(s, "=")
		remove := false
		if assign {
			if plain, ok := unvis(text); ok {
				text = plain
			}
		} else {
			name, remove = strings.CutSuffix(s, "@")
		}
		c, ok := findCap(name)
		if !ok || keep && t.Has(c) {
			continue
		}
		t.override(c, text, remove)
	}
}

func (t *Term) override(c Cap, text string, remove bool) {
	switch c {
	case CapCUP:
		t.flags &^= feature.DirectCUP
	case CapSETRGBF, CapSETRGBB:
		t.flags &^= feature.DirectRGB
	}
	if remove {
		t.values[c] = value{}
		return
	}
	switch caps[c].kind {
	case capString:
		t.values[c] = value{kind: capString, text: text}
	case capNumber:
		if n, ok := parseNumber(text); ok {
			t.values[c] = value{kind: capNumber, number: n}
		}
	case capFlag:
		t.values[c] = value{kind: capFlag, number: 1}
	}
}

// set turns flags on or off.
func (t *Term) set(f feature.Flags, on bool) {
	if on {
		t.flags |= f
	} else {
		t.flags &^= f
	}
}

// applyOverrides applies terminal-overrides, and then finds again everything
// that depends on the capabilities.
func (t *Term) applyOverrides() {
	for _, s := range t.options.Overrides {
		if rest, ok := t.matches(s); ok {
			t.apply(rest, false)
		}
	}

	// A program that believes to be in screen uses italics for standout.
	t.italics, t.separateReset = CapSMSO, 0
	if d := t.options.DefaultTerminal; t.Has(CapSITM) && d != "screen" && !strings.HasPrefix(d, "screen-") {
		t.italics = CapSITM
		if t.Flag(CapESGR) {
			t.separateReset = grid.AttrSeparateReset
		}
	}

	if t.Flag(CapXT) || strings.HasPrefix(t.String(CapCLEAR), "\x1b[") {
		t.flags |= feature.LikeVT100
	} else {
		t.flags &^= feature.LikeVT100 | feature.DirectCUP
	}
	if t.Has(CapSETRGBF) && t.Has(CapSETRGBB) {
		t.flags |= feature.ColoursRGB
	} else {
		t.flags &^= feature.ColoursRGB | feature.DirectRGB
	}
	t.set(feature.Margins, t.Has(CapCMG) && t.Has(CapCLMG))
	t.set(feature.RectFill, t.Has(CapRECT))
	// Such a terminal wraps before its last column, so nothing can go into the
	// corner at the bottom without a scroll.
	t.set(feature.NoWrap, !t.Flag(CapAM))

	t.acs = [256]byte{}
	acs := defaultACS
	if t.Has(CapACSC) {
		acs = t.String(CapACSC)
	}
	for ; len(acs) >= 2; acs = acs[2:] {
		t.acs[acs[0]] = acs[1]
	}

	t.setaf, t.setab = [256]string{}, [256]string{}
	for i := range t.setaf {
		t.setaf[i] = expand(t.String(CapSETAF), i)
		t.setab[i] = expand(t.String(CapSETAB), i)
	}

	if t.Has(CapMS) {
		invalid := t.Expand(CapMS, "c", "?") == ""
		if t.set(feature.InvalidMs, invalid); invalid {
			t.values[CapMS] = value{}
		}
	}
}

// applyFeatures adds the capabilities of the features of the client. It reports
// whether there was a new feature.
func (t *Term) applyFeatures() bool {
	on := t.features.On &^ t.features.Off
	for bit, f := range on.All() {
		if t.applied&bit != 0 {
			continue
		}
		for _, c := range f.Capabilities {
			t.apply(c, f.Flags&feature.NoReplace != 0)
		}
		t.flags |= f.Flags &^ feature.NoReplace
		switch f.Name {
		case "RGB":
			t.flags |= feature.DirectRGB
		case "utf8":
			t.features.UTF8 = true
		}
	}
	changed := on&^t.applied != 0
	t.applied |= on
	return changed
}

// HasFeature reports whether the terminal has a feature, because of its name or
// because it has all of the capabilities (tty_feature_present).
func (t *Term) HasFeature(name string) bool {
	if name == "utf8" {
		return t.features.UTF8
	}
	bit, f, ok := feature.Find(name)
	switch {
	case !ok || f.Name != name:
		return false
	case t.applied&bit != 0:
		return true
	case len(f.Capabilities) == 0 || name == "ignorefkeys" || t.flags&f.Flags != f.Flags:
		return false
	}
	for _, c := range f.Capabilities {
		c, _, _ = strings.Cut(c, "=")
		if !t.HasName(c) {
			return false
		}
	}
	return true
}

// Name returns the name of the terminal.
func (t *Term) Name() string { return t.name }

// Flags returns what the terminal can do.
func (t *Term) Flags() feature.Flags { return t.flags }

// Has reports whether the terminal has the capability.
func (t *Term) Has(c Cap) bool { return t.values[c].kind != capNone }

// HasName is [Term.Has] for a name.
func (t *Term) HasName(name string) bool {
	c, ok := findCap(name)
	return ok && t.Has(c)
}

// String returns a capability that is a string, without its parameters. The
// result is empty when the terminal does not have it.
func (t *Term) String(c Cap) string { return t.values[c].text }

// Number returns a capability that is a number, or 0.
func (t *Term) Number(c Cap) int { return t.values[c].number }

// Flag reports whether a capability that is a flag is on.
func (t *Term) Flag(c Cap) bool { return t.values[c].number != 0 }

// Expand returns a capability with its parameters, each an int or a string. The
// result is empty when the capability takes others.
func (t *Term) Expand(c Cap, params ...any) string { return expand(t.String(c), params...) }

// expand1 is Expand with one number.
func (t *Term) expand1(c Cap, a int) string {
	if a >= 0 && a < len(t.setaf) {
		switch c {
		case CapSETAF:
			return t.setaf[a]
		case CapSETAB:
			return t.setab[a]
		}
	}
	return t.Expand(c, a)
}

// cup returns the sequence that moves the cursor.
func (t *Term) cup(y, x int) string {
	if t.flags&feature.DirectCUP != 0 {
		return "\x1b[" + strconv.Itoa(y+1) + ";" + strconv.Itoa(x+1) + "H"
	}
	return t.Expand(CapCUP, y, x)
}

// rgb returns the sequence for an RGB colour. c is CapSETRGBF or CapSETRGBB.
func (t *Term) rgb(c Cap, colour colour.Colour) string {
	r, g, b := colour.Split()
	if t.flags&feature.DirectRGB != 0 {
		start := "\x1b[38;2;"
		if c == CapSETRGBB {
			start = "\x1b[48;2;"
		}
		return start + strconv.Itoa(int(r)) + ";" + strconv.Itoa(int(g)) + ";" + strconv.Itoa(int(b)) + "m"
	}
	return t.Expand(c, int(r), int(g), int(b))
}

// Describe returns the line of show-messages -T for a capability.
func (t *Term) Describe(c Cap) string {
	v := t.values[c]
	s := fmt.Sprintf("%4d: %s: ", c, caps[c].name)
	switch v.kind {
	case capString:
		return s + "(string) " + visible(v.text)
	case capNumber:
		return s + "(number) " + strconv.Itoa(v.number)
	case capFlag:
		return s + "(flag) " + strconv.FormatBool(v.number != 0)
	}
	return s + "[missing]"
}

// visible returns the start of s in at most 127 bytes, with its control
// characters as escapes.
func visible(s string) string {
	const limit = 128 - 1
	var b []byte
	for i := range len(s) {
		next := byte(0)
		if i+1 < len(s) {
			next = s[i+1]
		}
		n := len(b)
		if b = char.Vis(b, s[i], char.VisOctal|char.VisCStyle|char.VisTab|char.VisNewline, next); len(b) > limit {
			b = b[:n]
			break
		}
	}
	return string(b)
}
