/*
 * Copyright (c) 2026 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package server

import (
	"slices"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// promptType is the kind of a prompt. Each kind has its own history.
type promptType uint8

const (
	promptCommand promptType = iota
	promptSearch
	promptTypes = 2
)

func (t promptType) String() string {
	if t == promptSearch {
		return "search"
	}
	return "command"
}

func parsePromptType(text string) (promptType, bool) {
	for t := range promptType(promptTypes) {
		if t.String() == text {
			return t, true
		}
	}
	return 0, false
}

// promptFlags change how a prompt works.
type promptFlags uint16

const (
	// promptSingle ends the prompt after one character.
	promptSingle promptFlags = 1 << iota
	// promptNumeric ends the prompt at a key that is not a digit.
	promptNumeric
	// promptIncremental tells of each change. The text of the user follows a
	// sign: = for a new text, + and - to search on and back.
	promptIncremental
	// promptNoFormat takes the first input as it is, and not as a format.
	promptNoFormat
	// promptOneKey ends the prompt with the name of the first key.
	promptOneKey
	// promptAccept answers yes to a prompt with promptSingle.
	promptAccept
	// promptQuoteNext is set after C-v.
	promptQuoteNext
	// promptBackspaceExit ends an empty prompt at backspace.
	promptBackspaceExit
	promptNoFreeze
	// promptCommandMode is the command mode of vi.
	promptCommandMode
	// promptInPane and promptInMode are for the formats.
	promptInPane
	promptInMode
	// promptEditArrows moves the cursor with left and right in an incremental
	// prompt.
	promptEditArrows
)

func (f promptFlags) String() string {
	names := [...]string{
		"SINGLE", "NUMERIC", "INCREMENTAL", "NOFORMAT", "KEY", "ACCEPT", "QUOTENEXT", "BSPACE_EXIT", "NOFREEZE",
		"COMMANDMODE", "ISPANE", "ISMODE", "EDITARROWS",
	}
	var list []string
	for i, name := range names {
		if f&(1<<i) != 0 {
			list = append(list, name)
		}
	}
	return strings.Join(list, ",")
}

// promptKeyResult is what a prompt did with a key.
type promptKeyResult uint8

const (
	promptKeyNotHandled promptKeyResult = iota
	promptKeyHandled
	// promptKeyClose ends the prompt.
	promptKeyClose
	// promptKeyMove is a key such as up, for the list behind the prompt.
	promptKeyMove
)

// promptAnswer is what a prompt tells its owner. canceled is set when the user
// left the prompt, and there is no text then.
type promptAnswer struct {
	text     string
	canceled bool
	result   promptKeyResult
}

// promptConfig is what a prompt starts with.
type promptConfig struct {
	// client is for the formats, and can be nil. target can be nil too.
	client *client
	target *target
	// label and input are formats: the text before the input, and the input at
	// the start.
	label, input string
	kind         promptType
	flags        promptFlags
	// options are those of a session.
	options *options.Set
	// answer gets each answer. It returns true to keep the prompt open. The client
	// is the one of the key, and can be nil for a prompt in a pane.
	answer func(*client, promptAnswer) bool
	// free is called once when the prompt is gone. It can be nil.
	free func()
}

// prompt is a line that the user edits.
type prompt struct {
	promptConfig
	srv *server
	// asker is the client that answer gets.
	asker *client
	// about is the target, for the formats.
	about  target
	text   []char.Data
	cursor int
	// last is the first input of an incremental prompt, which starts empty.
	last   string
	closed bool

	history [promptTypes]int
	// copied is the text that C-w removed. It is nil when there is none.
	copied []char.Data

	matches []promptMatch
	// matchStart is the start of the word that the matches complete, and match
	// the number of the selected one, from 1. It is 0 for none.
	matchStart, match int

	vi         bool
	separators string
	looks      promptLooks
}

func (s *server) newPrompt(cfg promptConfig) *prompt {
	o := cfg.options
	if o == nil {
		o = s.sessionOptions
	}
	const keysVi = 1
	q := &prompt{
		promptConfig: cfg, srv: s, about: noTarget(0), vi: o.Number("status-keys") == keysVi,
		separators: o.Text("word-separators"), looks: newPromptLooks(o),
	}
	if cfg.target != nil {
		q.about = q.about.copyOf(*cfg.target)
	}
	input := q.expandInput(cfg.input)
	if q.flags&promptIncremental != 0 {
		q.last = input
	} else {
		q.setText(input)
	}
	return q
}

// newFormats returns the formats of the target of the prompt.
func (q *prompt) newFormats() *formats {
	flags := formatStatus
	if q.client == nil {
		flags = 0
	}
	ft := q.srv.newFormats(q.client, nil, flags)
	if t := &q.about; t.valid() {
		ft.defaults(q.client, t.session, t.link, t.pane)
	} else {
		ft.defaults(q.client, nil, nil, nil)
	}
	return ft
}

func (q *prompt) expandInput(input string) string {
	if q.flags&promptNoFormat != 0 {
		return input
	}
	ft := q.newFormats()
	ft.Flags &^= formatStatus
	return ft.expandTime(input)
}

// setText replaces the text and moves the cursor to its end.
func (q *prompt) setText(text string) {
	q.text = q.srv.chars.Split(text)
	q.cursor = len(q.text)
}

// String returns the text. As in C tmux, it ends at a zero byte, which the user
// can type after C-v.
func (q *prompt) String() string {
	text, _, _ := strings.Cut(char.Merge(q.text), "\x00")
	return text
}

// release ends the prompt.
func (q *prompt) release() {
	if q.free != nil {
		q.free()
		q.free = nil
	}
}

// tell gives an answer to the owner. It returns true when the prompt stays open.
func (q *prompt) tell(a promptAnswer) bool {
	if q.answer(q.asker, a) {
		return true
	}
	q.closed = true
	return false
}

// startIncremental tells the owner of the empty text at the start.
func (q *prompt) startIncremental() {
	if q.flags&promptIncremental != 0 {
		q.tell(promptAnswer{text: "=" + q.String(), result: promptKeyHandled})
	}
}

// update gives the prompt another label and another text.
func (q *prompt) update(label, input string) {
	q.label = label
	q.setText(q.expandInput(input))
	if q.flags&promptCommandMode != 0 && q.cursor != 0 {
		q.cursor--
	}
	q.history = [promptTypes]int{}
	q.closed = false
	q.clearMatches()
}

// setCursor sets the look of the cursor.
func (q *prompt) setCursor(scr *screen.Screen) {
	l := &q.looks.insert
	if q.flags&promptCommandMode != 0 {
		l = &q.looks.command
	}
	scr.SetDefaultCursor(l.cursorStyle, l.cursorColour)
}

// cursorScreen returns a screen that has only the look of the cursor.
func (q *prompt) cursorScreen() *screen.Screen {
	scr := &screen.Screen{CursorColour: colour.None}
	q.setCursor(scr)
	return scr
}

// at returns the character at a place, or an empty one after the end.
func (q *prompt) at(i int) *char.Data {
	if i < len(q.text) {
		return &q.text[i]
	}
	return &char.Data{}
}

func isIn(list string, d *char.Data) bool {
	return d.Size == 1 && d.Width == 1 && strings.IndexByte(list, d.Bytes[0]) >= 0
}

func isSpace(d *char.Data) bool { return isIn(" ", d) }

// keypadKey returns the key without the keypad.
func keypadKey(k key.Code) key.Code {
	const first, keys = key.KPSlash, "/*-789+456123\r0."
	if k >= first && k < first+key.Code(len(keys)) {
		return key.Code(keys[k-first])
	}
	return k
}

// viKey says what to do with a key of vi.
type viKey uint8

const (
	viDrop viKey = iota
	// viEdit is for a key that does what it does in emacs.
	viEdit
	viInsert
)

// translateInsert is for the insert mode of vi.
func (q *prompt) translateInsert(k key.Code) (what viKey, redraw bool) {
	switch k {
	case 'a' | key.Ctrl, 'c' | key.Ctrl, 'e' | key.Ctrl, 'g' | key.Ctrl, 'h' | key.Ctrl, '\t', 'k' | key.Ctrl,
		'n' | key.Ctrl, 'p' | key.Ctrl, 't' | key.Ctrl, 'u' | key.Ctrl, 'v' | key.Ctrl, 'w' | key.Ctrl,
		'y' | key.Ctrl, '\n', '\r', key.Left | key.Ctrl, key.Right | key.Ctrl, key.Backspace, key.Delete,
		key.Down, key.End, key.Home, key.Left, key.Right, key.Up:
		return viEdit, false
	case key.C0ESC, '[' | key.Ctrl:
		q.flags |= promptCommandMode
		if q.cursor != 0 {
			q.cursor--
		}
		return viDrop, true
	}
	return viInsert, false
}

// translateCommand is for the command mode of vi. It returns the key of emacs
// that does the same.
func (q *prompt) translateCommand(k key.Code) (to key.Code, what viKey, redraw bool) {
	switch k {
	case 'A', 'I', 'C', 's', 'a', 'S', 'i':
		q.flags &^= promptCommandMode
		redraw = true
	}
	switch k {
	case key.Backspace:
		return key.Left, viEdit, redraw
	case 'A', '$':
		return key.End, viEdit, redraw
	case 'I', '0', '^':
		return key.Home, viEdit, redraw
	case 'C', 'D':
		return 'k' | key.Ctrl, viEdit, redraw
	case 'X':
		return key.Backspace, viEdit, redraw
	case 'b':
		return 'b' | key.Meta, viEdit, redraw
	case 'B', 'e', 'E', 'w', 'W':
		return k | key.VI, viEdit, redraw
	case 'S', 'd':
		return 'u' | key.Ctrl, viEdit, redraw
	case 'p':
		return 'y' | key.Ctrl, viEdit, redraw
	case 'q':
		return 'c' | key.Ctrl, viEdit, redraw
	case 's', key.Delete, 'x':
		return key.Delete, viEdit, redraw
	case key.Down, 'j':
		return key.Down, viEdit, redraw
	case key.Left, 'h':
		return key.Left, viEdit, redraw
	case 'a', key.Right, 'l':
		return key.Right, viEdit, redraw
	case key.Up, 'k':
		return key.Up, viEdit, redraw
	case 'h' | key.Ctrl, 'c' | key.Ctrl, '\n', '\r':
		return k, viEdit, redraw
	}
	return k, viDrop, redraw
}

// key gives the prompt a key. redraw is set when the prompt has to be drawn
// again.
func (q *prompt) key(k key.Code) (r promptKeyResult, redraw bool) {
	q.closed = false
	if q.flags&promptOneKey != 0 {
		q.tell(promptAnswer{text: k.Text(keyChars{q.srv.chars}, false), result: promptKeyClose})
		q.closed = true
		return promptKeyClose, false
	}
	k = keypadKey(k &^ key.MaskFlags)

	if len(q.matches) != 0 {
		redraw = true
		switch {
		case k == '\t' || k == key.BackTab:
			q.cycleMatches(k == key.BackTab)
			return promptKeyHandled, true
		case (k == '\r' || k == '\n') && q.match != 0:
			q.acceptMatch(q.match - 1)
			return q.changed('=', promptKeyHandled), true
		}
		q.clearMatches()
	}
	if q.flags&promptNumeric != 0 {
		if k >= '0' && k <= '9' {
			return q.insert(k, redraw)
		}
		q.tell(promptAnswer{text: q.String(), result: promptKeyClose})
		q.closed = true
		return promptKeyNotHandled, redraw
	}
	if q.flags&(promptSingle|promptQuoteNext) != 0 {
		switch base := k.Base(); {
		case base == key.Backspace:
			k = 0x7f
		case base > 0x7f:
			if !k.IsUnicode() {
				return promptKeyHandled, redraw
			}
			k = base
		case k&key.Ctrl != 0:
			k &= 0x1f
		default:
			k = base
		}
		q.flags &^= promptQuoteNext
		return q.insert(k, redraw)
	}
	if q.vi {
		var what viKey
		var changed bool
		if q.flags&promptCommandMode == 0 {
			what, changed = q.translateInsert(k)
		} else {
			k, what, changed = q.translateCommand(k)
		}
		redraw = redraw || changed
		switch what {
		case viDrop:
			return promptKeyHandled, redraw
		case viInsert:
			return q.insert(k, redraw)
		}
	}
	if r := q.checkMove(k); r != promptKeyNotHandled {
		return r, redraw
	}
	return q.edit(k, redraw)
}

// checkMove tells the owner of an incremental prompt of a key that moves in its
// list.
func (q *prompt) checkMove(k key.Code) promptKeyResult {
	if q.flags&promptIncremental == 0 {
		return promptKeyNotHandled
	}
	switch k {
	case key.Up, key.Down, key.PageUp, key.PageDown:
	case key.Left, key.Right:
		if q.flags&promptEditArrows != 0 {
			return promptKeyNotHandled
		}
	default:
		return promptKeyNotHandled
	}
	if !q.tell(promptAnswer{text: q.String(), result: promptKeyMove}) {
		return promptKeyClose
	}
	return promptKeyMove
}

// done gives the owner the last answer.
func (q *prompt) done(a promptAnswer, redraw bool) (promptKeyResult, bool) {
	a.result = promptKeyClose
	if !q.tell(a) {
		return promptKeyClose, redraw
	}
	return promptKeyHandled, true
}

// keepInside moves the cursor of the command mode of vi from the end to the last
// character.
func (q *prompt) keepInside() {
	if q.flags&promptCommandMode != 0 && q.cursor != 0 && q.cursor == len(q.text) {
		q.cursor--
	}
}

// changed is for a new text. sign says how an incremental prompt goes on.
func (q *prompt) changed(sign byte, r promptKeyResult) promptKeyResult {
	q.keepInside()
	if q.flags&promptIncremental != 0 {
		q.tell(promptAnswer{text: string(rune(sign)) + q.String(), result: promptKeyHandled})
	}
	return r
}

// insert puts the character of a key at the cursor.
func (q *prompt) insert(k key.Code, redraw bool) (promptKeyResult, bool) {
	var d char.Data
	switch {
	case k <= 0x7f:
		if d = char.OneByte(byte(k)); k <= 0x1f || k == 0x7f {
			d.Width = 2
		}
	case k.IsUnicode():
		if d = q.srv.chars.Unpack(char.Char(k)); d.Size == 0 { //nolint:gosec // the low bits hold the character
			return promptKeyHandled, redraw
		}
	default:
		return promptKeyHandled, redraw
	}
	q.text = slices.Insert(q.text, q.cursor, d)
	q.cursor++
	r := promptKeyHandled
	if q.flags&promptSingle != 0 {
		if len(q.text) != 1 {
			q.closed = true
			r = promptKeyClose
		} else {
			r, _ = q.done(promptAnswer{text: q.String()}, redraw)
		}
	}
	return q.changed('=', r), true
}

// edit does what a key of emacs asks for.
func (q *prompt) edit(k key.Code, redraw bool) (promptKeyResult, bool) {
	sign, changed := byte('='), true
	switch k {
	case key.Left, 'b' | key.Ctrl:
		q.cursor, changed = max(q.cursor-1, 0), false
	case key.Right, 'f' | key.Ctrl:
		q.cursor, changed = min(q.cursor+1, len(q.text)), false
	case key.Home, 'a' | key.Ctrl:
		q.cursor, changed = 0, false
	case key.End, 'e' | key.Ctrl:
		q.cursor, changed = len(q.text), false
	case '\t':
		changed = q.complete()
	case key.Backspace, 'h' | key.Ctrl:
		if q.flags&promptBackspaceExit != 0 && len(q.text) == 0 {
			return q.done(promptAnswer{canceled: true}, redraw)
		}
		if changed = q.cursor != 0; changed {
			q.replace(q.cursor-1, q.cursor, nil)
		}
	case key.Delete, 'd' | key.Ctrl:
		if changed = q.cursor != len(q.text); changed {
			q.replace(q.cursor, q.cursor+1, nil)
		}
	case 'u' | key.Ctrl:
		q.replace(0, len(q.text), nil)
	case 'k' | key.Ctrl:
		if changed = q.cursor != len(q.text); changed {
			q.replace(q.cursor, len(q.text), nil)
		}
	case 'w' | key.Ctrl:
		start := q.wordBefore(q.separators)
		q.copied = append([]char.Data{}, q.text[start:q.cursor]...)
		q.replace(start, q.cursor, nil)
	case key.Right | key.Ctrl, 'f' | key.Meta:
		q.nextWord(false, q.separators)
	case 'E' | key.VI:
		q.nextWordEnd("")
	case 'e' | key.VI:
		q.nextWordEnd(q.separators)
	case 'W' | key.VI:
		q.nextWord(true, "")
	case 'w' | key.VI:
		q.nextWord(true, q.separators)
	case 'B' | key.VI:
		q.cursor = q.wordBefore("")
	case key.Left | key.Ctrl, 'b' | key.Meta:
		q.cursor = q.wordBefore(q.separators)
	case key.Up, 'p' | key.Ctrl:
		var text string
		if text, changed = q.srv.history.up(&q.history, q.kind); changed {
			q.setText(text)
		}
	case key.Down, 'n' | key.Ctrl:
		q.setText(q.srv.history.down(&q.history, q.kind))
	case 'y' | key.Ctrl:
		changed = q.paste()
	case 't' | key.Ctrl:
		at := min(q.cursor+1, len(q.text))
		if changed = at >= 2; changed {
			q.text[at-2], q.text[at-1] = q.text[at-1], q.text[at-2]
			q.cursor = at
		}
	case '\r', '\n':
		text := q.String()
		if text != "" {
			q.srv.history.add(text, q.kind, q.srv.historyLimit())
		}
		return q.done(promptAnswer{text: text}, redraw)
	case key.C0ESC, '[' | key.Ctrl, 'c' | key.Ctrl, 'g' | key.Ctrl:
		return q.done(promptAnswer{canceled: true}, redraw)
	case 'r' | key.Ctrl, 's' | key.Ctrl:
		if changed = q.flags&promptIncremental != 0; !changed {
			break
		}
		switch {
		case len(q.text) == 0:
			q.setText(q.last)
		case k == 'r'|key.Ctrl:
			sign = '-'
		default:
			sign = '+'
		}
	case 'v' | key.Ctrl:
		q.flags |= promptQuoteNext
		changed = false
	default:
		return q.insert(k, redraw)
	}
	if changed {
		return q.changed(sign, promptKeyHandled), true
	}
	q.keepInside()
	return promptKeyHandled, true
}

// replace puts characters in place of a part of the text, and the cursor after
// them.
func (q *prompt) replace(from, to int, with []char.Data) {
	q.text = slices.Replace(q.text, from, to, with...)
	q.cursor = from + len(with)
}

// paste inserts the text that C-w removed, or else the newest paste buffer up
// to its first control character.
func (q *prompt) paste() bool {
	add := q.copied
	if add == nil {
		b := q.srv.topBuffer()
		if b == nil {
			return false
		}
		rest := b.data
		for len(rest) > 0 {
			// One character has at most four bytes.
			d, n := q.srv.chars.Read(string(rest[:min(len(rest), 4)]))
			if n == 0 {
				if rest[0] <= 0x1f || rest[0] >= 0x7f {
					break
				}
				d, n = char.OneByte(rest[0]), 1
			}
			add = append(add, d)
			rest = rest[n:]
		}
	}
	q.replace(q.cursor, q.cursor, add)
	return true
}

// nextWord moves the cursor to the end of the word, or to the start of the next
// one for vi.
func (q *prompt) nextWord(vi bool, separators string) {
	i, size := q.cursor, len(q.text)
	skipSpaces := func() {
		for i != size && isSpace(q.at(i)) {
			i++
		}
	}
	if !vi {
		skipSpaces()
	}
	if i == size {
		q.cursor = i
		return
	}
	class := isIn(separators, q.at(i)) && !isSpace(q.at(i))
	for {
		i++
		if isSpace(q.at(i)) {
			if vi {
				skipSpaces()
			}
			break
		}
		if i == size || class != isIn(separators, q.at(i)) {
			break
		}
	}
	q.cursor = i
}

// nextWordEnd moves the cursor to the last character of the next word.
func (q *prompt) nextWordEnd(separators string) {
	i, size := q.cursor, len(q.text)
	if i == size {
		return
	}
	for {
		i++
		if i == size {
			q.cursor = i
			return
		}
		if !isSpace(q.at(i)) {
			break
		}
	}
	class := isIn(separators, q.at(i))
	for {
		i++
		if i == size || isSpace(q.at(i)) || class != isIn(separators, q.at(i)) {
			break
		}
	}
	q.cursor = i - 1
}

// wordBefore returns the start of the word before the cursor.
func (q *prompt) wordBefore(separators string) int {
	i := q.cursor
	for i != 0 {
		i--
		if !isSpace(q.at(i)) {
			break
		}
	}
	class := isIn(separators, q.at(i))
	for i != 0 {
		i--
		if isSpace(q.at(i)) || class != isIn(separators, q.at(i)) {
			return i + 1
		}
	}
	return i
}
