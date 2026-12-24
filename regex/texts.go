package regex

// textMatcher reports whether a text matches an expression such as
// ^Package:|^Depends:|^$, whose branches are each only a string of ASCII
// characters, with or without a ^ before it and a $ after it. The package
// regexp takes many times as long for such an expression, which
// debootstrap runs over the list of all packages of Debian.
type textMatcher struct {
	// anchored holds the branches with a ^ or a $.
	anchored []anchoredText
	// free finds the other branches, or is nil when there are none.
	free *stringsMatcher
	// fold is true for the flag ICase. The strings are in lower case then.
	fold bool
}

// anchoredText is a string that matches at the start of a text, at its
// end, or as the whole text.
type anchoredText struct {
	text       string
	start, end bool
}

// maxAnchored is the most branches with a ^ or a $ of a text matcher. It
// compares each of them with each text, so a longer list goes to the
// package regexp.
const maxAnchored = 64

// textsOf returns the matcher of the expression root, or nil when a branch
// is not only a string of ASCII characters with its anchors.
func textsOf(root *node, icase bool) *textMatcher {
	m := &textMatcher{fold: icase}
	var free []string
	for _, n := range branches(nil, root) {
		subs := []*node{n}
		if n.op == opConcat {
			subs = n.subs
		}
		var a anchoredText
		if len(subs) > 0 && subs[0].op == opBOL {
			a.start, subs = true, subs[1:]
		}
		if len(subs) > 0 && subs[len(subs)-1].op == opEOL {
			a.end, subs = true, subs[:len(subs)-1]
		}
		text, ok := literalText(&node{op: opConcat, subs: subs}, icase)
		if !ok {
			return nil
		}
		if !a.start && !a.end {
			free = append(free, text)
			continue
		}
		a.text = text
		m.anchored = append(m.anchored, a)
	}
	if len(m.anchored) > maxAnchored {
		return nil
	}
	if len(free) > 0 {
		if m.free = newStringsMatcher(free, icase); m.free == nil {
			return nil
		}
	}
	return m
}

// branches appends the branches of the expression n to list, with those of
// the groups and the branches inside it that hold nothing else.
func branches(list []*node, n *node) []*node {
	switch n.op {
	case opGroup, opAlt:
		for _, s := range n.subs {
			list = branches(list, s)
		}
		return list
	case opConcat:
		if len(n.subs) == 1 {
			return branches(list, n.subs[0])
		}
	case opEmpty:
		n = &node{op: opConcat}
	}
	return append(list, n)
}

// textMatch reports whether s matches a branch of m.
func textMatch[T string | []byte](m *textMatcher, s T) bool {
	for _, a := range m.anchored {
		k := len(s) - len(a.text)
		switch {
		case k < 0, a.start && a.end && k != 0:
			continue
		case a.start:
			k = 0
		}
		if equalText(s[k:k+len(a.text)], a.text, m.fold) {
			return true
		}
	}
	return m.free != nil && stringsMatch(m.free, s)
}

// equalText reports whether s, which is as long as text, equals it. With
// fold, text is in lower case and a letter of s matches in either case.
func equalText[T string | []byte](s T, text string, fold bool) bool {
	if fold {
		return equalFoldASCII(s, text)
	}
	return string(s) == text
}
