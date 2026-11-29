package repl

// This file ports the commands of shell words from bashline.c of bash 5.3:
// shell-forward-word, shell-backward-word, shell-kill-word,
// shell-backward-kill-word and shell-transpose-words. A shell word ends at
// a blank or at a metacharacter of the shell, one of ()<>;&|, that no quote
// and no backslash protects. So "one two" with its quotes is one word.
// Every position is an offset in bytes. A byte of a character of several
// bytes is never a blank or a metacharacter, so the scans go byte by byte.

import (
	"strings"

	"github.com/xo/rline"
)

// wordDelim reports whether c ends a shell word when nothing quotes it, as
// the blanks and the metacharacters of bash do.
func wordDelim(c byte) bool {
	return strings.IndexByte(" \t()<>;&|", c) >= 0
}

// charIsQuoted reports whether a quote or a backslash protects the byte at
// index of s, as char_is_quoted of bash finds it. The quotes that open and
// close a string count as quoted too.
func charIsQuoted(s string, index int) bool {
	passNext := false
	for i := 0; i <= index && i < len(s); {
		c := s[i]
		switch {
		case passNext:
			passNext = false
			if i >= index {
				return true
			}
			i++
		case c == '\\':
			passNext = true
			i++
		case c == '$' && i+2 < len(s) && s[i+1] == '\'':
			if i = skipQuoted(s, i+2, '\''); i > index {
				return true
			}
		case c == '\'' || c == '"':
			if i = skipQuoted(s, i+1, c); i > index {
				return true
			}
		default:
			i++
		}
	}
	return false
}

// skipQuoted returns the offset after the quote that closes a string of s
// that starts at i, after its opening quote. In double quotes, a backslash
// protects the next byte. A string that does not close ends with s.
func skipQuoted(s string, i int, quote byte) int {
	for ; i < len(s); i++ {
		switch {
		case s[i] == quote:
			return i + 1
		case s[i] == '\\' && quote == '"':
			i++
		}
	}
	return len(s)
}

// skipToDelim returns the offset of the first delim in s from i that no
// backslash protects, and that is not in a quoted string of the other
// quote, as skip_to_delim of bash finds the quote that closes a string. It
// returns the length of s when there is none.
func skipToDelim(s string, i int, delim byte) int {
	for i < len(s) {
		switch c := s[i]; {
		case c == '\\':
			i += 2
		case c == delim:
			return i
		case c == '\'' || c == '"':
			i = skipQuoted(s, i+1, c)
		default:
			i++
		}
	}
	return len(s)
}

// wordEnd returns the offset after the shell word of s that starts at p.
func wordEnd(s string, p int) int {
	for p < len(s) && !wordDelim(s[p]) {
		switch s[p] {
		case '\\':
			p++
		case '\'', '"':
			p = skipToDelim(s, p+1, s[p])
		}
		if p < len(s) {
			p++
		}
	}
	return min(p, len(s))
}

// forwardShellWord returns where the cursor at p goes to over count shell
// words of s: to the end of each word, as shell-forward-word does. bell is
// true when no word is left, and the cursor goes to the end.
func forwardShellWord(s string, p, count int) (int, bool) {
	if count < 0 {
		return backwardShellWord(s, p, -count), false
	}
	for ; count > 0; count-- {
		if p >= len(s) {
			return len(s), false
		}
		// In a quoted string, the word ends after the string.
		if charIsQuoted(s, p) && p > 0 && s[p-1] != '\\' {
			p++
			for p < len(s) && charIsQuoted(s, p) {
				p++
			}
			continue
		}
		for p < len(s) && wordDelim(s[p]) {
			p++
		}
		if p >= len(s) {
			return len(s), true
		}
		if p = wordEnd(s, p); p >= len(s) {
			return len(s), false
		}
	}
	return p, false
}

// backwardShellWord returns where the cursor at p goes to back over count
// shell words of s: to the start of each word, as shell-backward-word
// does.
func backwardShellWord(s string, p, count int) int {
	if count < 0 {
		p, _ = forwardShellWord(s, p, -count)
		return p
	}
	for ; count > 0; count-- {
		if p <= 0 {
			return 0
		}
		// Step off the word when the cursor is at its start, and back over
		// the blanks and the metacharacters before it.
		p--
		for p > 0 && wordDelim(s[p]) && !charIsQuoted(s, p) {
			p--
		}
		if p == 0 {
			return 0
		}
		prev := p
		for p > 0 {
			if wordDelim(s[p]) && !charIsQuoted(s, p) {
				p = prev
				break
			}
			prev = p
			p--
		}
	}
	return p
}

