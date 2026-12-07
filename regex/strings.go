package regex

// maxStates is the most states of a strings matcher. Each state takes a
// table of 256 entries of 4 bytes, so the tables take at most 32 MB. A
// larger list of strings goes to the package regexp.
const maxStates = 1 << 15

// stringsMatcher reports whether a text holds any string of a list, with
// the automaton of Aho and Corasick. It reads each byte of the text once,
// so its time does not grow with the number of strings, as grep -F -f
// with a long list of strings needs.
type stringsMatcher struct {
	// next holds, for each state and byte, the state after the byte, at
	// next[state<<8|byte].
	next []int32
	// final is true for a state where a string of the list ends.
	final []bool
	// fold folds each byte of the text to lower case first, for the flag
	// ICase. The strings are in lower case then.
	fold bool
}

// newStringsMatcher returns the matcher of the strings lits, which are
// ASCII, or nil when its tables would be too large.
func newStringsMatcher(lits []string, fold bool) *stringsMatcher {
	size := 1
	for _, s := range lits {
		size += len(s)
	}
	if size > maxStates {
		return nil
	}
	m := &stringsMatcher{fold: fold}
	newState := func() int32 {
		n := int32(len(m.final))
		for range 256 {
			m.next = append(m.next, -1)
		}
		m.final = append(m.final, false)
		return n
	}
	newState()
	// The trie of the strings.
	for _, s := range lits {
		st := int32(0)
		for i := range len(s) {
			k := int(st)<<8 | int(s[i])
			if m.next[k] < 0 {
				// newState grows m.next, so it runs before the
				// assignment. Go does not fix the order of the two in
				// one statement, and TinyGo reads m.next first.
				v := newState()
				m.next[k] = v
			}
			st = m.next[k]
		}
		m.final[st] = true
	}
	// The links of failure, in the order of depth, turned into the table
	// of transitions.
	fail := make([]int32, len(m.final))
	var queue []int32
	for c := range 256 {
		if v := m.next[c]; v < 0 {
			m.next[c] = 0
		} else {
			queue = append(queue, v)
		}
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		m.final[u] = m.final[u] || m.final[fail[u]]
		for c := range 256 {
			k := int(u)<<8 | c
			f := m.next[int(fail[u])<<8|c]
			if v := m.next[k]; v < 0 {
				m.next[k] = f
			} else {
				fail[v] = f
				queue = append(queue, v)
			}
		}
	}
	return m
}

// stringsMatch reports whether s holds a string of the list of m.
func stringsMatch[T string | []byte](m *stringsMatcher, s T) bool {
	if m.final[0] {
		return true
	}
	st := int32(0)
	for i := range len(s) {
		c := s[i]
		if m.fold && 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		st = m.next[int(st)<<8|int(c)]
		if m.final[st] {
			return true
		}
	}
	return false
}
