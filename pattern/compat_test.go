package pattern

import (
	"slices"
	"strings"
	"testing"
)

// This file holds the cases of the compatibility chain for patterns: what
// bash 5.3 answers, checked with [[ $s == $pat ]] on 2026-11-29.

// TestBracketCompat checks the bracket expressions of the posixpat test of
// bash: collating symbols, equivalence classes and ranges, in the C
// locale.
func TestBracketCompat(t *testing.T) {
	tests := []struct {
		pat, s string
		want   bool
	}{
		{"[[.a.]]", "a", true},
		{"[[.hyphen.]-9]", "-", true},
		{"[[.a.]-[.z.]]", "p", true},
		{"[[.-.]]", "-", true},
		{"[[.space.]]", " ", true},
		{"[[.grave-accent.]]", " ", false},
		{"[[.-.]-9]", "4", true},
		{"[[.yyz.]-[.z.]]", "c", false},
		{"[[.yyz.][.a.]-z]", "c", true},
		{"[[.yyz.][.a.]-[.z.]]", "c", true},
		{"[[.a.]-[.Z.]]", "p", false},
		{"[[.a.]-[.zz.]p]", "p", true},
		{"[[.aa.]-[.z.]p]", "p", true},
		{"[[.yyz.]cde]", "c", true},
		{"[[.cb.]a-Za]*", "abc", true},
		{"[[.space.][.tab.][.newline.]]", "\t", true},
		{"[[=b=]]", "b", true},
		{"[[=B=]]", "b", false},
		{"[[=b=]", "a", false},
		// bash keeps a collating symbol with no name in an unsigned
		// char, so it matches the byte 0xff.
		{"[[.yyz.]]", "\xff", true},
		{"[[:al:]]", "x", false},
		{"[[:al:]x]", "x", true},
		{`[[:"alpha":]]`, "b", false},
		{"[[.a.]-]", "a", true},
		{"[[.a.]-]", "-", true},
		{"[[.].]]", "]", true},
		{"[[.].]x]", "x", true},
		{"[[:alpha:]123]", "1", true},
		{"[:al:]", "a", true},
		{`[[:alpha:]\]`, "a", false},
	}
	for _, tt := range tests {
		if got := Match(tt.pat, tt.s, 0); got != tt.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tt.pat, tt.s, got, tt.want)
		}
	}
}

// TestUTF8Compat checks the patterns of a UTF-8 locale, with LC_ALL set to
// en_US.UTF-8. When the pattern or the text is not valid UTF-8, bash
// matches bytes.
func TestUTF8Compat(t *testing.T) {
	tests := []struct {
		pat, s string
		mode   Mode
		want   bool
	}{
		{"?", "é", 0, true},
		{"a?", "aé", 0, true},
		{"[é]", "é", 0, true},
		{"[[:alpha:]]", "é", 0, true},
		{"[à-ê]", "é", 0, true},
		{"[!a]", "é", 0, true},
		{"??", "é", 0, false},
		{"[[:upper:]]", "É", 0, true},
		{"[[:lower:]]", "é", 0, true},
		{"[[:punct:]]", "€", 0, true},
		{"[[:graph:]]", "€", 0, true},
		{"[[:print:]]", "€", 0, true},
		{"[[=é=]]", "é", 0, true},
		{"[[.é.]]", "é", 0, true},
		{"?", "\xc3", 0, true},
		{"??", "é\xc3", 0, false},
		{"*é*", "aéb", 0, true},
		{"*\x82*", "\xe2\x82\xac", 0, true},
		{"É", "é", NoCase, true},
		{"[É]", "é", NoCase, true},
		{"[À-Ê]", "é", NoCase, true},
		{"àb", "ÀB", NoCase, true},
		{"[[:upper:]]", "é", NoCase, false},
		{"!(b)", "é", ExtGlob, true},
		{"+(é)", "éé", ExtGlob, true},
	}
	for _, tt := range tests {
		if got := Match(tt.pat, tt.s, tt.mode|UTF8); got != tt.want {
			t.Errorf("Match(%q, %q, %d) = %v, want %v", tt.pat, tt.s, tt.mode, got, tt.want)
		}
	}
}

