package regex

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestSearch compares Search with regexec of glibc 2.44, whose answers with
// REG_NOTBOL, REG_NOTEOL and both the table holds.
func TestSearch(t *testing.T) {
	const both = Extended | UTF8
	for _, tt := range []struct {
		expr   string
		flags  Flags
		s      string
		bol    bool
		eol    bool
		expect []int
	}{
		{"^a", both, "ab", false, false, []int{0, 1}},
		{"^a", both, "ab", true, false, nil},
		{"^a|b", both, "ab", true, false, []int{1, 2}},
		{"^", both, "ab", true, false, nil},
		{"^*a", 0, "a*a", true, false, nil},
		{"b$", both, "ab", false, true, nil},
		{"b$|a", both, "ab", false, true, []int{0, 1}},
		{"^$", both, "", false, false, []int{0, 0}},
		{"^$", both, "", true, false, nil},
		{"^$", both, "", false, true, nil},
		{"a|$", both, "b", true, true, nil},
		{"\\`a", both, "ab", true, false, []int{0, 1}},
		{`b\'`, both, "ab", false, true, []int{1, 2}},
		{`\<a`, both, "ab", true, false, []int{0, 1}},
		{`^(a)\1`, both, "aaaa", true, false, nil},
		{`(a)\1$`, both, "aaa", false, true, nil},
		{`(a)\1$`, both, "aaa", true, false, []int{1, 3, 1, 2}},
		{"^é", both, "éé", true, false, nil},
		{"^a", both | ICase, "A", true, false, nil},
		{"^a", both | NewlineAnchor, "a\na", true, false, []int{2, 3}},
		{"a$", both | NewlineAnchor, "a\na", false, true, []int{0, 1}},
		{"b$", both | NewlineAnchor, "a\nb", false, true, nil},
		{"^a", Extended, "a\xff", true, false, nil},
		{"x|\xe9$", Extended, "\xe9\xe9", false, false, []int{1, 2}},
		{"x|\xe9$", Extended, "\xe9\xe9", false, true, nil},
	} {
		re, err := Compile(tt.expr, tt.flags)
		if err != nil {
			t.Fatalf("Compile(%q) = %v", tt.expr, err)
		}
		// The second search uses the expression that the first one made.
		for range 2 {
			got, err := re.Search(tt.s, Options{NotBOL: tt.bol, NotEOL: tt.eol})
			if err != nil || !reflect.DeepEqual(got, tt.expect) {
				t.Errorf("%q in %q, NotBOL %v, NotEOL %v = %v, %v, want %v", tt.expr, tt.s, tt.bol, tt.eol, got, err, tt.expect)
			}
		}
		// The options of one search do not stay for the next one.
		if got, err := re.Search(tt.s, Options{}); err != nil || !reflect.DeepEqual(got, known(re.Find(tt.s))) {
			t.Errorf("%q in %q = %v, %v, want %v as Find gives", tt.expr, tt.s, got, err, known(re.Find(tt.s)))
		}
	}
}

// slowExpr matches nothing in slowText, and a search takes about ten million
// steps to know that.
const slowExpr = `^(.*)(.*)(.*)(.*)\4\3\2\1$`

// slowText returns the text for slowExpr.
func slowText() string {
	return strings.Repeat("a", 100) + "b"
}

// TestSearchLimit checks that a search that stops at its limit gives an error,
// and never the answer that there is no match.
func TestSearchLimit(t *testing.T) {
	re, err := Compile(slowExpr, Extended|UTF8)
	if err != nil {
		t.Fatal(err)
	}
	s := slowText()
	for _, n := range []int{1, 1000, 100_000, 1_000_000} {
		if m, err := re.Search(s, Options{MaxSteps: n}); m != nil || !errors.Is(err, ErrLimit) {
			t.Errorf("Search with %d steps = %v, %v, want ErrLimit", n, m, err)
		}
	}
	for _, n := range []int{0, -1} {
		if m, err := re.Search(s, Options{MaxSteps: n}); m != nil || err != nil {
			t.Errorf("Search with %d steps = %v, %v, want no match", n, m, err)
		}
	}
	// A short text ends within the limit, with a match and without one.
	if m, err := re.Search("abba", Options{MaxSteps: 1000}); err != nil || m == nil || m[1] != 4 {
		t.Errorf("Search = %v, %v, want a match of 4 characters", m, err)
	}
	// An expression with no back reference has no limit.
	re, err = Compile(`\<(x+x+)+y`, Extended|UTF8)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := re.Search(strings.Repeat("x", 40)+"zy", Options{MaxSteps: 1}); m != nil || err != nil {
		t.Errorf("Search = %v, %v, want no match", m, err)
	}
}

