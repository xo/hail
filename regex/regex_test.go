package regex

import (
	"math/rand"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// known returns v. A test that uses it never passes the limit of steps.
func known[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// TestMatch checks matches against what glibc gives.
func TestMatch(t *testing.T) {
	for _, tt := range []struct {
		expr  string
		flags Flags
		text  string
		want  []int
	}{
		{"abc", 0, "xabcx", []int{1, 4}},
		{`a\(b*\)c`, 0, "abbbc", []int{0, 5, 1, 4}},
		{`\(a*\)\1`, 0, "aaaa", []int{0, 4, 0, 2}},
		{`\(a\)\1`, 0, "xaab", []int{1, 3, 1, 2}},
		{`(a|ab)(c|bcd)`, Extended, "abcd", []int{0, 4, 0, 1, 1, 4}},
		{`x*`, 0, "aaa", []int{0, 0}},
		{`a|ab|abc`, Extended, "abcd", []int{0, 3}},
		{`*a`, 0, "x*a", []int{1, 3}},
		{`a\{2,3\}`, 0, "aaaa", []int{0, 3}},
		{`a{2}`, Extended, "aaa", []int{0, 2}},
		{`a{`, Extended | GrepSyntax, "a{", []int{0, 2}},
		{`a{,2}b`, Extended, "aab", []int{0, 3}},
		{`[[:digit:]]+`, Extended, "ab123c", []int{2, 5}},
		{`[^a-c]`, 0, "abcd", []int{3, 4}},
		{`\<b`, 0, "ab b", []int{3, 4}},
		{`b\>`, 0, "b ab", []int{0, 1}},
		{`ab`, ICase, "xAB", []int{1, 3}},
		{`\(A\)\1`, ICase, "aA", []int{0, 2, 0, 1}},
		{`a`, Word, "ba a", []int{3, 4}},
		{`a.*`, Word, "ab c", []int{0, 4}},
		{`foo`, Line, "foo", []int{0, 3}},
		{`foo`, Line, "foox", nil},
		{`.`, 0, "\xc3\xa9", []int{0, 1}},
		{`.`, UTF8, "\xc3\xa9", []int{0, 2}},
		{`^.$`, UTF8, "\xc3\xa9", []int{0, 2}},
		{`[[:alpha:]]`, 0, "\xc3\xa9a", []int{2, 3}},
		{`[[:alpha:]]`, UTF8, "\xc3\xa9a", []int{0, 2}},
		{`\(.\)\1`, UTF8, "x\xc3\xa9\xc3\xa9", []int{1, 5, 1, 3}},
		{`()`, Extended, "a", []int{0, 0, 0, 0}},
		{`a|`, Extended, "b", []int{0, 0}},
		{`a**`, Extended, "aa", []int{0, 2}},
		{`\(a*\)*\1`, 0, "aa", []int{0, 2, 0, 1}},
		{`\(a*\)*`, 0, "aa", []int{0, 2, 0, 2}},
		{`\(a\|b\)*`, 0, "abab", []int{0, 4, 3, 4}},
		{`\(a*\)*`, 0, "abab", []int{0, 1, 0, 1}},
		{`b`, Anchored, "ab", nil},
		{`a\|b`, Anchored, "ba", []int{0, 1}},
		{`\(b\)\1`, Anchored, "abb", nil},
		{`\{1\}`, ExprSyntax, "x{1}", []int{1, 4}},
		{`\{1\}\{2\}`, ExprSyntax, "{1}}", []int{0, 4}},
		{`^\{1\}`, GrepSyntax, "{1}", []int{0, 3}},
		{`a[b-a]`, ExprSyntax, "ab", nil},
		{`a[b-ac]`, ExprSyntax, "ac", []int{0, 2}},
		{`x.y`, UTF8, "x\xffy", nil},
		{`x[^a]y`, UTF8, "x\xffy", nil},
		{"x\xffy", UTF8, "x\xffy", []int{0, 3}},
		{`x\(.\)\1`, UTF8, "x\xff\xff", nil},
		{`^b`, 0, "a\nb", nil},
		{`^b`, NewlineAnchor, "a\nb", []int{2, 3}},
		{`a$`, 0, "a\nb", nil},
		{`a$`, NewlineAnchor, "a\nb", []int{0, 1}},
		{`^$`, NewlineAnchor, "a\n\nb", []int{2, 2}},
		{`a.b`, NewlineAnchor, "a\nb", []int{0, 3}},
		{`^\(b\)\1$`, NewlineAnchor, "a\nbb\nc", []int{2, 4, 2, 3}},
		{`^\(b\)\1$`, 0, "a\nbb\nc", nil},
		{`x^`, NewlineAnchor, "x^", []int{0, 2}},
		{`^a`, Extended | NewlineAnchor | UTF8, "\xc3\xa9\na", []int{3, 4}},
		{"\\`a", NewlineAnchor, "b\na", nil},
		{`a\'`, NewlineAnchor, "a\nb", nil},
	} {
		re, err := Compile(tt.expr, tt.flags)
		if err != nil {
			t.Errorf("%q: %v", tt.expr, err)
			continue
		}
		got := known(re.Find(tt.text))
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q %b on %q: %v, want %v", tt.expr, tt.flags, tt.text, got, tt.want)
		}
	}
}

// TestErrors checks the messages of glibc.
func TestErrors(t *testing.T) {
	for expr, want := range map[string]string{
		`\(a`:        `Unmatched ( or \(`,
		`a\)`:        `Unmatched ) or \)`,
		`a\{1`:       `Unmatched \{`,
		`a\{x\}`:     `Invalid content of \{\}`,
		`a\{2,1\}`:   `Invalid content of \{\}`,
		`[`:          "Invalid regular expression",
		`[^`:         "Invalid regular expression",
		`[a`:         "Unmatched [, [^, [:, [., or [=",
		`[[:alpha:`:  "Unmatched [, [^, [:, [., or [=",
		`[[:foo:]]`:  "Invalid character class name",
		`[b-a]`:      "Invalid range end",
		`a\`:         "Trailing backslash",
		`\(a\)\2`:    "Invalid back reference",
		`\(a\1\)`:    "Invalid back reference",
		`a\{99999\}`: "Regular expression too big",
		`\{1\}`:      "Invalid preceding regular expression",
		`[[.ab.]]`:   "Invalid collation character",
	} {
		_, err := Compile(expr, 0)
		if err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %q", expr, err, want)
		}
	}
	for expr, want := range map[string]string{
		`(`:      `Unmatched ( or \(`,
		`a{2,1}`: `Invalid content of \{\}`,
		`*a`:     "Invalid preceding regular expression",
		`^*a`:    "Invalid preceding regular expression",
		`a{`:     `Unmatched \{`,
		`a{1,2`:  `Unmatched \{`,
		`{x`:     "Invalid preceding regular expression",
	} {
		_, err := Compile(expr, Extended)
		if err == nil || err.Error() != want {
			t.Errorf("ERE %q: %v, want %q", expr, err, want)
		}
	}
	// Without the tables of a locale, glibc takes one byte in [. .] and
	// [= =], as in C.UTF-8.
	for _, expr := range []string{"[[.\u00fc.]]", "[[=\u00fc=]]", "[a-[.\u00fc.]]"} {
		if _, err := Compile(expr, UTF8); err == nil || err.Error() != "Invalid collation character" {
			t.Errorf("UTF-8 %q: %v, want Invalid collation character", expr, err)
		}
	}
	if _, err := Compile("[:space:]", GrepSyntax); err == nil {
		t.Error("[:space:] compiles under GrepSyntax")
	}
}

// TestFindAll checks the matches one after another.
func TestFindAll(t *testing.T) {
	re, err := Compile("a", Word)
	if err != nil {
		t.Fatal(err)
	}
	if got := known(re.FindAll("a a ba a", -1)); len(got) != 3 {
		t.Errorf("Word: %v", got)
	}
	re, _ = Compile("^a", 0)
	if got := known(re.FindAll("aaa", -1)); len(got) != 1 {
		t.Errorf("^a: %v", got)
	}
	re, _ = Compile(`x*`, 0)
	if got := known(re.FindAll("axb", -1)); len(got) != 3 {
		t.Errorf("x*: %v", got)
	}
}

// TestWarnings checks the warnings of GNU grep.
func TestWarnings(t *testing.T) {
	re, _ := Compile(`a\x`, 0)
	if w := re.Warnings(); len(w) != 1 || w[0] != `stray \ before x` {
		t.Errorf("%v", w)
	}
	re, _ = Compile(`\{1\}`, GrepSyntax)
	if w := re.Warnings(); len(w) != 1 || w[0] != `stray \ before {` {
		t.Errorf("%v", w)
	}
	re, _ = Compile(`*a`, Extended|GrepSyntax)
	if w := re.Warnings(); len(w) != 1 || w[0] != `* at start of expression` {
		t.Errorf("%v", w)
	}
}

// TestCompileAll checks a list of expressions, as grep -e gives them.
func TestCompileAll(t *testing.T) {
	re, err := CompileAll([]string{`\(a\)\1`, `\(b\)\1`}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := known(re.Find("xbb")), []int{1, 3, -1, -1, 1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("back reference of the second expression: %v, want %v", got, want)
	}
	re, _ = CompileAll([]string{"on", "ne"}, 0)
	if got, want := known(re.FindAll("one", -1)), [][]int{{0, 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("two expressions: %v, want %v", got, want)
	}
	re, _ = CompileAll(nil, 0)
	if known(re.Match("")) || known(re.Match("a")) {
		t.Error("no expression matches")
	}
	re, _ = CompileAll([]string{"a.b", `\(`}, Fixed|ICase)
	if !known(re.Match("XA.B")) || known(re.Match("axb")) || !known(re.Match(`x\(`)) || known(re.Match("(")) {
		t.Error("fixed strings")
	}
}

// TestNewlineAnchor checks that the package regexp and the backtracking
// matcher agree on ^ and $ at a newline.
func TestNewlineAnchor(t *testing.T) {
	exprs := []string{`^a`, `a$`, `^$`, `^a*$`, `b$|^a`, `^`, `$`, `a(^|b)`, `(a|$)b*`, `^.`, `.$`}
	rng := rand.New(rand.NewSource(1))
	chars := []string{"a", "b", "\n"}
	for _, e := range exprs {
		for _, flags := range []Flags{Extended | NewlineAnchor, Extended | NewlineAnchor | UTF8} {
			fast, err := Compile(e, flags)
			if err != nil {
				t.Fatalf("%q: %v", e, err)
			}
			// A back reference sends the expression to the backtracking
			// matcher.
			slow, err := Compile("("+e+")()\\"+strconv.Itoa(fast.NumSubexp()+2), flags)
			if err != nil {
				t.Fatalf("%q: %v", e, err)
			}
			if fast.re == nil || slow.re != nil {
				t.Fatalf("%q: the matchers are not the ones under test", e)
			}
			for range 200 {
				var b strings.Builder
				for n := rng.Intn(8); n > 0; n-- {
					b.WriteString(chars[rng.Intn(len(chars))])
				}
				s := b.String()
				got, want := known(slow.FindAll(s, -1)), known(fast.FindAll(s, -1))
				if len(got) != len(want) {
					t.Errorf("%q on %q: backtracking %v, regexp %v", e, s, got, want)
					continue
				}
				for i := range got {
					if got[i][0] != want[i][0] || got[i][1] != want[i][1] {
						t.Errorf("%q on %q: backtracking %v, regexp %v", e, s, got, want)
						break
					}
				}
			}
		}
	}
}

// TestNotNewline checks that a . and a bracket that starts with ^ do not
// match a newline under the flag NotNewline, in both matchers, and that
// they match it without the flag.
func TestNotNewline(t *testing.T) {
	tests := []struct {
		expr, s string
		want    bool
	}{
		{`a.b`, "a\nb", false},
		{`a.b`, "axb", true},
		{`a[^x]b`, "a\nb", false},
		{`a[^x]b`, "ayb", true},
		{`a[^x]b`, "axb", false},
		{`a[[:space:]]b`, "a\nb", true},
		{`a\sb`, "a\nb", true},
		{`a.*b`, "a\nb", false},
		{`^.$`, "\n", false},
	}
	for _, test := range tests {
		for _, flags := range []Flags{NotNewline, NotNewline | UTF8, NotNewline | NewlineAnchor, 0} {
			want := test.want || flags == 0 && strings.Contains(test.s, "\n")
			fast, err := Compile(test.expr, flags)
			if err != nil {
				t.Fatalf("%q: %v", test.expr, err)
			}
			// A back reference sends the expression to the backtracking
			// matcher.
			slow, err := Compile(`\(`+test.expr+`\)\(\)\`+strconv.Itoa(fast.NumSubexp()+2), flags)
			if err != nil {
				t.Fatalf("%q: %v", test.expr, err)
			}
			for _, re := range []*Regexp{fast, slow} {
				if got := known(re.Match(test.s)); got != want {
					t.Errorf("%q with the flags %#x on %q: got %v, want %v", test.expr, flags, test.s, got, want)
				}
			}
		}
	}
}

// TestSedSyntax checks the flags that GNU sed gives to glibc in its modes:
// ParenError, ParenOrdinary, NoGNUOps and LimitedOps. An empty want is an
// error.
func TestSedSyntax(t *testing.T) {
	tests := []struct {
		expr  string
		flags Flags
		s     string
		want  string
	}{
		{`a)`, Extended, "a)", "a)"},
		{`a)`, Extended | ParenError, "a)", ""},
		{`(a))`, Extended | ParenError, "a)", ""},
		{`(a)`, Extended | ParenError, "a", "a"},
		{`a\)`, 0, "a)", ""},
		{`a\)`, ParenOrdinary, "a)", "a)"},
		{`\(a\)\)`, ParenOrdinary, "a)", "a)"},
		{`\<a`, 0, "ba a", "a"},
		{`\<a`, NoGNUOps, "a <a", "<a"},
		{`\ba\B`, NoGNUOps, "xbaB", "baB"},
		{`\w\W\s\S`, NoGNUOps, "wWsS", "wWsS"},
		{"\\`\\'", NoGNUOps, "`'", "`'"},
		{`\<a`, Extended | NoGNUOps, "<a", "<a"},
		{`a\+`, 0, "aa", "aa"},
		{`a\+`, LimitedOps, "aa+", "a+"},
		{`a\?b`, LimitedOps, "a?b", "a?b"},
		{`a\|b`, LimitedOps, "b a|b", "a|b"},
		{`a$\|b`, LimitedOps, "a$|b", "a$|b"},
		{`a+|b?`, Extended | LimitedOps, "aa", "aa"},
		{`x**`, 0, "xx", "xx"},
		{`x**`, InvalidDup, "xx", ""},
		{`x*\{1\}`, InvalidDup, "xx", ""},
		{`x\{1\}*`, InvalidDup, "xx", ""},
		{`\(x*\)*`, InvalidDup, "xx", "xx"},
		{`x**`, Extended | InvalidDup, "xx", "xx"},
	}
	for _, test := range tests {
		re, err := Compile(test.expr, test.flags)
		if test.want == "" {
			if err == nil {
				t.Errorf("%q with the flags %#x: no error", test.expr, test.flags)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q with the flags %#x: %v", test.expr, test.flags, err)
			continue
		}
		loc := known(re.Find(test.s))
		if loc == nil || test.s[loc[0]:loc[1]] != test.want {
			t.Errorf("%q with the flags %#x on %q: got %v, want %q", test.expr, test.flags, test.s, loc, test.want)
		}
	}
}

// TestMatchLiteral checks that Match and MatchBytes, which find an
// expression of ASCII characters without a matcher, agree with Find. The
// texts hold letters in both cases, a character of two bytes, the Kelvin
// sign, which matches k with the flag ICase in UTF-8, and a byte that is
// not UTF-8.
func TestMatchLiteral(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	parts := []string{"a", "A", "b", "B", "k", "K", "é", "K", "\xff", " "}
	exprs := []string{"", "a", "ab", "AB", "aB", "k", "Ka", "a b", "abab"}
	for _, expr := range exprs {
		for _, flags := range []Flags{0, ICase, UTF8, ICase | UTF8, Fixed, Fixed | ICase | UTF8, Extended | ICase} {
			re, err := Compile(expr, flags)
			if err != nil {
				t.Fatal(err)
			}
			if !re.isLit {
				t.Errorf("%q with flags %d: not read as a literal", expr, flags)
			}
			for range 300 {
				var b strings.Builder
				for n := rng.Intn(12); n > 0; n-- {
					b.WriteString(parts[rng.Intn(len(parts))])
				}
				s := b.String()
				want := known(re.Find(s)) != nil
				if got := known(re.Match(s)); got != want {
					t.Errorf("%q with flags %d in %q: Match gives %v, Find %v", expr, flags, s, got, want)
				}
				if got := known(re.MatchBytes([]byte(s))); got != want {
					t.Errorf("%q with flags %d in %q: MatchBytes gives %v, Find %v", expr, flags, s, got, want)
				}
			}
		}
	}
}