// TestUTF8Parts checks ${x#?}, ${x%?} and ${x/?/X} of x=aéb in a UTF-8
// locale, where bash prints éb, aé and Xéb.
func TestUTF8Parts(t *testing.T) {
	const s = "aéb"
	p := Compile("?", UTF8)
	if n, _ := p.MatchPrefix(s, false); s[n:] != "éb" {
		t.Errorf("${x#?} = %q, want %q", s[n:], "éb")
	}
	if n, _ := Compile("??", UTF8).MatchPrefix(s, false); s[n:] != "b" {
		t.Errorf("${x#??} = %q, want %q", s[n:], "b")
	}
	if i, _ := p.MatchSuffix(s, false); s[:i] != "aé" {
		t.Errorf("${x%%?} = %q, want %q", s[:i], "aé")
	}
	if i, _ := Compile("?", UTF8).MatchSuffix("bé", true); i != 1 {
		t.Errorf("${x%%%%?} of bé cuts at %d, want 1", i)
	}
	if i, j, _ := Compile("é", UTF8).Find(s, 0); i != 1 || j != 3 {
		t.Errorf("Find(é) = %d, %d, want 1, 3", i, j)
	}
	if got := p.Next(s, 1); got != 3 {
		t.Errorf("Next(%q, 1) = %d, want 3", s, got)
	}
}

