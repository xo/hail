package syntax

import (
	"slices"
	"testing"
)

// TestTokenizeBytes tokenizes text that is not UTF-8. bash takes any byte
// in a word, and in a locale of Big5 it takes the trail byte of a
// character as part of the character, even a "\" or a "|".
func TestTokenizeBytes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		input string
		big5  bool
		want  []string
	}{
		{"echo \xa3x\n", false, []string{"echo", "\xa3x", "\n"}},
		{"a\xff\xfeb c\n", false, []string{"a\xff\xfeb", "c", "\n"}},
		{"\xe4\xa1x y\n", false, []string{"\xe4\xa1x", "y", "\n"}},
		// The trail byte of the Greek alpha, 0xa3 0x5c, is "\", which
		// escapes the blank when the text is not Big5.
		{"[[ \xa3\\ = \xa3\\ ]]\n", false, []string{"[[", "\xa3\\ =", "\xa3\\ ]]", "\n"}},
		{"[[ \xa3\\ = \xa3\\ ]]\n", true, []string{"[[", "\xa3\\", "=", "\xa3\\", "]]", "\n"}},
		{"echo \xa3\\|x\n", true, []string{"echo", "\xa3\\", "|", "x", "\n"}},
		{"echo \xa3\x7c x\n", true, []string{"echo", "\xa3\x7c", "x", "\n"}},
		// A lead byte with no valid trail byte is a byte of its own.
		{"echo \xa3\x30|x\n", true, []string{"echo", "\xa3\x30", "|", "x", "\n"}},
		{"echo \xe4\xb8\xad\n", true, []string{"echo", "\xe4\xb8\xad", "\n"}},
	} {
		tokens, err := TokenizeStrWithOptions(tt.input, TokenizerOptions{Big5: tt.big5})
		if err != nil {
			t.Errorf("%q: %v", tt.input, err)
			continue
		}
		var got []string
		for _, tok := range tokens {
			got = append(got, tok.Str())
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q, big5 %v: got %q, want %q", tt.input, tt.big5, got, tt.want)
		}
	}
}

// TestParseWordBig5 parses a word of Big5, whose trail byte "\" escapes
// nothing.
func TestParseWordBig5(t *testing.T) {
	t.Parallel()
	opts := DefaultParserOptions()
	opts.Big5 = true
	pieces, err := ParseWord("\xa3\\=x", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(pieces) != 1 {
		t.Fatalf("got %d pieces, want 1: %#v", len(pieces), pieces)
	}
	if text, ok := pieces[0].Piece.(*WordPieceText); !ok || text.Text != "\xa3\\=x" {
		t.Errorf("got %#v, want the text \\xa3\\=x", pieces[0].Piece)
	}
}

// TestANSICBig5 expands $'...' in a locale of Big5, with the answers of
// bash 5.3 in zh_TW.big5.
func TestANSICBig5(t *testing.T) {
	t.Parallel()
	cs := &Codeset{
		CharLen: func(s string) int {
			if len(s) > 1 && s[0] == 0xa3 {
				return 2
			}
			return 1
		},
		Encode: func(r rune) (string, bool) {
			if r == 0x3b1 {
				return "\xa3\\", true
			}
			return "", false
		},
	}
	for _, tt := range []struct{ text, want string }{
		{`\u3b1`, "\xa3\\"},
		{`\ue9`, `\` + "u00E9"},
		{`\U1F600`, `\U0001F600`},
		{"\xa3\\n", "\xa3\\n"},
		{`x\n`, "x\n"},
	} {
		if got := ANSICWith(tt.text, cs); got != tt.want {
			t.Errorf("ANSICWith(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}
