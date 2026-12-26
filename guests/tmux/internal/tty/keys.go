/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the reading of keys of tty-keys.c of tmux (D107).

package tty

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/key"
)

const (
	// maxInput is the limit for input that waits for its end.
	maxInput = 32 << 20
	// pasteTime is the number of seconds after which a paste ends without its
	// marker.
	pasteTime = 5
	// queryDelay is the shortest time for which a part of a sequence waits
	// while the terminal has a question to answer.
	queryDelay = 500
	pasteEnd   = "\x1b[201~"
)

// match says whether input is a sequence.
type match uint8

const (
	matchNo match = iota
	// matchMore says that the input can be the start of the sequence.
	matchMore
	matchYes
)

// parsed is a key or an answer at the start of the input.
type parsed struct {
	key   key.Code
	size  int
	mouse key.MouseEvent
	// noMeta says that an Escape before the key is a key of its own.
	noMeta bool
	// apply acts on an answer of the terminal, or is nil.
	apply func()
}

// keyNode is a node of the tree of the sequences of keys.
type keyNode struct {
	key  key.Code
	next map[byte]*keyNode
}

// find follows s from n and returns the node at which it ends, with the number
// of bytes that it used. The result is nil when no key starts so. As in C, a key
// ends the search when no longer one starts with it.
func (n *keyNode) find(s []byte) (*keyNode, int) {
	for i := range len(s) {
		if n = n.next[s[i]]; n == nil {
			return nil, 0
		}
		if i == len(s)-1 || n.next == nil && n.key != key.Unknown {
			return n, i + 1
		}
	}
	return nil, 0
}

// add gives the sequence s to a key. When a key is the start of s and nothing
// else is, that key changes and s does not get into the tree, as in C.
func (n *keyNode) add(s string, k key.Code) {
	if found, _ := n.find([]byte(s)); found != nil {
		found.key = k
		return
	}
	for i := range len(s) {
		child := n.next[s[i]]
		if child == nil {
			child = &keyNode{key: key.Unknown}
			if n.next == nil {
				n.next = make(map[byte]*keyNode)
			}
			n.next[s[i]] = child
		}
		n = child
	}
	n.key = k
}

// BuildKeys makes the tree of the keys again. The server calls it when the
// option user-keys changes.
func (t *TTY) BuildKeys() {
	root := &keyNode{key: key.Unknown}
	add := func(s string, k key.Code) {
		// A string of C ends at a NUL.
		if s, _, _ = strings.Cut(s, "\x00"); s != "" {
			root.add(s, k)
		}
	}
	for _, e := range xtermKeys {
		for i := 2; i < len(xtermModifiers); i++ {
			add(strings.Replace(e.seq, "_", strconv.Itoa(i), 1), e.key|xtermModifiers[i])
		}
	}
	for _, e := range rawKeys {
		add(e.seq, e.key)
	}
	for _, e := range capKeys {
		add(t.term.String(e.cap), e.key)
	}
	for i := range key.MaxUser + 1 {
		add(t.config.Options.UserKeys[i], key.User+key.Code(i))
	}
	t.keys = root
}

// Input takes what the terminal sent, and gives the events to the host.
func (t *TTY) Input(data []byte) {
	if t.Flags&FlagOpened == 0 {
		return
	}
	t.in = append(t.in, data...)
	t.searched, t.added, t.unfinished = t.unfinished, len(data), 0
	for t.nextKey() {
	}
	for len(t.in) > maxInput && t.Flags&FlagTimer != 0 {
		t.expireKey()
	}
}

// expireKey is what happens when the rest of a sequence does not come.
func (t *TTY) expireKey() {
	t.stopTimer(&t.keyTimer)
	if t.Flags&FlagTimer != 0 {
		for t.nextKey() {
		}
	}
}

