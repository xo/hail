package pattern

// This file ports the bracket expressions of src/pattern.rs of
// brush-parser, with the rules of bash in the C locale.

// byteSet is a set of bytes.
type byteSet [4]uint64

// add adds c to the set.
func (s *byteSet) add(c byte) {
	s[c>>6] |= 1 << (c & 63)
}

// has reports whether c is in the set.
func (s *byteSet) has(c byte) bool {
	return s[c>>6]&(1<<(c&63)) != 0
}

// fold adds the other case of each ASCII letter of the set.
func (s *byteSet) fold() {
	for c := 'a'; c <= 'z'; c++ {
		u := byte(c) - ('a' - 'A')
		if s.has(byte(c)) || s.has(u) {
			s.add(byte(c))
			s.add(u)
		}
	}
}

// invert replaces the set with the bytes that it does not hold.
func (s *byteSet) invert() {
	for i := range s {
		s[i] = ^s[i]
	}
}

// parseBracket reads the bracket expression that starts at the "[" at the
// offset i of p. It returns the set, the offset after the "]", and whether
// p holds a valid expression there. Without a "]" that closes it, the "["
// is a literal, as in bash.
//
// After the "[", a "!" or a "^" negates the set, and a "]" right after
// either is a member. A member is a byte, a range such as a-z, a class
// such as [:alpha:], an equivalence class such as [=a=], or a collating
// symbol such as [.a.]. A backslash makes the next byte a member.
//
// With fold, the set holds each letter in both cases, before a "!"
// negates it, as nocasematch asks.
func parseBracket(p string, i int, fold bool) (*byteSet, int, bool) {
	set := &byteSet{}
	j := i + 1
	negate := false
	if j < len(p) && (p[j] == '!' || p[j] == '^') {
		negate = true
		j++
	}
	first := true
	for j < len(p) {
		c := p[j]
		if c == ']' && !first {
			if fold {
				set.fold()
			}
			if negate {
				set.invert()
			}
			return set, j + 1, true
		}
		first = false
		if c == '[' && j+1 < len(p) && (p[j+1] == ':' || p[j+1] == '=' || p[j+1] == '.') {
			if end, ok := classEnd(p, j); ok {
				name := p[j+2 : end-2]
				switch p[j+1] {
				case ':':
					addClass(set, name)
				default:
					// In the C locale, an equivalence class and a collating
					// symbol of one byte are that byte.
					if len(name) == 1 {
						set.add(name[0])
					}
				}
				j = end
				continue
			}
		}
		lo, next := member(p, j)
		if next+1 < len(p) && p[next] == '-' && p[next+1] != ']' {
			hi, after := member(p, next+1)
			for b := int(lo); b <= int(hi); b++ {
				set.add(byte(b))
			}
			j = after
			continue
		}
		set.add(lo)
		j = next
	}
	return nil, 0, false
}

// member reads one byte of a bracket expression at the offset j of p, with
// the backslash of an escape removed. It returns the byte and the offset
// after it.
func member(p string, j int) (byte, int) {
	if p[j] == '\\' && j+1 < len(p) {
		return p[j+1], j + 2
	}
	return p[j], j + 1
}

// classEnd returns the offset after the ":]", "=]" or ".]" that closes the
// class that starts at the "[" at the offset j of p.
func classEnd(p string, j int) (int, bool) {
	delim := p[j+1]
	for k := j + 2; k+1 < len(p); k++ {
		if p[k] == delim && p[k+1] == ']' {
			return k + 2, true
		}
		if p[k] == ']' {
			return 0, false
		}
	}
	return 0, false
}

// addClass adds the bytes of the character class name of the C locale,
// such as alpha or digit. A name that is not a class adds nothing.
func addClass(set *byteSet, name string) {
	for b := 0; b < 256; b++ {
		if inClass(name, byte(b)) {
			set.add(byte(b))
		}
	}
}

// inClass reports whether c is in the character class name of the C
// locale.
func inClass(name string, c byte) bool {
	alpha := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	digit := c >= '0' && c <= '9'
	switch name {
	case "alnum":
		return alpha || digit
	case "alpha":
		return alpha
	case "ascii":
		return c < 0x80
	case "blank":
		return c == ' ' || c == '\t'
	case "cntrl":
		return c < 0x20 || c == 0x7f
	case "digit":
		return digit
	case "graph":
		return c > 0x20 && c < 0x7f
	case "lower":
		return c >= 'a' && c <= 'z'
	case "print":
		return c >= 0x20 && c < 0x7f
	case "punct":
		return c > 0x20 && c < 0x7f && !alpha && !digit
	case "space":
		return c == ' ' || c >= '\t' && c <= '\r'
	case "upper":
		return c >= 'A' && c <= 'Z'
	case "xdigit":
		return digit || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	case "word":
		return alpha || digit || c == '_'
	}
	return false
}
