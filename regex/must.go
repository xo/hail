package regex

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// findGroups puts each group of the expression n into groups, at its number.
func findGroups(n *node, groups []*node) {
	if n.op == opGroup {
		groups[n.n] = n
	}
	for _, s := range n.subs {
		findGroups(s, groups)
	}
}

const (
	// maxMust is the longest text that mustHold looks for. A longer one
	// finds little more, and a back reference to a back reference can double
	// it many times.
	maxMust = 64
	// maxMusts is the most texts that mustHold returns.
	maxMusts = 4
)

// must is what each match of an expression holds.
type must struct {
	// texts holds texts that each match holds, none of them empty.
	texts []string
	// whole is true when each match is the text only, which can be empty.
	// texts is nil then.
	whole bool
	only  string
}

// all returns the texts of m, with the one that is the whole match.
func (m must) all() []string {
	if m.whole && m.only != "" {
		return []string{m.only}
	}
	return m.texts
}

// mustHold returns texts that each match of the expression root holds, the
// longest first, or nil when it finds none. Their letters are in lower case
// with the flag ICase. A search looks for these texts first, which takes far
// less time than a matcher.
func mustHold(root *node, flags Flags, groups []*node) []string {
	known := make([]must, len(groups))
	var walk func(n *node) must
	walk = func(n *node) must {
		switch n.op {
		case opLit:
			s, ok := mustChar(n.r, flags)
			return must{whole: ok, only: s}
		case opAny, opClass:
			return must{}
		case opGroup:
			known[n.n] = walk(n.subs[0])
			return known[n.n]
		case opBackref:
			// The group comes before a back reference to it.
			return known[n.n]
		case opConcat:
			return joinMust(n.subs, walk)
		case opAlt:
			first, same := walk(n.subs[0]), true
			for _, s := range n.subs[1:] {
				m := walk(s)
				same = same && m.whole && first.whole && m.only == first.only
			}
			if !same {
				return must{}
			}
			return first
		case opRepeat:
			m := walk(n.subs[0])
			switch {
			case n.max == 0:
				return must{whole: true}
			case n.min == 0:
				return must{}
			case m.whole && n.min == n.max && len(m.only)*n.min <= maxMust:
				return must{whole: true, only: strings.Repeat(m.only, n.min)}
			}
			return must{texts: m.all()}
		}
		// The empty expression and the assertions take no character.
		return must{whole: true}
	}
	return walk(root).all()
}

// joinMust returns what each match of the expressions subs, one after
// another, holds: the texts of each, where those of some in a row that each
// match one text only make one text.
func joinMust(subs []*node, walk func(*node) must) must {
	var texts []string
	run, whole := "", true
	for _, s := range subs {
		m := walk(s)
		if m.whole && len(run)+len(m.only) <= maxMust {
			run += m.only
			continue
		}
		whole = false
		texts = addMust(texts, run)
		for _, text := range m.all() {
			texts = addMust(texts, text)
		}
		run = ""
	}
	if whole {
		return must{whole: true, only: run}
	}
	return must{texts: addMust(texts, run)}
}

// addMust adds text to texts, which stay in order with the longest first. It
// leaves out a text that another one holds, and the shortest one when there
// are more than maxMusts.
func addMust(texts []string, text string) []string {
	if text == "" || slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, text) }) {
		return texts
	}
	out := make([]string, 0, len(texts)+1)
	for _, s := range texts {
		if !strings.Contains(text, s) {
			out = append(out, s)
		}
	}
	at := slices.IndexFunc(out, func(s string) bool { return len(s) < len(text) })
	if at < 0 {
		at = len(out)
	}
	out = slices.Insert(out, at, text)
	return out[:min(len(out), maxMusts)]
}

// mustChar returns the bytes of the character r in a text. ok is false when a
// match can hold other bytes there.
func mustChar(r rune, flags Flags) (s string, ok bool) {
	switch {
	case flags&ICase != 0:
		if r >= utf8.RuneSelf {
			return "", false
		}
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return string(r), true
	case flags&UTF8 == 0, r >= invalidByte:
		return string([]byte{byte(r)}), true
	}
	return string(r), true
}

// lacks reports whether s lacks a text that each match of re holds, so that
// s holds no match.
func lacks[T string | []byte](re *Regexp, s T) bool {
	if len(re.must) == 0 || !litWorks(re, s) {
		return false
	}
	for _, text := range re.must {
		if indexLit(s, text, re.flags&ICase != 0) < 0 {
			return true
		}
	}
	return false
}

// programSize returns the number of instructions that the expression n takes
// in the program of the backtracking matcher, or a number above maxProg.
func programSize(n *node) int {
	size := 0
	for _, s := range n.subs {
		size = min(size+programSize(s), 2*maxProg)
	}
	switch n.op {
	case opEmpty, opConcat:
	case opGroup:
		size += 2
	case opAlt:
		size += 2 * (len(n.subs) - 1)
	case opRepeat:
		// The product can pass the range of an int of 32 bits.
		one := int64(size)
		all := one*int64(n.max) + int64(n.max-n.min)
		if n.max < 0 {
			all = one*int64(n.min+1) + 4
		}
		size = int(min(all, 2*maxProg))
	default:
		size++
	}
	return size
}
