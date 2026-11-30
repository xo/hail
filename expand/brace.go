package expand

// This file follows src/braceexpansion.rs of brush-core: brace expansion,
// which bash does before any other expansion.

import (
	"strconv"
	"strings"

	"github.com/xo/hail/syntax"
)

// Braces returns the words that brace expansion makes of word, such as
// a1b a2b for a{1,2}b. A word with no brace expression gives itself. The
// words keep their quotes and expansions, which the next steps expand.
//
// A "`" of a sequence such as {Z..a} starts a command substitution in its
// word, as in bash, where brace expansion makes text. When the "`" ends
// its word, it is text. Otherwise no "`" closes the command substitution,
// and the error is bad, a *MessageError. words then holds the words before
// that word, which expand before the error, as in bash.
func Braces(cfg *Config, word string) (words []string, bad error) {
	if !strings.Contains(word, "{") {
		return []string{word}, nil
	}
	parts, err := syntax.ParseBraceExpansions(word, cfg.Options)
	if err != nil || parts == nil {
		return []string{word}, nil
	}
	all := combine(parts)
	words = make([]string, 0, len(all))
	for _, w := range all {
		text, err := w.resolve()
		if err != nil {
			return words, err
		}
		words = append(words, text)
	}
	return words, nil
}

// braceWord is a word that brace expansion makes. ticks holds the offset
// in text of each "`" that a sequence of characters made.
type braceWord struct {
	text  string
	ticks []int
}

// join returns the word w followed by the word a.
func (w braceWord) join(a braceWord) braceWord {
	out := braceWord{text: w.text + a.text}
	if len(w.ticks)+len(a.ticks) == 0 {
		return out
	}
	out.ticks = append(out.ticks, w.ticks...)
	for _, t := range a.ticks {
		out.ticks = append(out.ticks, len(w.text)+t)
	}
	return out
}

// resolve returns the text of the word. A "`" of a sequence that ends the
// word is text. A "`" that more text follows is the error of bash, which
// names the text from the "`" on.
func (w braceWord) resolve() (string, error) {
	if len(w.ticks) == 0 {
		return w.text, nil
	}
	t := w.ticks[0]
	if t+1 < len(w.text) {
		return "", &MessageError{Msg: "bad substitution: no closing \"`\" in " + w.text[t:]}
	}
	return w.text[:t] + "\\`", nil
}

// combine returns every word that the parts make, in order: each word of
// the first part, followed by each word of the rest.
func combine(parts []syntax.BraceExpressionOrText) []braceWord {
	out := []braceWord{{}}
	for _, p := range parts {
		alts := expandPart(p)
		next := make([]braceWord, 0, len(out)*len(alts))
		for _, prefix := range out {
			for _, a := range alts {
				next = append(next, prefix.join(a))
			}
		}
		out = next
	}
	return out
}

// expandPart returns the words of one part: its text, or the words of each
// member of its brace expression.
func expandPart(p syntax.BraceExpressionOrText) []braceWord {
	switch p := p.(type) {
	case *syntax.BraceExpressionOrTextText:
		return []braceWord{{text: p.Text}}
	case *syntax.BraceExpressionOrTextExpr:
		var out []braceWord
		for _, m := range p.Expr {
			out = append(out, expandMember(m)...)
		}
		return out
	}
	return nil
}

// expandMember returns the words of a member of a brace expression.
func expandMember(m syntax.BraceExpressionMember) []braceWord {
	switch m := m.(type) {
	case *syntax.BraceExpressionMemberNumberSequence:
		return textWords(numberSequence(m))
	case *syntax.BraceExpressionMemberCharSequence:
		return charSequence(m)
	case *syntax.BraceExpressionMemberChild:
		return combine(m.Children)
	}
	return nil
}

// textWords returns the words of texts, with no "`" of a sequence.
func textWords(texts []string) []braceWord {
	out := make([]braceWord, len(texts))
	for i, t := range texts {
		out[i] = braceWord{text: t}
	}
	return out
}

// numberSequence returns the numbers of a sequence such as {1..10..2},
// padded with zeros when an end of the sequence starts with a zero.
func numberSequence(m *syntax.BraceExpressionMemberNumberSequence) []string {
	step := uint64(abs64(m.Increment))
	if step == 0 {
		step = 1
	}
	format := func(n int64) string {
		s := strconv.FormatInt(n, 10)
		if m.ZeroPaddedWidth == nil || len(s) >= *m.ZeroPaddedWidth {
			return s
		}
		pad := strings.Repeat("0", *m.ZeroPaddedWidth-len(s))
		if n < 0 {
			return "-" + pad + s[1:]
		}
		return pad + s
	}
	var out []string
	if m.Start <= m.End {
		for n := m.Start; ; {
			out = append(out, format(n))
			if uint64(m.End-n) < step {
				break
			}
			n += int64(step)
		}
		return out
	}
	for n := m.Start; ; {
		out = append(out, format(n))
		if uint64(n-m.End) < step {
			break
		}
		n -= int64(step)
	}
	return out
}

// charSequence returns the characters of a sequence such as {a..e}.
func charSequence(m *syntax.BraceExpressionMemberCharSequence) []braceWord {
	step := abs64(m.Increment)
	if step == 0 {
		step = 1
	}
	var out []braceWord
	if m.Start <= m.End {
		for c := int64(m.Start); ; c += step {
			out = append(out, seqChar(rune(c)))
			if int64(m.End)-c < step {
				return out
			}
		}
	}
	for c := int64(m.Start); ; c -= step {
		out = append(out, seqChar(rune(c)))
		if c-int64(m.End) < step {
			return out
		}
	}
}

// seqChar returns the word of the character c of a sequence such as
// {A..z}, as the rest of the expansion reads it. A "\" is an empty word,
// as in bash, where the backslash quotes nothing. A "`" is one of the
// ticks of its word (see Braces).
func seqChar(c rune) braceWord {
	switch c {
	case '`':
		return braceWord{text: "`", ticks: []int{0}}
	case '\\':
		return braceWord{text: "''"}
	}
	return braceWord{text: string(c)}
}

// abs64 returns the absolute value of n. The smallest int64 stays as it
// is, and the parser never gives it as an increment.
func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
