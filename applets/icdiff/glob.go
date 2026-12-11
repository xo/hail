package icdiff

// token is one part of a pattern of -x: a character, any character, any
// run of characters, or a set of characters.
type token struct {
	kind byte
	r    rune
	// ranges holds the ranges of a set, as pairs of the lowest and the
	// highest character.
	ranges [][2]rune
	negate bool
}

// The kinds of a token.
const (
	tokRune = iota
	tokOne
	tokStar
	tokSet
)

// parseGlob reads a pattern of fnmatch: * matches any run of characters,
// ? one character, [seq] a character of seq and [!seq] a character that
// is not in seq. A range whose end is below its start matches nothing. A
// [ that no ] closes is a plain character. A backslash is a plain
// character.
func parseGlob(p string) []token {
	r := []rune(p)
	var toks []token
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '*':
			if len(toks) == 0 || toks[len(toks)-1].kind != tokStar {
				toks = append(toks, token{kind: tokStar})
			}
		case '?':
			toks = append(toks, token{kind: tokOne})
		case '[':
			j := i + 1
			if j < len(r) && r[j] == '!' {
				j++
			}
			if j < len(r) && r[j] == ']' {
				j++
			}
			for j < len(r) && r[j] != ']' {
				j++
			}
			if j >= len(r) {
				toks = append(toks, token{kind: tokRune, r: '['})
				continue
			}
			toks = append(toks, setToken(r[i+1:j]))
			i = j
		default:
			toks = append(toks, token{kind: tokRune, r: r[i]})
		}
	}
	return toks
}

// setToken returns the token of the set seq, the text between [ and ].
func setToken(seq []rune) token {
	t := token{kind: tokSet}
	if len(seq) > 0 && seq[0] == '!' {
		t.negate = true
		seq = seq[1:]
	}
	for k := 0; k < len(seq); k++ {
		if k+2 < len(seq) && seq[k+1] == '-' {
			if seq[k] <= seq[k+2] {
				t.ranges = append(t.ranges, [2]rune{seq[k], seq[k+2]})
			}
			k += 2
			continue
		}
		t.ranges = append(t.ranges, [2]rune{seq[k], seq[k]})
	}
	return t
}

// matchOne reports whether the token t, which is not a star, matches c.
func (t *token) matchOne(c rune) bool {
	switch t.kind {
	case tokRune:
		return t.r == c
	case tokOne:
		return true
	}
	in := false
	for _, x := range t.ranges {
		if x[0] <= c && c <= x[1] {
			in = true
			break
		}
	}
	return in != t.negate
}

// matchGlob reports whether the pattern toks matches the whole name.
func matchGlob(toks []token, name string) bool {
	s := []rune(name)
	// ok[j] is true when the tokens so far match s[:j].
	ok := make([]bool, len(s)+1)
	ok[0] = true
	for _, t := range toks {
		next := make([]bool, len(s)+1)
		if t.kind == tokStar {
			for j := range ok {
				next[j] = ok[j] || j > 0 && next[j-1]
			}
		} else {
			for j := 1; j <= len(s); j++ {
				next[j] = ok[j-1] && t.matchOne(s[j-1])
			}
		}
		ok = next
	}
	return ok[len(s)]
}