// TestLimit checks that every search gives the error of the limit, which Limit
// and SetDefaultLimit change.
func TestLimit(t *testing.T) {
	re, err := Compile(slowExpr, Extended)
	if err != nil {
		t.Fatal(err)
	}
	s := slowText()
	in := re.Prepare(s)
	searches := map[string]func() (bool, error){
		"Match":      func() (bool, error) { return re.Match(s) },
		"MatchBytes": func() (bool, error) { return re.MatchBytes([]byte(s)) },
		"Find": func() (bool, error) {
			m, err := re.Find(s)
			return m != nil, err
		},
		"FindAll": func() (bool, error) {
			m, err := re.FindAll(s, -1)
			return m != nil, err
		},
		"FindIn": func() (bool, error) {
			m, err := re.FindIn(in, 0, len(s))
			return m != nil, err
		},
		"MatchAt": func() (bool, error) {
			m, err := re.MatchAt(in, 0, len(s))
			return m != nil, err
		},
		"Search": func() (bool, error) {
			m, err := re.Search(s, Options{})
			return m != nil, err
		},
	}
	check := func(what string, limit error) {
		t.Helper()
		for name, search := range searches {
			if m, err := search(); m || !errors.Is(err, limit) {
				t.Errorf("%s: %s = %v, %v, want the error %v", what, name, m, err, limit)
			}
		}
	}
	check("the default limit", nil)
	re.Limit(100_000)
	check("Limit", ErrLimit)
	re.Limit(0)
	check("no Limit", nil)
	if old := SetDefaultLimit(100_000); old != 0 {
		t.Errorf("SetDefaultLimit = %d, want 0", old)
	}
	check("SetDefaultLimit", ErrLimit)
	if old := SetDefaultLimit(0); old != 100_000 {
		t.Errorf("SetDefaultLimit = %d, want 100000", old)
	}
	check("the default limit again", nil)
}

// TestSteps checks the steps of searches that took minutes or ended with a
// wrong answer before W253. The steps are the same on every computer.
func TestSteps(t *testing.T) {
	xs := func(n int) string { return strings.Repeat("x", n) }
	for _, tt := range []struct {
		expr, s string
		most    int
		want    []int
	}{
		{`(x+x+)+\1y`, xs(40), 10_000, nil},
		{`(x+x+)+\1y`, xs(40) + "zy", 10_000, nil},
		{`(x+x+)+\1y`, xs(1000) + "zy", 100_000, nil},
		{`(x+x+)+\1y`, xs(100_000) + "zy", 10_000_000, nil},
		{`(x+x+)+\1y`, xs(1000) + "y", 100_000, []int{0, 1001, 996, 998}},
		{`(a*)*\1`, strings.Repeat("a", 100_000), 50_000, []int{0, 100_000, 99_998, 99_999}},
		{`(.*)\1`, xs(100_000), 100_000, []int{0, 100_000, 0, 50_000}},
		{`(x+)x*\1z?q`, xs(1000) + "zzq", 500_000, nil},
		{`((x|x)*)*(y|\1)*z\1$`, xs(500) + "zx", 1_000_000, []int{0, 502, 499, 500, 499, 500, -1, -1}},
		{`((ab|a|b)*)\1c`, strings.Repeat("ab", 2000) + "zc", 1_000_000, []int{4001, 4002, 4001, 4001, -1, -1}},
		{slowExpr, slowText(), 20_000_000, nil},
	} {
		re, err := Compile(tt.expr, Extended)
		if err != nil {
			t.Fatal(err)
		}
		got, err := re.Search(tt.s, Options{MaxSteps: tt.most})
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q in a text of %d = %v, %v, want %v", tt.expr, len(tt.s), got, err, tt.want)
		}
	}
}

// TestStackLimit checks that a match that needs more of the stack than a
// search gets ends with the error of the limit, and not without memory.
func TestStackLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("takes 200 MB of memory")
	}
	re, err := Compile(`((a)(b))*\1`, Extended)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := re.Search(strings.Repeat("ab", 3_000_000), Options{}); m != nil || !errors.Is(err, ErrLimit) {
		t.Errorf("Search = %v, %v, want ErrLimit", m, err)
	}
}

// BenchmarkSearch measures searches with a back reference.
func BenchmarkSearch(b *testing.B) {
	line := "the quick brown fox jumps over the lazy dog"
	for _, bb := range []struct{ name, expr, s string }{
		{"lacks", `(x+x+)+\1y`, strings.Repeat("x", 40)},
		{"filter", `(x+x+)+\1y`, strings.Repeat("x", 1000) + "zy"},
		{"line", `(the).*\1`, line},
		{"words", `([a-z]+) \1`, line},
		{"square", `(.{3,})\1b`, strings.Repeat(line, 100)},
		{"slow", slowExpr, slowText()},
		{"start", `\<lazy`, line},
	} {
		re, err := Compile(bb.expr, Extended|UTF8)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(bb.name, func(b *testing.B) {
			for b.Loop() {
				if _, err := re.Match(bb.s); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
