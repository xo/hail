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
func Braces(cfg *Config, word string) []string {
	if !strings.Contains(word, "{") {
		return []string{word}
	}
	parts, err := syntax.ParseBraceExpansions(word, cfg.Options)
	if err != nil || parts == nil {
		return []string{word}
	}
	return combine(parts)
}

// combine returns every word that the parts make, in order: each word of
// the first part, followed by each word of the rest.
func combine(parts []syntax.BraceExpressionOrText) []string {
	out := []string{""}
	for _, p := range parts {
		alts := expandPart(p)
		next := make([]string, 0, len(out)*len(alts))
		for _, prefix := range out {
			for _, a := range alts {
				next = append(next, prefix+a)
			}
		}
		out = next
	}
	return out
}

// expandPart returns the words of one part: its text, or the words of each
// member of its brace expression.
func expandPart(p syntax.BraceExpressionOrText) []string {
	switch p := p.(type) {
	case *syntax.BraceExpressionOrTextText:
		return []string{p.Text}
	case *syntax.BraceExpressionOrTextExpr:
		var out []string
		for _, m := range p.Expr {
			out = append(out, expandMember(m)...)
		}
		return out
	}
	return nil
}

// expandMember returns the words of a member of a brace expression.
func expandMember(m syntax.BraceExpressionMember) []string {
	switch m := m.(type) {
	case *syntax.BraceExpressionMemberNumberSequence:
		return numberSequence(m)
	case *syntax.BraceExpressionMemberCharSequence:
		return charSequence(m)
	case *syntax.BraceExpressionMemberChild:
		return combine(m.Children)
	}
	return nil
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
func charSequence(m *syntax.BraceExpressionMemberCharSequence) []string {
	step := abs64(m.Increment)
	if step == 0 {
		step = 1
	}
	var out []string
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

// seqChar returns the text of the character c of a sequence such as
// {A..z}, as the rest of the expansion reads it. A "`" is text, and a "\"
// is an empty word, as in bash, where the backslash quotes nothing.
func seqChar(c rune) string {
	switch c {
	case '`':
		return "\\`"
	case '\\':
		return "''"
	}
	return string(c)
}

// abs64 returns the absolute value of n. The smallest int64 stays as it
// is, and the parser never gives it as an increment.
func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