// TestGlobCompat checks globstar, extglob and the names that start with
// ".", on a tree of directories a/a/a, a/b and .h, and files a/f, a/a/g,
// a/.y, .x and z. The answers are those of bash 5.3 with LC_ALL=C,
// checked on 2026-11-29. A run of "**" counts as one, as in bash.
// MatchDots stands for shopt -u globskipdots.
func TestGlobCompat(t *testing.T) {
	ns := newTree(t, "a/a/a/", "a/b/", ".h/", "a/f", "a/a/g", ".x", "a/.y", "z")
	tests := []struct {
		pat  string
		cfg  GlobConfig
		want []string
	}{
		{"**", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"**/**", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"**/**/**", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"**/a", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a"}},
		{"a/**", GlobConfig{GlobStar: true}, []string{"a/", "a/a", "a/a/a", "a/a/g", "a/b", "a/f"}},
		{"a/**/**", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f"}},
		{"**/", GlobConfig{GlobStar: true}, []string{"a/", "a/a/", "a/a/a/", "a/b/"}},
		{"**/**/a", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a"}},
		{"a/**/a", GlobConfig{GlobStar: true}, []string{"a/a", "a/a/a"}},
		{"**/*", GlobConfig{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"a/**/", GlobConfig{GlobStar: true}, []string{"a/", "a/a/", "a/a/a/", "a/b/"}},
		{"@(.x|z)", GlobConfig{Mode: ExtGlob}, []string{".x", "z"}},
		{"!(z)", GlobConfig{Mode: ExtGlob}, []string{"a"}},
		{"*(.)x", GlobConfig{Mode: ExtGlob}, []string{".x"}},
		{"@(.?|?)", GlobConfig{Mode: ExtGlob}, []string{".h", ".x", "a", "z"}},
		{"?(a)", GlobConfig{Mode: ExtGlob}, []string{"a"}},
		{".!(|.)", GlobConfig{Mode: ExtGlob}, []string{".h", ".x"}},
		{"@(*|.!(|.))", GlobConfig{Mode: ExtGlob}, []string{".h", ".x", "a", "z"}},
		{"!(a)!(a)", GlobConfig{Mode: ExtGlob}, []string{"z"}},
		{"!(z)", GlobConfig{Mode: ExtGlob, DotGlob: true}, []string{".h", ".x", "a"}},
		{"@(.x|z)", GlobConfig{Mode: ExtGlob, DotGlob: true}, []string{".x", "z"}},
		{"*", GlobConfig{Mode: ExtGlob, DotGlob: true}, []string{".h", ".x", "a", "z"}},
		{"@(*)", GlobConfig{Mode: ExtGlob, DotGlob: true}, []string{".h", ".x", "a", "z"}},
		{"!(z)", GlobConfig{Mode: ExtGlob, DotGlob: true, MatchDots: true}, []string{".h", ".x", "a"}},
		{".*", GlobConfig{Mode: ExtGlob, DotGlob: true, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"@(.*)", GlobConfig{Mode: ExtGlob, DotGlob: true, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"*", GlobConfig{Mode: ExtGlob, DotGlob: true, MatchDots: true}, []string{".h", ".x", "a", "z"}},
		{"!(z)", GlobConfig{Mode: ExtGlob, MatchDots: true}, []string{"a"}},
		{".*", GlobConfig{Mode: ExtGlob, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"@(.*)", GlobConfig{Mode: ExtGlob, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"*", GlobConfig{Mode: ExtGlob, MatchDots: true}, []string{"a", "z"}},
		{".?", GlobConfig{Mode: ExtGlob, MatchDots: true}, []string{"..", ".h", ".x"}},
	}
	for _, tt := range tests {
		cfg := tt.cfg
		cfg.Namespace = ns
		cfg.Dir = root
		got := Glob(tt.pat, &cfg)
		if !slices.Equal(got, tt.want) {
			t.Errorf("Glob(%q, %+v) = %q, want %q", tt.pat, tt.cfg, got, tt.want)
		}
	}
}

// TestGlobSort checks GLOBSORT on the files 10, 9, a, 2, b, ";" and "++",
// as bash 5.3 sorts them with LC_ALL=C, checked on 2026-11-29.
func TestGlobSort(t *testing.T) {
	ns := newTree(t, "10", "9", "a", "2", "b", ";", "++")
	tests := []struct {
		sort string
		want string
	}{
		{"numeric", "2 9 10 ++ ; a b"},
		{"-numeric", "b a ; ++ 10 9 2"},
		{"-name", "b a ; 9 2 10 ++"},
		{"name", "++ 10 2 9 ; a b"},
		{"+name", "++ 10 2 9 ; a b"},
		{"-", "b a ; 9 2 10 ++"},
		{"+", "++ 10 2 9 ; a b"},
		{"nonsense", "++ 10 2 9 ; a b"},
		{"-nonsense", "++ 10 2 9 ; a b"},
		{"", "++ 10 2 9 ; a b"},
	}
	for _, tt := range tests {
		cfg := &GlobConfig{Namespace: ns, Dir: root, Sort: tt.sort}
		if got := strings.Join(Glob("*", cfg), " "); got != tt.want {
			t.Errorf("GLOBSORT=%q: %q, want %q", tt.sort, got, tt.want)
		}
	}
}

// TestGlobIgnoreCompat checks GLOBIGNORE with patterns of extglob and a
// "*" at the end, which matches a "/", as in bash 5.3.
func TestGlobIgnoreCompat(t *testing.T) {
	ns := newTree(t, "10", "9", "a", "b", ";", "++", "d/x")
	tests := []struct {
		pat    string
		ignore []string
		want   []string
	}{
		{"*", []string{"+([^[:alnum:]])", "@([-.,:; _])", "[![:alnum:]]"}, []string{"10", "9", "a", "b", "d"}},
		{"*", []string{"[[:digit:]]*", "a"}, []string{"++", ";", "b", "d"}},
		{"d/*", []string{"*"}, nil},
		{"d/*", []string{"*x"}, []string{"d/x"}},
	}
	for _, tt := range tests {
		cfg := &GlobConfig{Namespace: ns, Dir: root, Mode: ExtGlob, DotGlob: true, Ignore: tt.ignore}
		if got := Glob(tt.pat, cfg); !slices.Equal(got, tt.want) {
			t.Errorf("Glob(%q) with GLOBIGNORE %q = %q, want %q", tt.pat, tt.ignore, got, tt.want)
		}
	}
}

// TestHasMetaCompat checks the words that bash expands as patterns: a "/"
// between "[" and "]" makes the "[" plain, unless it is quoted.
func TestHasMetaCompat(t *testing.T) {
	tests := []struct {
		pat  string
		want bool
	}{
		{"[qwe/qwe]", false},
		{"[qwe/", false},
		{"[qwe/]", false},
		{`[qwe\/qwe]`, true},
		{`[qwe\/`, false},
		{`[qwe\/]`, true},
		{"[]", true},
	}
	for _, tt := range tests {
		if got := HasMeta(tt.pat, 0); got != tt.want {
			t.Errorf("HasMeta(%q) = %v, want %v", tt.pat, got, tt.want)
		}
	}
}