// shellForwardWord moves the cursor to the end of the next shell word, as
// shell-forward-word does.
func shellForwardWord(l *rline.Line) {
	p, bell := forwardShellWord(l.Text(), l.Cursor(), l.Count())
	l.Replace(l.Text(), p)
	if bell {
		l.Bell()
	}
}

// shellBackwardWord moves the cursor to the start of the shell word before
// it, as shell-backward-word does.
func shellBackwardWord(l *rline.Line) {
	l.Replace(l.Text(), backwardShellWord(l.Text(), l.Cursor(), l.Count()))
}

// shellKillWord kills from the cursor to the end of the next shell word,
// onto the kill ring, as shell-kill-word does.
func shellKillWord(l *rline.Line) {
	if n := l.Count(); n < 0 {
		killBackward(l, -n)
	} else {
		killForward(l, n)
	}
}

// shellBackwardKillWord kills from the start of the shell word before the
// cursor to the cursor, onto the kill ring, as shell-backward-kill-word
// does.
func shellBackwardKillWord(l *rline.Line) {
	if n := l.Count(); n < 0 {
		killForward(l, -n)
	} else {
		killBackward(l, n)
	}
}

// killForward kills over count shell words from the cursor, and rings the
// bell when no word is left.
func killForward(l *rline.Line, count int) {
	p := l.Cursor()
	end, bell := forwardShellWord(l.Text(), p, count)
	if end != p {
		l.Kill(p, end)
	}
	if bell {
		l.Bell()
	}
}

// killBackward kills back over count shell words from the cursor.
func killBackward(l *rline.Line, count int) {
	p := l.Cursor()
	if start := backwardShellWord(l.Text(), p, count); start != p {
		l.Kill(start, p)
	}
}

// shellTransposeWords swaps the shell word before the cursor with the one
// after it, and leaves the cursor after both, as shell-transpose-words
// does. It rings the bell when there are not two words.
func shellTransposeWords(l *rline.Line) {
	s, count := l.Text(), l.Count()
	if count == 0 {
		return
	}
	w2End, _ := forwardShellWord(s, l.Cursor(), count)
	w2Beg := backwardShellWord(s, w2End, 1)
	w1Beg := backwardShellWord(s, w2Beg, count)
	w1End, _ := forwardShellWord(s, w1Beg, 1)
	if w1Beg == w2Beg || w2Beg < w1End {
		l.Bell()
		return
	}
	text := s[:w1Beg] + s[w2Beg:w2End] + s[w1End:w2Beg] + s[w1Beg:w1End] + s[w2End:]
	l.Replace(text, w2End)
}

// historyWords returns the shell words of the lines of the history, from
// the newest line, each word once, for dynamic-complete-history.
func historyWords(entries []string) []string {
	seen := make(map[string]bool)
	var out []string
	for i := len(entries) - 1; i >= 0; i-- {
		s := entries[i]
		for p := 0; p < len(s); {
			for p < len(s) && wordDelim(s[p]) {
				p++
			}
			if p >= len(s) {
				break
			}
			end := wordEnd(s, p)
			if w := s[p:end]; !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
			p = end
		}
	}
	return out
}

// dabbrevWords returns the shell words of the lines of the history that
// start with prefix, for dabbrev-expand: the newest line first, and the
// words of a line in their order, as bash builds the list. bash does not
// sort the list, so it drops only a word that is the same as the word
// before it.
func dabbrevWords(entries []string, prefix string) []string {
	var out []string
	for i := len(entries) - 1; i >= 0; i-- {
		s := entries[i]
		for p := 0; p < len(s); {
			for p < len(s) && wordDelim(s[p]) {
				p++
			}
			if p >= len(s) {
				break
			}
			end := wordEnd(s, p)
			if w := s[p:end]; strings.HasPrefix(w, prefix) && (len(out) == 0 || out[len(out)-1] != w) {
				out = append(out, w)
			}
			p = end
		}
	}
	return out
}
