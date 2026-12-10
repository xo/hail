package nano

import (
	"testing"
)

// TestDecodeKey checks the decoder of keys on whole keys.
func TestDecodeKey(t *testing.T) {
	tests := []struct {
		in   string
		name string
		text string
		n    int
	}{
		{"a", "", "a", 1},
		{"é!", "", "é", 2},
		{"\xff", "", "\xff", 1},
		{"\r", keyEnter, "", 1},
		{"\n", keyEnter, "", 1},
		{"\t", keyTab, "", 1},
		{"\x7f", keyBack, "", 1},
		{"\x08", keyBack, "", 1},
		{"\x00", "^@", "", 1},
		{"\x18", "^X", "", 1},
		{"\x1c", "^\\", "", 1},
		{"\x1e", "^^", "", 1},
		{"\x1f", "^_", "", 1},
		{"\x1b[A", keyUp, "", 3},
		{"\x1bOB", keyDown, "", 3},
		{"\x1b[1;5C", keyRight, "", 6},
		{"\x1b[3~", keyDelete, "", 4},
		{"\x1b[3;2~", keyDelete, "", 6},
		{"\x1b[5~", keyPgUp, "", 4},
		{"\x1b[6~x", keyPgDn, "", 4},
		{"\x1b[7~", keyHome, "", 4},
		{"\x1b[F", keyEnd, "", 3},
		{"\x1bOP", keyF1, "", 3},
		{"\x1b[200~", keyPaste, "", 6},
		{"\x1b[99~", keyUnknown, "", 5},
		{"\x1bU", "M-u", "", 2},
		{"\x1b6", "M-6", "", 2},
		{"\x1b\\", "M-\\", "", 2},
		{"\x1b\x1b[A", keyEsc, "", 1},
		{"\x1b\x01", keyUnknown, "", 2},
	}
	for _, test := range tests {
		k, n := decodeKey([]byte(test.in), false)
		if k.name != test.name || string(k.text) != test.text || n != test.n {
			t.Errorf("decodeKey(%q) = %q %q %d, want %q %q %d", test.in, k.name, k.text, n, test.name, test.text, test.n)
		}
	}
}

// TestDecodeKeyParts checks that a start of a key waits for more bytes, and
// is a key of its own when no more come.
func TestDecodeKeyParts(t *testing.T) {
	tests := []struct {
		in, final string
	}{
		{"\x1b", keyEsc},
		{"\x1b[", "M-["},
		{"\x1b[1;", keyUnknown},
		{"\x1bO", "M-o"},
		{"\xc3", ""},
	}
	for _, test := range tests {
		if _, n := decodeKey([]byte(test.in), false); n != 0 {
			t.Errorf("decodeKey(%q) took %d bytes, want it to wait", test.in, n)
		}
		k, n := decodeKey([]byte(test.in), true)
		if n == 0 || k.name != test.final {
			t.Errorf("decodeKey(%q) at the end = %q %d, want %q", test.in, k.name, n, test.final)
		}
	}
}

// TestPasteText checks the reads of a bracketed paste.
func TestPasteText(t *testing.T) {
	tests := []struct {
		in    string
		final bool
		text  string
		n     int
		done  bool
	}{
		{"abc\x1b[201~x", false, "abc", 9, true},
		{"abc", false, "abc", 3, false},
		{"abc\x1b[20", false, "abc", 3, false},
		{"abc\x1b[20", true, "abc\x1b[20", 7, false},
		{"\x1b[201~", false, "", 6, true},
	}
	for _, test := range tests {
		text, n, done := pasteText([]byte(test.in), test.final)
		if string(text) != test.text || n != test.n || done != test.done {
			t.Errorf("pasteText(%q, %v) = %q %d %v, want %q %d %v", test.in, test.final, text, n, done, test.text, test.n, test.done)
		}
	}
}

// FuzzDecodeKey checks that the decoder never panics, always takes bytes
// at the end of the input, and never takes more bytes than it has (D55).
func FuzzDecodeKey(f *testing.F) {
	for _, s := range []string{"a", "\x1b[1;5C", "\x1b", "\x1bO", "\xe4\xb8", "\x1b[200~x\x1b[201~"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		for len(b) > 0 {
			_, n := decodeKey(b, false)
			if n == 0 {
				_, n = decodeKey(b, true)
				if n == 0 {
					t.Fatalf("decodeKey(%q) takes no byte at the end of the input", b)
				}
			}
			if n > len(b) {
				t.Fatalf("decodeKey(%q) took %d bytes", b, n)
			}
			b = b[n:]
		}
	})
}
