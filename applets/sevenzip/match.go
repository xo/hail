package sevenzip

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// pattern is a name of the command line in parts, to compare with the
// names of an archive.
type pattern struct {
	parts     []string
	recursion recursion
	include   bool
	// wild is true when the last part has a wildcard.
	wild bool
}

// matcher takes the names that the patterns of the command line name.
type matcher struct {
	patterns []pattern
	noCase   bool
	// exact reads "*" and "?" as they are.
	exact bool
}

// hasWildcard reports whether the name s has a wildcard.
func hasWildcard(s string) bool {
	return strings.ContainsAny(s, "*?")
}

// newMatcher returns the matcher of names. When all is true and no name
// takes files, it takes every file.
func (o *options) newMatcher(names []nameSpec, all bool) *matcher {
	m := &matcher{noCase: o.noCase, exact: o.spd}
	if all && !hasIncludes(names) {
		m.patterns = append(m.patterns, pattern{parts: []string{"*"}, include: true, wild: true})
	}
	for _, n := range names {
		p := pattern{recursion: n.recursion, include: n.include}
		p.parts = strings.Split(strings.TrimSuffix(n.text, "/"), "/")
		p.wild = !m.exact && hasWildcard(p.parts[len(p.parts)-1])
		m.patterns = append(m.patterns, p)
	}
	return m
}

// match reports whether m takes the file of the name name, whose parts "/"
// divides. A pattern that matches a folder takes the files in it.
func (m *matcher) match(name string) bool {
	parts := strings.Split(name, "/")
	return !m.has(parts, false) && m.has(parts, true)
}

// excluded reports whether a pattern leaves out the file name.
func (m *matcher) excluded(name string) bool {
	return m.has(strings.Split(name, "/"), false)
}

// has reports whether a pattern whose include is include matches the parts
// of a name, or of a folder above it.
func (m *matcher) has(parts []string, include bool) bool {
	for i := range m.patterns {
		p := &m.patterns[i]
		if p.include != include {
			continue
		}
		last := 0
		if p.recursion == recurseAll || p.recursion == recurseWild && p.wild {
			last = len(parts) - len(p.parts)
		}
		for start := 0; start <= last; start++ {
			if m.prefix(p.parts, parts[start:]) {
				return true
			}
		}
	}
	return false
}

// prefix reports whether the parts of the pattern p match the first parts
// of the name.
func (m *matcher) prefix(p, name []string) bool {
	if len(p) > len(name) {
		return false
	}
	for i := range p {
		if !m.part(p[i], name[i]) {
			return false
		}
	}
	return true
}

// part reports whether the pattern p matches one part of a name.
func (m *matcher) part(p, name string) bool {
	if m.exact || !hasWildcard(p) {
		return p == name || m.noCase && strings.EqualFold(p, name)
	}
	return matchWildcard(p, name, m.noCase)
}

// matchWildcard reports whether the pattern p matches name. "*" matches
// any text, and "?" one character.
func matchWildcard(p, name string, noCase bool) bool {
	star, next := -1, 0
	i, j := 0, 0
	for j < len(name) {
		r, n := utf8.DecodeRuneInString(name[j:])
		if i < len(p) {
			if p[i] == '*' {
				star, next = i, j
				i++
				continue
			}
			q, k := utf8.DecodeRuneInString(p[i:])
			if q == '?' || q == r && p[i:i+k] == name[j:j+n] || noCase && unicode.ToUpper(q) == unicode.ToUpper(r) {
				i += k
				j += n
				continue
			}
		}
		if star < 0 {
			return false
		}
		_, n = utf8.DecodeRuneInString(name[next:])
		next += n
		i, j = star+1, next
	}
	return strings.Trim(p[i:], "*") == ""
}