// nextKey reads one key from the input. It reports false when there is none.
func (t *TTY) nextKey() bool {
	if len(t.in) == 0 {
		return false
	}
	if !t.host.Attached() {
		t.stopTimer(&t.keyTimer)
		t.Flags &^= FlagTimer
		t.in = nil
		return true
	}
	if (t.BracketPaste || t.AssumePaste) && t.config.Now().Unix()-t.PasteTime.Unix() > pasteTime {
		t.BracketPaste, t.AssumePaste = false, false
	}

	k, m := t.readKey(t.in, false)
	if m == matchMore {
		if t.Flags&FlagTimer == 0 {
			t.waitKey()
			return false
		}
		if t.keyTimer != nil {
			return false
		}
		k, _ = t.readKey(t.in, true)
	}
	t.stopTimer(&t.keyTimer)
	t.Flags &^= FlagTimer
	t.takeKey(&k)
	return true
}

// waitKey starts the timer for a sequence without its end.
func (t *TTY) waitKey() {
	delay := max(t.config.Options.EscapeTime, 1)
	const requests = FlagWaitForeground | FlagWaitBackground | FlagClipboardQuery | FlagSizeQuery | FlagPixelQuery
	switch {
	case t.BracketPaste && prefix(t.in, pasteEnd) == matchMore, t.Flags&requests != 0,
		t.Flags&allRequests != allRequests, t.host.AwaitsReply():
		delay = max(delay, queryDelay)
	}
	t.restart(&t.keyTimer, time.Duration(delay)*time.Millisecond, t.expireKey)
	t.Flags |= FlagTimer
}

// takeKey acts on a key and removes it from the input.
func (t *TTY) takeKey(k *parsed) {
	data := append([]byte(nil), t.in[:k.size]...)
	if t.in = t.in[k.size:]; len(t.in) == 0 {
		t.in = nil
	}
	switch {
	case k.apply != nil:
		k.apply()
		k.key = key.Unknown
	case k.key == key.Mouse:
		b := k.mouse.B
		if k.mouse.SGRType != ' ' {
			b = k.mouse.SGRB
		}
		t.MouseX, t.MouseY, t.MouseB = k.mouse.X, k.mouse.Y, k.mouse.B
		t.MouseModifiers = int(b & key.MouseModifiers)
	}

	switch k.key & key.MaskKey {
	case key.PasteStart:
		t.AssumePaste, t.BracketPaste = false, true
		t.PasteTime = t.config.Now()
	case key.PasteEnd:
		t.BracketPaste = false
	}
	switch k.key {
	case key.FocusIn, key.FocusOut:
		t.host.Handle(FocusEvent{In: k.key == key.FocusIn})
	case key.Unknown:
		return
	}
	e := KeyEvent{Key: k.key, Mouse: k.mouse, Data: data}
	if t.BracketPaste || k.key.IsPaste() {
		e.Key |= key.Paste
	}
	t.host.Handle(e)
}

// readKey reads the key at the start of the input. With expired, more input does
// not come, and the result is always a key.
func (t *TTY) readKey(buf []byte, expired bool) (parsed, match) {
	k, m := t.lookup(buf, expired)
	if m != matchNo {
		return k, m
	}
	if buf[0] == '\x1b' && len(buf) > 1 {
		switch k, m = t.lookup(buf[1:], expired); {
		case m == matchMore:
			return k, m
		case m == matchYes && k.noMeta:
			// The sequence has its own modifiers, so the Escape is a key.
			return parsed{key: '\x1b', size: 1}, matchYes
		case m == matchYes:
			k.key |= key.Meta
			k.size++
			return k, matchYes
		}
		return parsed{key: t.plainKey(buf[1], key.Meta), size: 2}, matchYes
	}
	return parsed{key: t.plainKey(buf[0], 0), size: 1}, matchYes
}

// plainKey returns the key of a byte that is not part of a sequence.
func (t *TTY) plainKey(c byte, meta key.Code) key.Code {
	k := key.Code(c)
	if k == key.C0NUL {
		k = ' ' | key.Ctrl
	}
	// The terminal knows better than its description what the key sends.
	if t.config.Erase != 0 && k == key.Code(t.config.Erase) {
		k = key.Backspace
	}
	// A control character without a key of its own is a letter with Ctrl.
	if only := k & key.MaskKey; only < 0x20 && only != key.C0HT && only != key.C0CR && only != key.C0ESC {
		if only |= 0x40; only >= 'A' && only <= 'Z' {
			only |= 0x20
		}
		k = only | key.Ctrl
	}
	return k | meta
}

