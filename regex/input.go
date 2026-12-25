package regex

import (
	"io"
	"regexp"
	"sort"
	"unicode/utf8"
)

// Input is a text prepared once for many searches in parts of it, such as
// the searches of tac -r at each place from the end of a file back. A
// search in a part takes time that grows with the work of the match, and
// not with the length of the text.
type Input struct {
	s    string
	utf8 bool
	// bad holds, in a locale of UTF-8, the offsets of the bytes that are
	// not part of a character of UTF-8, in order.
	bad []int
	// t holds the characters of s for the backtracking matcher. It is
	// made on the first search that needs it.
	t *text
	// at holds what MatchAt needs for one expression.
	at *atState
}

// atState holds what MatchAt needs to match the expression re. first and
// next are expressions of the package regexp, anchored at the start of
// the text: first matches re, and next matches one character before re.
// v and slots are for the backtracking matcher.
type atState struct {
	re          *Regexp
	first, next *regexp.Regexp
	v           *visits
	slots       []int
}

// Prepare prepares the text s for searches by re with FindIn. An Input
// that one Regexp prepared also works with another Regexp that has the
// same flag UTF8.
func (re *Regexp) Prepare(s string) *Input {
	in := &Input{s: s, utf8: re.flags&UTF8 != 0}
	if in.utf8 {
		for i := 0; i < len(s); {
			r, n := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 {
				in.bad = append(in.bad, i)
			}
			i += n
		}
	}
	return in
}

// FindIn returns what Find returns for the part of the text in[start:end],
// with the offsets in the whole text. The part is a text of its own, so
// that ^ matches at start and $ at end, and with the flag Anchored a match
// starts at start. A part that is not inside the text, or that ends before
// it starts, holds no match, as re_search of glibc finds none for a negative
// length.
func (re *Regexp) FindIn(in *Input, start, end int) []int {
	if re.none || start < 0 || end > len(in.s) || start > end {
		return nil
	}
	part := in.s[start:end]
	isUTF8 := re.flags&UTF8 != 0
	if isUTF8 != in.utf8 || isUTF8 && !(in.boundary(start) && in.boundary(end)) {
		// The characters of the part differ from those of the whole
		// text. A start inside a character of UTF-8 is rare.
		return shift(re.Find(part), start)
	}
	if re.re != nil && (!isUTF8 || in.valid(start, end)) {
		r := &partReader{s: part, utf8: isUTF8}
		return shift(re.re.FindReaderSubmatchIndex(r), start)
	}
	t := in.chars()
	lo, hi := t.index(start), t.index(end)
	view := &text{runes: t.runes[lo:hi], off: t.off[lo : hi+1], utf8: t.utf8}
	m := re.search(view, 0, &budget{})
	if m == nil {
		return nil
	}
	return view.offsets(m)
}

// MatchAt returns the longest match that starts at start in the text
// in[:end], with its groups as Find returns them, or nil. The text before
// start counts for the tests at start, such as \< and \b, and ^ with
// the flag NewlineAnchor. A start inside a character of UTF-8 holds no
// match. The expression must not have the flag Anchored, and in must come
// from an expression with the same flag UTF8.
func (re *Regexp) MatchAt(in *Input, start, end int) []int {
	isUTF8 := re.flags&UTF8 != 0
	if re.none || start < 0 || end > len(in.s) || start > end || isUTF8 != in.utf8 ||
		isUTF8 && !(in.boundary(start) && in.boundary(end)) {
		return nil
	}
	st := in.at
	if st == nil || st.re != re {
		st = &atState{re: re}
		if re.re != nil {
			// A failure leaves the backtracking matcher to do the work.
			st.first, _ = regexp.Compile(`\A(?:` + re.src + `)`)
			st.next, _ = regexp.Compile(`\A(?s:.)(?:` + re.src + `)`)
			if st.first != nil && st.next != nil {
				st.first.Longest()
				st.next.Longest()
			} else {
				st.first, st.next = nil, nil
			}
		}
		in.at = st
	}
	if st.first != nil {
		// The character before start comes first, so that the tests at
		// start see it.
		from := start
		if from > 0 {
			from--
			for isUTF8 && !in.boundary(from) {
				from--
			}
		}
		if !isUTF8 || in.valid(from, end) {
			r := &partReader{s: in.s[from:end], utf8: isUTF8}
			ex := st.next
			if from == start {
				ex = st.first
			}
			m := shift(ex.FindReaderSubmatchIndex(r), from)
			if m != nil {
				m[0] = start
			}
			return m
		}
	}
	t := in.chars()
	lo, hi := t.index(start), t.index(end)
	view := &text{runes: t.runes[:hi], off: t.off[:hi+1], utf8: t.utf8}
	nslots := 2 * (re.ngroups + 1)
	if st.slots == nil {
		loops := 0
		for _, in := range re.prog {
			if (in.op == iProgress || in.op == iCheck) && in.n+1 > loops {
				loops = in.n + 1
			}
		}
		st.slots = make([]int, nslots+loops)
		if !re.backrefs {
			st.v = &visits{nprog: len(re.prog)}
		}
	}
	for i := range st.slots {
		st.slots[i] = -1
	}
	st.v.reset()
	m := re.run(view, lo, st.slots, nslots, st.v, &budget{left: maxSteps})
	if m == nil {
		return nil
	}
	return view.offsets(m)
}

// shift adds k to each offset of m that is not -1.
func shift(m []int, k int) []int {
	for i, v := range m {
		if v >= 0 {
			m[i] = v + k
		}
	}
	return m
}

// isBad reports whether the byte at i is not part of a character of
// UTF-8.
func (in *Input) isBad(i int) bool {
	k := sort.SearchInts(in.bad, i)
	return k < len(in.bad) && in.bad[k] == i
}

// boundary reports whether the offset i is at the start of a character,
// or at the end of the text.
func (in *Input) boundary(i int) bool {
	return !in.utf8 || i == len(in.s) || utf8.RuneStart(in.s[i]) || in.isBad(i)
}

// valid reports whether in[start:end] is valid UTF-8. Both offsets are at
// the start of a character.
func (in *Input) valid(start, end int) bool {
	k := sort.SearchInts(in.bad, start)
	return k == len(in.bad) || in.bad[k] >= end
}

// chars returns the characters of the whole text, made once.
func (in *Input) chars() *text {
	if in.t == nil {
		in.t = newText(in.s, in.utf8)
	}
	return in.t
}

// index returns the index of the character at the byte offset i, which is
// at the start of a character or at the end of the text.
func (t *text) index(i int) int {
	if !t.utf8 {
		return i
	}
	return sort.SearchInts(t.off, i)
}

// partReader gives the characters of a text to the package regexp one at
// a time, so that a match that ends early reads no more of the text.
// Outside UTF-8 each byte is a character, as Latin-1, and the offsets
// that come back are byte offsets.
type partReader struct {
	s    string
	i    int
	utf8 bool
}

// ReadRune returns the next character and its length in bytes.
func (r *partReader) ReadRune() (rune, int, error) {
	if r.i >= len(r.s) {
		return 0, 0, io.EOF
	}
	if c := r.s[r.i]; !r.utf8 || c < utf8.RuneSelf {
		r.i++
		return rune(c), 1, nil
	}
	c, n := utf8.DecodeRuneInString(r.s[r.i:])
	r.i += n
	return c, n, nil
}
