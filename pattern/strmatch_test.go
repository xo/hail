package pattern

import "testing"

// strmatchTests hold patterns and texts with the answer of strmatch of
// bash 5.3 with FNM_PATHNAME, FNM_PERIOD and FNM_EXTMATCH, recorded on
// 2026-11-30 with the loadable builtin strmatch of the bash test
// glob-bracket.
var strmatchTests = []struct {
	pat, s string
	want   bool
}{
	{`ab[/]ef`, `ab[/]ef`, true},
	{`ab[/]ef`, `ab/ef`, false},
	{`ab[c/d]ef`, `ab[c/d]ef`, true},
	{`ab[c/d]ef`, `abcef`, false},
	{`ab[.-/]ef`, `ab[.-/]ef`, true},
	{`ab[.-/]ef`, `ab.ef`, false},
	{`ab[[=/=]]ef`, `ab[[=/=]]ef`, true},
	{`ab[[=/=]]ef`, `ab/ef`, false},
	{`ab[[=c=]/]ef`, `ab[=/]ef`, true},
	{`ab[[=c=]/]ef`, `abcef`, false},
	{`ab[[:alpha:]/]ef`, `ab[:/]ef`, true},
	{`ab[[:alpha:]/]ef`, `abxef`, false},
	{`ab[/[abc]]ef`, `ab[/c]ef`, true},
	{`ab[/[abc]]ef`, `abc]ef`, false},
	{`ab[c[=/=]]ef`, `ab[c[=/=]]ef`, true},
	{`ab[c[=/=]]ef`, `abc[=/=]ef`, false},
	{`ab[c[=/=]]ef`, `abcef`, false},
	{`a[b\/c]`, `a[b/c]`, true},
	{`a[b\/c]`, `ab`, false},
	{`a[b\/c]`, `ac`, false},
	{`ab[c`, `ab[c`, true},
	{`ab[c`, `abc`, false},
	{`ab[c[=d=`, `ab[c[=d=`, true},
	{`ab[c-`, `ab[c-`, true},
	{`ab[c\`, `ab[c\`, true},
	{`ab[[\`, `ab[[\`, true},
	{`ab[[\`, `ab[`, false},
	{`@([[.].])A])`, `]`, true},
	{`@([[.].])A])`, `==]A])`, false},
	{`@([[=]=])A])`, `]`, false},
	{`@([[=]=])A])`, `==]A])`, true},
	{`[[=]=]ab]`, `a`, false},
	{`[[.[=.]ab]`, `a`, true},
	{`[a[=]=]b]`, `a=]b]`, true},
	{`[a[.[=.]b]`, `b`, true},
	{`x[a[:y]`, `x[`, true},
	{`x[a[:y]`, `xy`, true},
	{`x[a[:y]`, `x[ay`, false},
	{`a\`, `a\`, true},
	{`*`, `a/b`, true},
	{`*`, `.a`, false},
	{`.*`, `.a`, true},
	{`a**`, `a/b`, false},
	{`a**`, `ab/c`, true},
	{`a*?`, `ab/c`, true},
	{`a*?`, `a/bc`, false},
	{`*?`, `/`, false},
	{`?`, `/`, false},
	{`?`, `.`, false},
	{`a?`, `a.`, true},
	{`a/?`, `a/.`, false},
	{`a/*`, `a/.b`, false},
	{`a/[.]b`, `a/.b`, false},
	{`a/.b`, `a/.b`, true},
	{`*/b`, `a/b`, true},
	{`*/b`, `a/c/b`, false},
	{`*/*`, `a/b`, true},
	{`*/*`, `a/.b`, false},
	{`a*b`, `a/b`, false},
	{`a*b`, `axb`, true},
	{`a*b*c`, `axbxc`, true},
	{`a*b*c`, `axb/xc`, false},
	{`*[b]/*/efg`, `ab/cd/efg`, true},
	{`*@(/)cd/efg`, `ab/cd/efg`, false},
	{`ab@(/)cd/efg`, `ab/cd/efg`, true},
	{`*?(x)/cd`, `ab/cd`, true},
	{`@(a*)`, `a/b`, true},
	{`@(a?)`, `a/`, false},
	{`!(x)`, `a/b`, true},
	{`!(x)`, `.a`, false},
	{`!(.a)`, `.b`, false},
	{`*(a|b)`, `abab`, true},
	{`*(a|b)`, `.a`, false},
	{`+(a|/)`, `a/a`, true},
	{`?(.)a`, `.a`, true},
	{`@(.a)`, `.a`, true},
	{`@(*)`, `.a`, false},
	{`a/@(*)`, `a/.b`, true},
	{`[!a]`, `/`, false},
	{`[!a]`, `.`, false},
	{`[[:punct:]]`, `/`, false},
	{`[[:punct:]]`, `.`, false},
	{`a[!/]b`, `a[!/]b`, true},
	{`a[[.slash.]]b`, `a/b`, false},
	{`a[[.slash.]]b`, `a[[.slash.]]b`, false},
	{`a[[.a.]-c]`, `ab`, true},
	{`a[z-a]`, `am`, false},
	{`a[x-]`, `a-`, true},
	{`A*`, `abc`, false},
	{`*(a`, `*(a`, true},
	{`@(a|b`, `@(a|b`, true},
	{`a\*`, `a*`, true},
	{`a\*`, `ab`, false},
	{`\/`, `/`, true},
	{`[\/]`, `/`, false},
	{`[\/]`, `[\/]`, false},
}

func TestStrmatch(t *testing.T) {
	for _, tt := range strmatchTests {
		p := Compile(tt.pat, ExtGlob|PathName|Period)
		if got := p.Match(tt.s); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pat, tt.s, got, tt.want)
		}
	}
}

// TestMatchPath matches the path ab/cd/efg against the patterns of
// GLOBIGNORE of the bash test glob-bracket, with the answers of bash 5.3
// in glob-bracket.right.
func TestMatchPath(t *testing.T) {
	tests := []struct {
		pat  string
		ext  bool
		want bool
	}{
		{"ab/cd/efg", false, true},
		{"ab[/]cd/efg", false, false},
		{"ab[/a]cd/efg", false, false},
		{"ab[a/]cd/efg", false, false},
		{"ab[!a]cd/efg", false, false},
		{"ab[.-0]cd/efg", false, false},
		{"*/*/efg", false, true},
		{"*[/]*/efg", false, false},
		{"*[/a]*/efg", false, false},
		{"*[a/]*/efg", false, false},
		{"*[!a]*/efg", false, false},
		{"*[.-0]*/efg", false, false},
		{"*[b]/*/efg", false, true},
		{"*[ab]/*/efg", false, true},
		{"*[ba]/*/efg", false, true},
		{"*[!a]/*/efg", false, true},
		{"*[a-c]/*/efg", false, true},
		{"ab@(/)cd/efg", true, true},
		{"*@(/)cd/efg", true, false},
		{"*/cd/efg", true, true},
	}
	for _, tt := range tests {
		var mode Mode
		if tt.ext {
			mode = ExtGlob
		}
		if got := Compile(tt.pat, mode).MatchPath("ab/cd/efg"); got != tt.want {
			t.Errorf("MatchPath(%q) = %v, want %v", tt.pat, got, tt.want)
		}
	}
}

// TestStrmatchTime matches a pattern on which a match by the steps of
// bash alone would take exponential time.
func TestStrmatchTime(t *testing.T) {
	pat := "+(a|aa)+(a|aa)+(a|aa)+(a|aa)+(a|aa)+(a|aa)x"
	s := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if Compile(pat, ExtGlob|PathName|Period).Match(s) {
		t.Errorf("Match(%q, %q) = true, want false", pat, s)
	}
}
