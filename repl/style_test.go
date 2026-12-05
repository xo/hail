package repl

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/xo/transit/styles"
)

// TestEntrySpec checks the spec of the rline style of an entry of a style
// of transit.
func TestEntrySpec(t *testing.T) {
	tests := []struct {
		entry, want string
	}{
		{"", ""},
		{"#c678dd", "color=#c678dd"},
		{"bold #61afef", "bold color=#61afef"},
		{"bold italic underline #fff bg:#282c34", "bold italic underline color=#ffffff bgcolor=#282c34"},
		{"#ansired", "ansi-color=9"},
		{"#ansidarkred bg:#ansiblack", "ansi-color=1 ansi-bgcolor=0"},
		{"#ansi208 bg:#ansi236", "ansi-color=208 ansi-bgcolor=236"},
	}
	for _, test := range tests {
		e, err := styles.ParseEntry(test.entry)
		if err != nil {
			t.Fatal(err)
		}
		if got := entrySpec(e); got != test.want {
			t.Errorf("entrySpec(%q) = %q, want %q", test.entry, got, test.want)
		}
	}
}

// specs records the styles that defineStyles defines.
type specs map[string]string

func (s specs) DefineStyle(name, spec string) {
	s[name] = spec
}

// TestDefineStyles checks the rline style of each capture name of the bash
// highlight query, in the default style and with overrides.
func TestDefineStyles(t *testing.T) {
	h, err := newHighlighter()
	if err != nil {
		t.Fatal(err)
	}
	onedark := map[string]string{
		"hail-comment":  "italic color=#5c6370",
		"hail-constant": "color=#56b6c2",
		"hail-embedded": "color=#abb2bf",
		"hail-function": "color=#61afef",
		"hail-keyword":  "color=#c678dd",
		"hail-number":   "color=#d19a66",
		"hail-operator": "color=#c678dd",
		"hail-property": "color=#abb2bf",
		"hail-string":   "color=#98c379",
	}
	got := specs{}
	h.defineStyles(got, nil, nil)
	if !maps.Equal(got, specs(onedark)) {
		t.Errorf("the default style:\n got %v\nwant %v", got, onedark)
	}

	dracula, ok := BundledStyle("dracula")
	if !ok {
		t.Fatal("no style dracula")
	}
	got = specs{}
	h.defineStyles(got, dracula, map[string]string{
		// A style of rline, a style of transit, and no color.
		"keyword": "bold ansi-fuchsia",
		"string":  "underline #ff0000",
		"comment": "",
	})
	want := map[string]string{
		"hail-keyword":  "bold ansi-fuchsia",
		"hail-string":   "underline color=#ff0000",
		"hail-function": entrySpec(dracula.Lookup("function")),
	}
	for name, spec := range want {
		if got[name] != spec {
			t.Errorf("dracula with overrides: %s = %q, want %q", name, got[name], spec)
		}
	}
	if spec, ok := got["hail-comment"]; ok {
		t.Errorf("an empty override: comment has the style %q, want none", spec)
	}
	if got["hail-function"] == onedark["hail-function"] {
		t.Errorf("dracula gives function the color of onedark: %q", got["hail-function"])
	}
}

// TestCaptureSpecPrefix checks that an override of a name applies to the
// capture names that it starts, and that the override of a longer name
// wins.
func TestCaptureSpecPrefix(t *testing.T) {
	style := defaultStyle()
	overrides := map[string]string{"keyword": "bold", "keyword.conditional": "italic"}
	for capture, want := range map[string]string{
		"keyword":             "bold",
		"keyword.repeat":      "bold",
		"keyword.conditional": "italic",
		"keywords":            entrySpec(style.Lookup("keywords")),
	} {
		if got := captureSpec(style, capture, overrides); got != want {
			t.Errorf("captureSpec(%q) = %q, want %q", capture, got, want)
		}
	}
}

