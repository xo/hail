package expand

import (
	"slices"
	"strings"
	"testing"
)

// TestPatternUTF8 expands patterns and splits fields in a UTF-8 locale and
// in the C locale, as bash 5.3 does with LC_ALL=C.UTF-8 and LC_ALL=C,
// checked on 2026-11-29. In the UTF-8 locale, "?" and a bracket
// expression match one character, and IFS holds characters. A pattern or
// a text that is not valid UTF-8 matches bytes, as in bash.
func TestPatternUTF8(t *testing.T) {
	vars := map[string]string{
		"x": "aéb",
		"e": "\xe2\x82\xac",
		"o": "\x82",
		"r": "+\xe2\x82\xac+",
		"y": "AéB",
	}
	tests := []struct {
		word        string
		ifs         string
		utf8, cWant []string
	}{
		{`${x#?} ${x%?} ${x/?/X} ${x//?/X}`, "", []string{"éb", "aé", "Xéb", "XXX"}, []string{"\xc3\xa9b", "a\xc3\xa9", "X\xc3\xa9b", "XXXX"}},
		{`${x^^[é]} ${x^^?}`, "", []string{"aÉb", "AÉB"}, []string{"aéb", "AéB"}},
		{`${x/#?/S} ${x/%?/E}`, "", []string{"Séb", "aéE"}, []string{"S\xc3\xa9b", "a\xc3\xa9E"}},
		{`${e##*$o}`, "", []string{"\xac"}, []string{"\xac"}},
		{`$r`, "\xac", []string{"+\xe2\x82\xac+"}, []string{"+\xe2\x82", "+"}},
		{`$y`, "é", []string{"A", "B"}, []string{"A", "", "B"}},
		{`"$x$y"`, "é", []string{"aébAéB"}, []string{"aébAéB"}},
	}
	for _, tt := range tests {
		for _, utf := range []bool{true, false} {
			v := map[string]string{}
			for k, s := range vars {
				v[k] = s
			}
			if tt.ifs != "" {
				v["IFS"] = tt.ifs
			}
			cfg := newConfig(v)
			cfg.UTF8 = utf
			want := tt.cWant
			if utf {
				want = tt.utf8
			}
			var got []string
			for _, w := range strings.Fields(tt.word) {
				fields, err := Fields(cfg, w)
				if err != nil {
					t.Errorf("UTF8 %t: Fields(%q): %v", utf, w, err)
				}
				got = append(got, fields...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("UTF8 %t: Fields of %q = %q, want %q", utf, tt.word, got, want)
			}
		}
	}
}

// TestJoinUTF8 checks that "$*" joins with the first character of IFS,
// which is a UTF-8 sequence in a UTF-8 locale and a byte in the C locale,
// as bash prints a<é>b and a<\303>b.
func TestJoinUTF8(t *testing.T) {
	for _, utf := range []bool{true, false} {
		cfg := newConfig(map[string]string{"IFS": "é"}, "a", "b")
		cfg.UTF8 = utf
		got, err := Fields(cfg, `"$*"`)
		want := []string{"a\xc3b"}
		if utf {
			want = []string{"aéb"}
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("UTF8 %t: \"$*\" = %q, %v, want %q", utf, got, err, want)
		}
	}
}

// TestSplitIgnore checks how GLOBIGNORE splits into patterns: a ":" in a
// bracket expression or in a form of extglob does not split, as in
// split_ignorespec of bash.
func TestSplitIgnore(t *testing.T) {
	tests := []struct {
		v    string
		ext  bool
		want []string
	}{
		{"a:b", false, []string{"a", "b"}},
		{"+([^[:alnum:]]):@([-.,:; _]):[![:alnum:]]", true, []string{"+([^[:alnum:]])", "@([-.,:; _])", "[![:alnum:]]"}},
		{"@(a:b)", false, []string{"@(a", "b)"}},
		{`a\:b:c`, false, []string{`a\:b`, "c"}},
		{"", false, []string{""}},
	}
	for _, tt := range tests {
		if got := splitIgnore(tt.v, tt.ext); !slices.Equal(got, tt.want) {
			t.Errorf("splitIgnore(%q, %v) = %q, want %q", tt.v, tt.ext, got, tt.want)
		}
	}
}
