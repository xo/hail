package glob

import (
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/pattern"
)

// This file holds the cases of the compatibility chain for the expansion
// of patterns into the names of files: what bash 5.3 answers.

// TestGlobCompat checks globstar, extglob and the names that start with
// ".", on a tree of directories a/a/a, a/b and .h, and files a/f, a/a/g,
// a/.y, .x and z. The answers are those of bash 5.3 with LC_ALL=C,
// checked on 2026-11-29. A run of "**" counts as one, as in bash.
// MatchDots stands for shopt -u globskipdots.
func TestGlobCompat(t *testing.T) {
	ns := newTree(t, "a/a/a/", "a/b/", ".h/", "a/f", "a/a/g", ".x", "a/.y", "z")
	tests := []struct {
		pat  string
		cfg  Config
		want []string
	}{
		{"**", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"**/**", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"**/**/**", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"**/a", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a"}},
		{"a/**", Config{GlobStar: true}, []string{"a/", "a/a", "a/a/a", "a/a/g", "a/b", "a/f"}},
		{"a/**/**", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f"}},
		{"**/", Config{GlobStar: true}, []string{"a/", "a/a/", "a/a/a/", "a/b/"}},
		{"**/**/a", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a"}},
		{"a/**/a", Config{GlobStar: true}, []string{"a/a", "a/a/a"}},
		{"**/*", Config{GlobStar: true}, []string{"a", "a/a", "a/a/a", "a/a/g", "a/b", "a/f", "z"}},
		{"a/**/", Config{GlobStar: true}, []string{"a/", "a/a/", "a/a/a/", "a/b/"}},
		{"@(.x|z)", Config{Mode: pattern.ExtGlob}, []string{".x", "z"}},
		{"!(z)", Config{Mode: pattern.ExtGlob}, []string{"a"}},
		{"*(.)x", Config{Mode: pattern.ExtGlob}, []string{".x"}},
		{"@(.?|?)", Config{Mode: pattern.ExtGlob}, []string{".h", ".x", "a", "z"}},
		{"?(a)", Config{Mode: pattern.ExtGlob}, []string{"a"}},
		{".!(|.)", Config{Mode: pattern.ExtGlob}, []string{".h", ".x"}},
		{"@(*|.!(|.))", Config{Mode: pattern.ExtGlob}, []string{".h", ".x", "a", "z"}},
		{"!(a)!(a)", Config{Mode: pattern.ExtGlob}, []string{"z"}},
		{"!(z)", Config{Mode: pattern.ExtGlob, DotGlob: true}, []string{".h", ".x", "a"}},
		{"@(.x|z)", Config{Mode: pattern.ExtGlob, DotGlob: true}, []string{".x", "z"}},
		{"*", Config{Mode: pattern.ExtGlob, DotGlob: true}, []string{".h", ".x", "a", "z"}},
		{"@(*)", Config{Mode: pattern.ExtGlob, DotGlob: true}, []string{".h", ".x", "a", "z"}},
		{"!(z)", Config{Mode: pattern.ExtGlob, DotGlob: true, MatchDots: true}, []string{".h", ".x", "a"}},
		{".*", Config{Mode: pattern.ExtGlob, DotGlob: true, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"@(.*)", Config{Mode: pattern.ExtGlob, DotGlob: true, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"*", Config{Mode: pattern.ExtGlob, DotGlob: true, MatchDots: true}, []string{".h", ".x", "a", "z"}},
		{"!(z)", Config{Mode: pattern.ExtGlob, MatchDots: true}, []string{"a"}},
		{".*", Config{Mode: pattern.ExtGlob, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"@(.*)", Config{Mode: pattern.ExtGlob, MatchDots: true}, []string{".", "..", ".h", ".x"}},
		{"*", Config{Mode: pattern.ExtGlob, MatchDots: true}, []string{"a", "z"}},
		{".?", Config{Mode: pattern.ExtGlob, MatchDots: true}, []string{"..", ".h", ".x"}},
	}
	for _, tt := range tests {
		cfg := tt.cfg
		cfg.Namespace = ns
		cfg.Dir = root
		got := Expand(tt.pat, &cfg)
		if !slices.Equal(got, tt.want) {
			t.Errorf("Expand(%q, %+v) = %q, want %q", tt.pat, tt.cfg, got, tt.want)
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
		cfg := &Config{Namespace: ns, Dir: root, Sort: tt.sort}
		if got := strings.Join(Expand("*", cfg), " "); got != tt.want {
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
		cfg := &Config{Namespace: ns, Dir: root, Mode: pattern.ExtGlob, DotGlob: true, Ignore: tt.ignore}
		if got := Expand(tt.pat, cfg); !slices.Equal(got, tt.want) {
			t.Errorf("Expand(%q) with GLOBIGNORE %q = %q, want %q", tt.pat, tt.ignore, got, tt.want)
		}
	}
}