// lookup finds a sequence or a character of UTF-8 at the start of the input.
func (t *TTY) lookup(buf []byte, expired bool) (parsed, match) {
	// Everything in a paste is text, up to the marker at its end.
	if t.BracketPaste {
		switch prefix(buf, pasteEnd) {
		case matchYes:
			return parsed{key: key.PasteEnd | key.ImpliedMeta, size: len(pasteEnd), noMeta: true}, matchYes
		case matchMore:
			if !expired {
				return parsed{}, matchMore
			}
		}
		return t.lookupUTF8(buf, expired)
	}

	if k, m := t.lookupReply(buf); m == matchYes || m == matchMore && !expired {
		k.noMeta = true
		return k, m
	}
	n, size := t.keys.find(buf)
	switch {
	case n != nil && !expired && (n.key == key.Unknown || n.next != nil):
		return parsed{}, matchMore
	case n != nil && n.key != key.Unknown:
		k := parsed{key: n.key, size: size, noMeta: n.key&key.ImpliedMeta != 0}
		switch n.key {
		case key.FocusIn, key.FocusOut, key.ReportDarkTheme, key.ReportLightTheme:
			k.noMeta = true
		}
		return k, matchYes
	}
	return t.lookupUTF8(buf, expired)
}

func (t *TTY) lookupUTF8(buf []byte, expired bool) (parsed, match) {
	var d char.Data
	if d.Open(buf[0]) != char.More {
		return parsed{}, matchNo
	}
	size := int(d.Size)
	if len(buf) < size {
		if expired {
			return parsed{}, matchNo
		}
		return parsed{}, matchMore
	}
	state := char.More
	for _, c := range buf[1:size] {
		state = t.config.Chars.Append(&d, c)
	}
	if state != char.Done {
		return parsed{}, matchNo
	}
	c, ok := t.config.Chars.Pack(&d)
	if !ok {
		return parsed{}, matchNo
	}
	return parsed{key: key.Code(c), size: size}, matchYes
}

// prefix reports whether buf starts with s.
func prefix(buf []byte, s string) match {
	n := min(len(buf), len(s))
	switch {
	case string(buf[:n]) != s[:n]:
		return matchNo
	case n < len(s):
		return matchMore
	}
	return matchYes
}

// parameters returns the digits and semicolons after the first two bytes of a
// sequence that starts with CSI, and the byte that ends them. A sequence with
// too many has no match.
func parameters(buf []byte) (params string, final byte, m match) {
	if m := prefix(buf, "\x1b["); m != matchYes {
		return "", 0, m
	}
	const limit = 64
	for i := 2; i < len(buf); i++ {
		if i == limit {
			return "", 0, matchNo
		}
		if c := buf[i]; (c < '0' || c > '9') && c != ';' {
			return string(buf[2:i]), c, matchYes
		}
	}
	return "", 0, matchMore
}

// twoNumbers reads two numbers with a semicolon between them, as sscanf(3)
// does. It ignores what follows them.
func twoNumbers(s string) (a, b uint32, ok bool) {
	first, rest, ok := strings.Cut(s, ";")
	second, _, _ := strings.Cut(rest, ";")
	if !ok || first == "" || second == "" {
		return 0, 0, false
	}
	return wrapNumber(first), wrapNumber(second), true
}

// wrapNumber returns the low 32 bits of a number of digits, where the largest
// one has 64 bits.
func wrapNumber(s string) uint32 {
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return math.MaxUint32
	}
	return uint32(n)
}

