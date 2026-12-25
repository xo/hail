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
		if got, err := re.Search(tt.s, Options{}); err != nil || !reflect.DeepEqual(got, re.Find(tt.s)) {
			t.Errorf("%q in %q = %v, %v, want %v as Find gives", tt.expr, tt.s, got, err, re.Find(tt.s))
		}
	}
}

// TestSearchLimit gives Search an expression whose work doubles with each
// character of the text, and one whose groups are long.
func TestSearchLimit(t *testing.T) {
	re, err := Compile(`(x+x+)+\1y`, Extended|UTF8)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 40)
	for _, n := range []int{0, 1, 1000, 100_000} {
		if m, err := re.Search(long, Options{MaxSteps: n}); m != nil || !errors.Is(err, ErrLimit) {
			t.Errorf("Search with %d steps = %v, %v, want ErrLimit", n, m, err)
		}
	}
	// A short text ends within the limit, with a match and without one.
	if m, err := re.Search("xxxxy", Options{}); err != nil || m == nil || m[1] != 5 {
		t.Errorf("Search = %v, %v, want a match of 5 characters", m, err)
	}
	for _, n := range []int{0, -1} {
		if m, err := re.Search("xxxxxxxx", Options{MaxSteps: n}); m != nil || err != nil {
			t.Errorf("Search with %d steps = %v, %v, want no match", n, m, err)
		}
	}
	// An expression with no back reference has no limit.
	re, err = Compile(`(x+x+)+y`, Extended|UTF8)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := re.Search(long, Options{MaxSteps: 1}); m != nil || err != nil {
		t.Errorf("Search = %v, %v, want no match", m, err)
	}
	// Each character that a back reference reads is a step.
	re, err = Compile(`(x*)\1z`, Extended)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := re.Search(strings.Repeat("x", 2000), Options{MaxSteps: 1_000_000}); m != nil || !errors.Is(err, ErrLimit) {
		t.Errorf("Search = %v, %v, want ErrLimit", m, err)
	}
}

// BenchmarkSearchLimit measures a search that takes DefaultMaxSteps.
func BenchmarkSearchLimit(b *testing.B) {
	re, err := Compile(`(x+x+)+\1y`, Extended|UTF8)
	if err != nil {
		b.Fatal(err)
	}
	s := strings.Repeat("x", 40)
	for b.Loop() {
		if _, err := re.Search(s, Options{}); !errors.Is(err, ErrLimit) {
			b.Fatal(err)
		}
	}
}