// TestLoadStyle loads a bundled style by name and a style file by path,
// and reports a name that no style has and a file that is not a style.
func TestLoadStyle(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "mine.json")
	if err := os.WriteFile(good, []byte(`{"name": "mine", "default": "#d0d0d0 bg:#1c1c1c", "captures": {"keyword": "bold #ansiblue"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"name": "bad", "captures": {"keyword": "blue"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(path string) ([]byte, error) { return os.ReadFile(path) }

	s, err := LoadStyle("monokai", read)
	if err != nil || s.Name != "monokai" {
		t.Errorf("LoadStyle(monokai) = %v, %v", s, err)
	}
	s, err = LoadStyle(good, read)
	if err != nil {
		t.Fatalf("LoadStyle(%s): %v", good, err)
	}
	if got := entrySpec(s.Lookup("keyword")); s.Name != "mine" || got != "bold ansi-color=12" {
		t.Errorf("LoadStyle(%s): the style %q gives keyword %q", good, s.Name, got)
	}
	if _, err := LoadStyle("nope", read); !errors.Is(err, ErrNoStyle) || !strings.Contains(err.Error(), "--list-styles") {
		t.Errorf("LoadStyle(nope): %v, want ErrNoStyle and the option that lists the styles", err)
	}
	if _, err := LoadStyle(bad, read); !errors.Is(err, styles.ErrSyntax) {
		t.Errorf("LoadStyle(%s): %v, want styles.ErrSyntax", bad, err)
	}
	if _, err := LoadStyle(filepath.Join(dir, "missing.json"), read); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("LoadStyle of a file that does not exist: %v, want os.ErrNotExist", err)
	}
	for value, want := range map[string]bool{
		"onedark": false, "solarized-dark256": false, "./mine": true, "mine.json": true, "a/b": true, `a\b`: true,
	} {
		if got := IsStylePath(value); got != want {
			t.Errorf("IsStylePath(%q) = %v, want %v", value, got, want)
		}
	}
}

// escapes finds the escape sequences of a terminal.
var escapes = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// preview returns what Preview writes for the style in the environment
// env, with the colors on.
func preview(t *testing.T, style string, env ...string) string {
	t.Helper()
	// rline reads the color depth and NO_COLOR from the environment.
	for _, name := range []string{"COLORTERM", "WT_SESSION", "ITERM_SESSION_ID", "VSCODE_PID", "NO_COLOR"} {
		t.Setenv(name, "")
	}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	s, ok := BundledStyle(style)
	if !ok {
		t.Fatalf("no style %s", style)
	}
	var b bytes.Buffer
	if err := Preview(&b, s, nil, true); err != nil {
		t.Fatal(err)
	}
	out := strings.ReplaceAll(b.String(), "\r", "")
	if plain := escapes.ReplaceAllString(out, ""); plain != s.Name+": "+s.Source+"\n"+sample {
		t.Errorf("the preview without its colors:\n%s\nwant the name, the source and the sample", plain)
	}
	return out
}

// TestPreviewDepth checks that the preview draws a color of the style in
// the colors that the terminal has, from $COLORTERM and $TERM, and none
// with NO_COLOR or TERM=dumb.
func TestPreviewDepth(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		// keyword is the escape before "for", which onedark draws in
		// #c678dd.
		keyword string
	}{
		{"truecolor", []string{"COLORTERM=truecolor", "TERM=xterm-256color"}, "\x1b[38;2;198;120;221m"},
		{"256", []string{"TERM=xterm-256color"}, "\x1b[38;5;176m"},
		{"16", []string{"TERM=xterm"}, "\x1b[95m"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out := preview(t, "onedark", test.env...)
			if !strings.Contains(out, test.keyword+"for") {
				t.Errorf("the keyword for does not follow %q: %q", test.keyword, out)
			}
		})
	}
	t.Run("NO_COLOR", func(t *testing.T) {
		if out := preview(t, "onedark", "NO_COLOR=1", "TERM=xterm-256color"); escapes.MatchString(out) {
			t.Errorf("the preview has escapes: %q", out)
		}
	})
	t.Run("dumb", func(t *testing.T) {
		if out := preview(t, "onedark", "TERM=dumb"); colors.MatchString(out) {
			t.Errorf("the preview has colors: %q", out)
		}
	})
}

// colors finds the escape sequences that set a color.
var colors = regexp.MustCompile(`\x1b\[([0-9;]*;)?(3[0-9]|4[0-9]|9[0-7]|10[0-7])(;[0-9;]*)?m`)

// TestPreviewNoColor checks that the preview has no escape with the colors
// off.
func TestPreviewNoColor(t *testing.T) {
	var b bytes.Buffer
	if err := Preview(&b, defaultStyle(), nil, false); err != nil {
		t.Fatal(err)
	}
	if escapes.MatchString(b.String()) {
		t.Errorf("the preview without colors has escapes: %q", b.String())
	}
}

// TestSpans checks the parts of a line that the query colors.
func TestSpans(t *testing.T) {
	h, err := newHighlighter()
	if err != nil {
		t.Fatal(err)
	}
	h.defineStyles(specs{}, nil, nil)
	src := `if true; then echo "s" > f; fi # c`
	var got []string
	for _, s := range h.spans([]byte(src)) {
		got = append(got, s.style+":"+src[s.start:s.end])
	}
	want := []string{"hail-keyword:if", "hail-function:true", "hail-keyword:then", "hail-function:echo",
		`hail-string:"s"`, "hail-operator:>", "hail-keyword:fi", "hail-comment:# c"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("spans:\n got %q\nwant %q", got, want)
	}
}
