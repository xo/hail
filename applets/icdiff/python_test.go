package icdiff

import (
	"strings"
	"testing"
)

// TestDecode checks the places of the errors of UTF-8, which count from
// the start of a block of 8192 bytes, as icdiff 2.0.10 gave them on
// 2026-12-12 (W133).
func TestDecode(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		data, reason string
		start, end   int
	}{
		{"a\xe2\x82\n", "invalid continuation byte", 1, 3},
		{"x\xf0\x9f\x98", "unexpected end of data", 0, 3},
		{a(10000) + "\xff\n", "invalid start byte", 1808, 1809},
		{a(8191) + "\xc3\xa9" + strings.Repeat("b", 100) + "\xff\n", "invalid start byte", 102, 103},
		{a(8190) + "\xe2\x82x\n", "invalid continuation byte", 0, 2},
		{a(20000) + "\xff\n", "invalid start byte", 3616, 3617},
		{a(8191) + "\xe2", "unexpected end of data", 0, 1},
		{"\xed\xa0\x80", "invalid continuation byte", 0, 1},
		{"\xe0\x80", "invalid continuation byte", 0, 1},
	}
	for _, tt := range tests {
		_, err := decode([]byte(tt.data))
		if err == nil || err.reason != tt.reason || err.start != tt.start || err.end != tt.end {
			t.Errorf("%q: got %+v, want %s at %d-%d", tt.data[max(len(tt.data)-8, 0):], err, tt.reason, tt.start, tt.end)
		}
	}
	if _, err := decode([]byte(a(8191) + "é\n")); err != nil {
		t.Errorf("a character across two blocks: %+v", err)
	}
}

// TestParseInt checks the numbers of the options, which icdiff reads with
// int() of Python.
func TestParseInt(t *testing.T) {
	tests := []struct {
		s    string
		want int
		ok   bool
	}{
		{"80", 80, true},
		{" 70 ", 70, true},
		{"+4", 4, true},
		{"-0", 0, true},
		{"8_0", 80, true},
		{"٨٠", 80, true},
		{"\x1c5\x1f", 5, true},
		{"8__0", 0, false},
		{"_80", 0, false},
		{"80_", 0, false},
		{"1.5", 0, false},
		{"", 0, false},
		{"-", 0, false},
	}
	for _, tt := range tests {
		n, err := parseInt(tt.s)
		if (err == nil) != tt.ok || n != tt.want {
			t.Errorf("parseInt(%q) = %d, %v, want %d", tt.s, n, err, tt.want)
		}
	}
}

// TestPattern checks the patterns of -E, which are patterns of the module
// re of Python, against lines that keep their line ends.
func TestPattern(t *testing.T) {
	tests := []struct {
		pattern, line string
		match         bool
	}{
		{"b$", "ab\n", true},
		{"b$", "ab\r\n", false},
		{"^$", "\n", true},
		{"^$", "x\n", false},
		{`\d`, "x٣\n", true},
		{`\w+\(`, "é(\n", true},
		{`\s`, "a\x1cb", true},
		{"a{,2}b", "aab", true},
		{"x{", "x{\n", true},
		{"(?i)A", "a\n", true},
		{`[\W]`, "abc", false},
		{`[^\W]`, "-é-", true},
		{`[\Wa]`, "a", true},
		{`\Z`, "x", true},
		{`(?P<n>a)b`, "ab", true},
		{`\x41`, "A", true},
		{`[]a]`, "]", true},
		{`[[:alpha:]]`, ":]", true},
		{`[[:alpha:]]`, "a", false},
	}
	for _, tt := range tests {
		re, err := compilePattern(tt.pattern)
		if err != nil {
			t.Errorf("%q: %v", tt.pattern, err)
			continue
		}
		if got := re.MatchString(tt.line); got != tt.match {
			t.Errorf("%q in %q = %v, want %v", tt.pattern, tt.line, got, tt.match)
		}
	}
	for _, p := range []string{`(a)\1`, `(?=a)`, `(?<!a)b`, `a*+`, `(?>a)`, `(?x)a b`, `a(?i)b`, `\q`, `(`, `)`, `*a`} {
		if _, err := compilePattern(p); err == nil {
			t.Errorf("%q: no error", p)
		}
	}
}

// TestLabel checks the labels of -L, which icdiff fills with str.format of
// Python, as icdiff 2.0.10 filled them on 2026-12-12.
func TestLabel(t *testing.T) {
	args := map[string]string{"path": "hx1", "basename": "hx1"}
	tests := []struct {
		format, want string
	}{
		{"{path:05}", "hx100"},
		{"{path:<05}", "hx100"},
		{"{path:x<05}", "hx1xx"},
		{"{path:s}", "hx1"},
		{"{path:.0}", ""},
		{"{path:5.1s}", "h    "},
		{"{path:^}", "hx1"},
		{"{path[0]}", "h"},
		{"{path:}", "hx1"},
		{"{path:0<5}", "hx100"},
		{"{path:000005}", "hx100"},
		{"{path!r}", "'hx1'"},
		{"{path!a:x>9}", "xxxx'hx1'"},
		{"{{x}} {path:>6}", "{x}    hx1"},
		{"{basename!s:*^9.3}", "***hx1***"},
	}
	for _, tt := range tests {
		got, err := formatLabel(tt.format, args)
		if err != nil || got != tt.want {
			t.Errorf("%q = %q, %v, want %q", tt.format, got, err, tt.want)
		}
	}
	for _, f := range []string{"{path:+}", "{path:#}", "{path:,}", "{path:d}", "{path:=5}", "{path:{basename}}", "{path[-1]}", "{path!x}", "{ path}", "{path }", "}", "{", "{path:_}", "{path:z}", "{0}", "{}"} {
		if _, err := formatLabel(f, args); err == nil {
			t.Errorf("%q: no error", f)
		}
	}
}
