package ptx

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of ptx and compares the answers with GNU ptx.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Ptx)
}

// TestUnescape checks the escapes that ptx reads in -F, -S and -W.
func TestUnescape(t *testing.T) {
	tests := []struct{ in, want string }{
		{`a\tb`, "a\tb"},
		{`\x41\x4142`, "A\x142"},
		{`\0101\01234`, "AS4"},
		{`\x`, `\x`},
		{`\q\\n`, `\q\\n`},
		{`ab\cd`, "ab"},
		{`a\08`, "a"},
		{`z\`, "z"},
	}
	for _, test := range tests {
		if got := unescape(test.in); got != test.want {
			t.Errorf("unescape(%q) = %q, want %q", test.in, got, test.want)
		}
	}
}

// TestTranslate checks that an expression in the syntax of Emacs becomes
// the BRE that matches the same text.
func TestTranslate(t *testing.T) {
	tests := []struct{ in, want string }{
		{`a+b?`, `a\+b\?`},
		{`a\+\{2\}`, `a+{2}`},
		{`x.y`, "x[^\n]y"},
		{`[[:alpha:]]+`, `[:alpha:[]]\+`},
		{`[^[]`, `[^[]`},
		{`[[^]`, `[[^]`},
		{`[[a-]`, `[a[-]`},
		{`[[.a.]x]`, `[[.a.]x]`},
		{`\(a\|b\)\1\w\<`, `\(a\|b\)\1\w\<`},
		{`a\`, `a`},
	}
	for _, test := range tests {
		got, err := translate(test.in)
		if err != nil || got != test.want {
			t.Errorf("translate(%q) = %q, %v, want %q", test.in, got, err, test.want)
		}
	}
	for _, in := range []string{`[`, `[^`} {
		if _, err := translate(in); err == nil {
			t.Errorf("translate(%q) gave no error", in)
		}
	}
}
