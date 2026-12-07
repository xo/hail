package tree

import (
	"bufio"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// patMatch reports whether the name name matches the pattern pat of -P or
// -I. A pattern holds alternatives split by "|". In each, * matches any
// run of characters, ? one character, [...] one character of a set, where
// a leading ! or ^ inverts the set, and \ quotes the next character.
func patMatch(pat, name string, fold bool) bool {
	for _, alt := range strings.Split(pat, "|") {
		if globMatch(alt, name, fold, false) {
			return true
		}
	}
	return false
}

// globMatch reports whether s matches the glob pattern p. When slash is
// true, * and ? do not match "/", and ** matches across it, as in a
// .gitignore file.
func globMatch(p, s string, fold, slash bool) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			double := len(p) > 1 && p[1] == '*'
			rest := strings.TrimLeft(p, "*")
			if double && slash {
				// "**/" matches no folder too.
				if strings.HasPrefix(rest, "/") && globMatch(rest[1:], s, fold, slash) {
					return true
				}
			}
			for i := 0; i <= len(s); i++ {
				if globMatch(rest, s[i:], fold, slash) {
					return true
				}
				if i < len(s) && slash && !double && s[i] == '/' {
					return false
				}
			}
			return false
		case '?':
			if len(s) == 0 || slash && s[0] == '/' {
				return false
			}
			_, n := utf8.DecodeRuneInString(s)
			p, s = p[1:], s[n:]
		case '[':
			r, n := utf8.DecodeRuneInString(s)
			if len(s) == 0 {
				return false
			}
			ok, width, valid := classMatch(p, r, fold)
			if !valid {
				if s[0] != '[' {
					return false
				}
				p, s = p[1:], s[1:]
				continue
			}
			if !ok {
				return false
			}
			p, s = p[width:], s[n:]
		case '\\':
			if len(p) > 1 {
				p = p[1:]
			}
			fallthrough
		default:
			pr, pn := utf8.DecodeRuneInString(p)
			sr, sn := utf8.DecodeRuneInString(s)
			if len(s) == 0 || !sameRune(pr, sr, fold) {
				return false
			}
			p, s = p[pn:], s[sn:]
		}
	}
	return len(s) == 0
}

// sameRune reports whether a and b are equal, without case when fold is
// true.
func sameRune(a, b rune, fold bool) bool {
	if a == b {
		return true
	}
	return fold && unicode.ToLower(a) == unicode.ToLower(b)
}

// classMatch matches the rune r against the class at the start of p, such
// as [a-z]. It returns whether r matches, the width of the class in p, and
// false when p holds no whole class.
func classMatch(p string, r rune, fold bool) (ok bool, width int, valid bool) {
	i := 1
	neg := false
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		neg = true
		i++
	}
	first := true
	for i < len(p) {
		if p[i] == ']' && !first {
			return ok != neg, i + 1, true
		}
		first = false
		lo, n := utf8.DecodeRuneInString(p[i:])
		if p[i] == '\\' && i+1 < len(p) {
			lo, n = utf8.DecodeRuneInString(p[i+1:])
			n++
		}
		i += n
		hi := lo
		if i+1 < len(p) && p[i] == '-' && p[i+1] != ']' {
			var m int
			hi, m = utf8.DecodeRuneInString(p[i+1:])
			i += 1 + m
		}
		if lo <= r && r <= hi {
			ok = true
		}
		if fold {
			l := unicode.ToLower(r)
			u := unicode.ToUpper(r)
			if lo <= l && l <= hi || lo <= u && u <= hi {
				ok = true
			}
		}
	}
	return false, 0, false
}

// gitRule is one line of a .gitignore file.
type gitRule struct {
	// base is the folder of the file, relative to the working folder.
	base     string
	pat      string
	neg      bool
	dirOnly  bool
	anchored bool
}

// readGitignore adds the rules of the .gitignore file in the folder dir to
// rules.
func (t *tree) readGitignore(dir string, rules []gitRule) []gitRule {
	f, err := t.inv.Open(path.Join(dir, ".gitignore"))
	if err != nil {
		return rules
	}
	defer f.Close()
	out := append([]gitRule(nil), rules...)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		out = appendRule(out, dir, sc.Text())
	}
	return out
}

// appendRule adds the rule of the line line of a .gitignore file in the
// folder base to rules.
func appendRule(rules []gitRule, base, line string) []gitRule {
	line = strings.TrimRight(line, " \r")
	if line == "" || strings.HasPrefix(line, "#") {
		return rules
	}
	r := gitRule{base: base}
	if strings.HasPrefix(line, "!") {
		r.neg = true
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		r.dirOnly = true
		line = strings.TrimRight(line, "/")
	}
	if strings.Contains(line, "/") {
		r.anchored = true
		line = strings.TrimLeft(line, "/")
	}
	if line == "" {
		return rules
	}
	r.pat = line
	return append(rules, r)
}

// gitIgnored reports whether the rules rules leave out the file p, which
// is a folder when dir is true. The last rule that matches wins.
func gitIgnored(rules []gitRule, p string, dir bool) bool {
	ignored := false
	for _, r := range rules {
		if r.dirOnly && !dir {
			continue
		}
		rel := path.Clean(p)
		if base := path.Clean(r.base); base != "." {
			var ok bool
			if rel, ok = strings.CutPrefix(rel, base+"/"); !ok {
				continue
			}
		}
		var m bool
		if r.anchored {
			m = globMatch(r.pat, rel, false, true)
		} else {
			m = globMatch(r.pat, path.Base(rel), false, true)
		}
		if m {
			ignored = !r.neg
		}
	}
	return ignored
}
