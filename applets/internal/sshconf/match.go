package sshconf

import (
	"net/netip"
	"strings"
)

// Match reports whether s matches the pattern pattern, where '*' stands for
// any characters and '?' for one. It takes a time of at most the product of
// the two lengths.
func Match(s, pattern string) bool {
	i, j := 0, 0
	star, mark := -1, 0
	for i < len(s) {
		switch {
		case j < len(pattern) && pattern[j] == '*':
			star, mark = j, i
			j++
		case j < len(pattern) && (pattern[j] == '?' || pattern[j] == s[i]):
			i++
			j++
		case star >= 0:
			mark++
			i, j = mark, star+1
		default:
			return false
		}
	}
	for j < len(pattern) && pattern[j] == '*' {
		j++
	}
	return j == len(pattern)
}

// Verdict is the result of a match against a list of patterns.
type Verdict int

// The results of a match against a list.
const (
	// NoMatch says that no pattern matches.
	NoMatch Verdict = iota
	// Matched says that a pattern matches and no negated one does.
	Matched
	// Negated says that a pattern after '!' matches.
	Negated
)

// MatchWords matches s against the patterns words, as the line Host does. A
// pattern after '!' that matches wins over every other pattern.
func MatchWords(s string, words []string) Verdict {
	v := NoMatch
	for _, p := range words {
		p, neg := strings.CutPrefix(p, "!")
		if !Match(s, p) {
			continue
		}
		if neg {
			return Negated
		}
		v = Matched
	}
	return v
}

// MatchList matches s against the patterns of list, which commas separate.
func MatchList(s, list string) Verdict {
	return MatchWords(s, strings.Split(list, ","))
}

// MatchAddr matches the address addr against list, whose entries are
// patterns, addresses or networks such as 10.0.0.0/8, each with an optional
// '!'. ok is false when an entry with a '/' is not a network, and then
// nothing matches.
func MatchAddr(addr, list string) (v Verdict, ok bool) {
	a, err := netip.ParseAddr(addr)
	valid := err == nil
	if valid {
		a = a.Unmap().WithZone("")
	}
	for e := range strings.SplitSeq(list, ",") {
		e, neg := strings.CutPrefix(e, "!")
		if e == "" {
			return NoMatch, false
		}
		var hit bool
		if strings.Contains(e, "/") {
			n, err := netip.ParsePrefix(e)
			if err != nil || n.Masked().Addr() != n.Addr() {
				// OpenSSH refuses a network whose host bits are set.
				return NoMatch, false
			}
			hit = valid && n.Contains(a)
		} else if n, err := netip.ParseAddr(e); err == nil {
			hit = valid && n.Unmap() == a
		} else {
			hit = Match(strings.ToLower(addr), strings.ToLower(e))
		}
		if !hit {
			continue
		}
		if neg {
			v = Negated
			continue
		}
		if v == NoMatch {
			v = Matched
		}
	}
	return v, true
}
