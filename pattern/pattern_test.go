package pattern

import (
	"testing"
)

// matchTests hold patterns and texts with the answer of bash 5.3, checked
// with [[ $s == $pat ]] on 2026-11-28. ext is true when the case needs
// extglob.
var matchTests = []struct {
	pat, s string
	ext    bool
	want   bool
}{
	{"abc", "abc", false, true},
	{"abc", "abd", false, false},
	{"", "", false, true},
	{"", "a", false, false},
	{"*", "", false, true},
	{"*", "anything", false, true},
	{"a*", "abc", false, true},
	{"a*c", "abbbc", false, true},
	{"a*c", "abbbd", false, false},
	{"*.go", "main.go", false, true},
	{"*.go", "main.gox", false, false},
	{"?", "a", false, true},
	{"?", "", false, false},
	{"??", "ab", false, true},
	{"a?c", "abc", false, true},
	{"a/b", "a/b", false, true},
	{"a*b", "a/b", false, true},
	{"[abc]", "b", false, true},
	{"[abc]", "d", false, false},
	{"[!abc]", "d", false, true},
	{"[^abc]", "a", false, false},
	{"[a-z]x", "qx", false, true},
	{"[a-z]x", "Qx", false, false},
	{"[]]", "]", false, true},
	{"[!]]", "]", false, false},
	{"[a-]", "-", false, true},
	{"[z-a]", "m", false, false},
	{"[[:alpha:]]", "q", false, true},
	{"[[:alpha:]]", "1", false, false},
	{"[[:digit:][:upper:]]", "Q", false, true},
	{"[[:space:]]", "\t", false, true},
	{"[[:punct:]]", "!", false, true},
	{"[[:xdigit:]]*", "fz", false, true},
	{"[", "[", false, true},
	{"[a", "[a", false, true},
	{"a]", "a]", false, true},
	{`\*`, "*", false, true},
	{`\*`, "a", false, false},
	{`a\?c`, "abc", false, false},
	{`a\?c`, "a?c", false, true},
	{`[\]]`, "]", false, true},
	{`\`, `\`, false, true},
	// A "\" at the end after a "*" matches nothing, as in bash. These
	// were checked on 2026-11-30.
	{`*\`, `a\`, false, false},
	{`*?\`, `ab\`, false, false},
	{`?\`, `a\`, false, true},
	{`*a\`, `a\`, false, true},
	{"*a*b*c*", "xaxbxcx", false, true},
	{"*a*b*c*", "xaxcxbx", false, false},
	{"@(a|b)", "a", true, true},
	{"@(a|b)", "ab", true, false},
	{"?(a|b)c", "c", true, true},
	{"?(a|b)c", "ac", true, true},
	{"?(a|b)c", "abc", true, false},
	{"*(ab)", "", true, true},
	{"*(ab)", "ababab", true, true},
	{"*(ab)", "aba", true, false},
	{"+(ab)", "", true, false},
	{"+(ab|c)", "abcab", true, true},
	{"!(foo)", "foo", true, false},
	{"!(foo)", "bar", true, true},
	{"!(foo)", "", true, true},
	{"!(*.c)", "x.c", true, false},
	{"!(*.c)", "x.h", true, true},
	{"a!(b)c", "abc", true, false},
	{"a!(b)c", "axc", true, true},
	{"a!(b)c", "ac", true, true},
	{"@(a|*(b))c", "bbbc", true, true},
	{"*(a|b)*", "zzz", true, true},
	{"@(x", "@(x", true, true},
	{"+(a", "+(a", true, true},
	{"@([)]|x)", ")", true, true},
	{"*(+(a)b)", "aabab", true, true},
	{"@(a|b)", "@(a|b)", false, true},
}

func TestMatch(t *testing.T) {
	for _, tt := range matchTests {
		mode := Mode(0)
		if tt.ext {
			mode = ExtGlob
		}
		if got := Match(tt.pat, tt.s, mode); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pat, tt.s, got, tt.want)
		}
	}
}

func TestMatchNoCase(t *testing.T) {
	tests := []struct {
		pat, s string
		want   bool
	}{
		{"ABC", "abc", true},
		{"a*C", "AxXc", true},
		{"[a-c]", "B", true},
		// bash tests a class on the character as it is.
		{"[[:upper:]]", "b", false},
		{"[!b]", "B", false},
	}
	for _, tt := range tests {
		if got := Match(tt.pat, tt.s, NoCase); got != tt.want {
			t.Errorf("Match(%q, %q, NoCase) = %v, want %v", tt.pat, tt.s, got, tt.want)
		}
	}
}

func TestPrefixSuffix(t *testing.T) {
	tests := []struct {
		pat, s  string
		longest bool
		suffix  bool
		want    int
		ok      bool
	}{
		{"*.", "a.b.c", false, false, 2, true},
		{"*.", "a.b.c", true, false, 4, true},
		{".*", "a.b.c", false, true, 3, true},
		{".*", "a.b.c", true, true, 1, true},
		{"x", "a.b.c", false, false, 0, false},
		{"x", "a.b.c", false, true, 0, false},
		{"*", "abc", false, false, 0, true},
		{"*", "abc", true, false, 3, true},
		{"*", "abc", false, true, 3, true},
		{"*", "abc", true, true, 0, true},
	}
	for _, tt := range tests {
		p := Compile(tt.pat, 0)
		var got int
		var ok bool
		if tt.suffix {
			got, ok = p.MatchSuffix(tt.s, tt.longest)
		} else {
			got, ok = p.MatchPrefix(tt.s, tt.longest)
		}
		if got != tt.want || ok != tt.ok {
			t.Errorf("%q on %q (longest %v, suffix %v) = %d, %v, want %d, %v",
				tt.pat, tt.s, tt.longest, tt.suffix, got, ok, tt.want, tt.ok)
		}
	}
}

func TestFind(t *testing.T) {
	tests := []struct {
		pat, s     string
		start      int
		wantI, wnJ int
		ok         bool
	}{
		{"b*c", "abcabc", 0, 1, 6, true},
		{"b", "abcabc", 2, 4, 5, true},
		{"z", "abc", 0, 0, 0, false},
		{"", "abc", 0, 0, 0, true},
	}
	for _, tt := range tests {
		i, j, ok := Compile(tt.pat, 0).Find(tt.s, tt.start)
		if i != tt.wantI || j != tt.wnJ || ok != tt.ok {
			t.Errorf("Find(%q, %q, %d) = %d, %d, %v, want %d, %d, %v",
				tt.pat, tt.s, tt.start, i, j, ok, tt.wantI, tt.wnJ, tt.ok)
		}
	}
}

func TestHasMeta(t *testing.T) {
	tests := []struct {
		pat  string
		mode Mode
		want bool
	}{
		{"abc", 0, false},
		{"a*", 0, true},
		{"a?", 0, true},
		{`a\*`, 0, false},
		{"[", 0, false},
		{"[a]", 0, true},
		{"a]", 0, false},
		{"+(a)", 0, false},
		{"+(a)", ExtGlob, true},
		{"@(a)", ExtGlob, true},
		{"!(a)", ExtGlob, true},
		{"a+b", ExtGlob, false},
	}
	for _, tt := range tests {
		if got := HasMeta(tt.pat, tt.mode); got != tt.want {
			t.Errorf("HasMeta(%q, %d) = %v, want %v", tt.pat, tt.mode, got, tt.want)
		}
	}
}

func TestQuote(t *testing.T) {
	for _, s := range []string{"a*b", "[x]", `\`, "a(b|c)", "+(x)", "plain", ""} {
		if !Match(Quote(s), s, ExtGlob) {
			t.Errorf("Quote(%q) = %q does not match itself", s, Quote(s))
		}
		if Unescape(Quote(s)) != s {
			t.Errorf("Unescape(Quote(%q)) = %q", s, Unescape(Quote(s)))
		}
	}
	if Match(Quote("a*"), "ab", 0) {
		t.Errorf("Quote(%q) matches %q", "a*", "ab")
	}
	// In a bracket expression, a quoted "-" makes no range and a quoted
	// "^" does not negate, as in bash.
	for _, tt := range []struct {
		pat, s string
		want   bool
	}{
		{"[a" + Quote("-") + "f]", "-", true},
		{"[a" + Quote("-") + "f]", "b", false},
		{"[a" + Quote("-") + "f]", "f", true},
		{"[" + Quote("^") + "a]", "^", true},
		{"[" + Quote("^") + "a]", "b", false},
	} {
		if got := Match(tt.pat, tt.s, 0); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pat, tt.s, got, tt.want)
		}
	}
}