// lookupExtended reads an extended key, which is \033[27;m;k~ or \033[k;mu. k is
// the number of the key and m the modifiers.
func (t *TTY) lookupExtended(buf []byte) (parsed, match) {
	params, final, m := parameters(buf)
	if m != matchYes {
		return parsed{}, m
	}
	var number, modifiers uint32
	ok := false
	switch final {
	case '~':
		if rest, found := strings.CutPrefix(params, "27;"); found {
			modifiers, number, ok = twoNumbers(rest)
		}
	case 'u':
		number, modifiers, ok = twoNumbers(params)
	}
	if !ok {
		return parsed{}, matchNo
	}

	k := key.Code(number)
	switch {
	case t.config.Erase != 0 && number == uint32(t.config.Erase):
		k = key.Backspace
	case number > 0x7f:
		d, ok := t.config.Chars.FromRune(rune(number))
		if !ok {
			return parsed{}, matchNo
		}
		c, ok := t.config.Chars.Pack(&d)
		if !ok {
			return parsed{}, matchNo
		}
		k = key.Code(c)
	}

	if modifiers > 0 {
		modifiers--
		if modifiers&1 != 0 {
			k |= key.Shift
		}
		if modifiers&(2|8) != 0 {
			k |= key.Meta | key.ImpliedMeta
		}
		if modifiers&4 != 0 {
			k |= key.Ctrl
		}
	}
	if k&key.MaskKey == key.C0HT && k&key.Shift != 0 {
		k = key.BackTab | k&^key.MaskKey&^key.Shift
	}
	// Some terminals send S-a as A and others as S-A. A character that prints
	// loses the Shift, because that needs no knowledge of the keyboard.
	only := k & key.MaskKey
	if (only > 0x20 && only < 0x7f || k.IsUnicode()) && k&key.MaskModifiers == key.Shift {
		k &^= key.Shift
	}
	return parsed{key: k, size: len(params) + 3}, matchYes
}

// lookupMouse reads an event of the mouse. The old form is \033[M and three
// bytes, which start at 32. The form of SGR is \033[< and three numbers, and M
// at the end for a press or m for a release. Both count from 1.
func (t *TTY) lookupMouse(buf []byte) (parsed, match) {
	var x, y, b, sgr uint32
	var size int
	var valid bool
	final := byte(' ')
	switch old, modern := prefix(buf, "\x1b[M"), prefix(buf, "\x1b[<"); {
	case old == matchMore || modern == matchMore:
		return parsed{}, matchMore
	case old == matchYes:
		if size = 6; len(buf) < size {
			return parsed{}, matchMore
		}
		b, x, y = uint32(buf[3]), uint32(buf[4]), uint32(buf[5])
		valid = b >= key.MouseButtonOffset && x >= key.MousePositionOffset && y >= key.MousePositionOffset
		b -= key.MouseButtonOffset
		x -= key.MousePositionOffset
		y -= key.MousePositionOffset
	case modern == matchYes:
		size = 3
		for i, n := range []*uint32{&sgr, &x, &y} {
			for {
				if size >= len(buf) {
					return parsed{}, matchMore
				}
				c := buf[size]
				size++
				if i < 2 && c == ';' || i == 2 && (c == 'M' || c == 'm') {
					final = c
					break
				}
				if c < '0' || c > '9' {
					return parsed{}, matchNo
				}
				*n = 10*(*n) + uint32(c-'0')
			}
		}
		// Some terminals send a release for the wheel, which nobody wants.
		valid = x >= 1 && y >= 1 && (final != 'm' || !key.Buttons(sgr).IsWheel())
		x--
		y--
		if b = sgr; final == 'm' {
			b = 3
		}
	default:
		return parsed{}, matchNo
	}
	if !valid {
		return parsed{key: key.Unknown, size: size}, matchYes
	}
	return parsed{key: key.Mouse, size: size, mouse: key.MouseEvent{
		X: x, Y: y, B: key.Buttons(b),
		LastX: t.MouseX, LastY: t.MouseY, LastB: t.MouseB,
		SGRType: final, SGRB: key.Buttons(sgr),
	}}, matchYes
}
