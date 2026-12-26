package char

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadCombinesNothingOnItsOwn(t *testing.T) {
	t.Parallel()
	table := NewTable()
	for _, test := range []struct {
		text        string
		size, width int
	}{
		{"é", 2, 1}, {"漢字", 3, 2}, {"👍x", 4, 2}, {"\u0301", 2, 0}, {"🇫🇷", 4, 1}, {"a", 0, 0}, {"", 0, 0}, {"\xe2\x82", 0, 0}, {"\xff", 0, 0},
	} {
		d, n := table.Read(test.text)
		if n != test.size || int(d.Width) != test.width {
			t.Errorf("%q: expected %d bytes and %d columns, got: %d and %d", test.text, test.size, test.width, n, d.Width)
		}
	}
}

func TestOptionsChangeAWidth(t *testing.T) {
	t.Parallel()
	table := NewTable()
	width := func(s string, want int) {
		t.Helper()
		if got := table.Width(s); got != want {
			t.Errorf("%q: expected %d columns, got: %d", s, want, got)
		}
	}
	width("±é漢", 4)
	table.Configure(Settings{AmbiguousWide: true, Cluster: ClusterWide, Widths: []string{"é=2", "U+4E00-U+9FFF=1", "U+6F22=0"}})
	width("±é漢", 4)
	width("字", 1)
	// A consonant, a linker and a consonant share a cell.
	width("क\u094dष", 2)
	table.Configure(Settings{Cluster: ClusterNarrow})
	width("क\u094dष", 1)
	width("±é漢", 4)
	table.Configure(Settings{Cluster: ClusterSeparate})
	width("क\u094dष", 2)
}

func TestARangeOfWidthsCostsNoMemory(t *testing.T) {
	t.Parallel()
	table := NewTable()
	table.Configure(Settings{Widths: []string{"U+1-U+7fffffff=2", "U+100=1"}})
	if len(table.widths) != 3 {
		t.Errorf("expected 3 spans, got: %d", len(table.widths))
	}
	if w := table.Width("é\u0100漢"); w != 5 {
		t.Errorf("expected 5 columns, got: %d", w)
	}
}

func TestPackKeepsLongCharacters(t *testing.T) {
	t.Parallel()
	table := NewTable()
	seen := make(map[Char]string)
	for _, s := range []string{"a", "é", "漢", "👍", "👍🏻", "👩\u200d🚀", strings.Repeat("e", 31)} {
		d := Data{Have: uint8(len(s)), Size: uint8(len(s)), Width: 1}
		copy(d.Bytes[:], s)
		for range 2 {
			c, ok := table.Pack(&d)
			if got := table.Unpack(c); !ok || got != d {
				t.Errorf("%q: expected the same character, got: %q", s, got.String())
			}
			if old, ok := seen[c]; ok && old != s {
				t.Errorf("%q and %q have the same Char", s, old)
			}
			seen[c] = s
		}
	}
	if len(table.long) != 4 {
		t.Errorf("expected 4 long characters, got: %d", len(table.long))
	}
	if d := NewTable().Unpack(pack(5, 1, 7)); d.String() != "     " {
		t.Errorf("expected spaces for an unknown character, got: %q", d.String())
	}
}

// FuzzRead makes sure that the two decoders agree with each other and with the
// one of Go, and that no text makes a function fail.
func FuzzRead(f *testing.F) {
	for _, s := range parts {
		f.Add(s, uint8(0))
		f.Add(s+"क\u094dष"+s, uint8(1))
	}
	f.Fuzz(func(t *testing.T, s string, cluster uint8) {
		table := NewTable()
		table.Configure(Settings{Cluster: ClusterWidth(cluster % 3), AmbiguousWide: cluster&4 != 0, Widths: []string{s}})
		for rest := s; rest != ""; rest = rest[1:] {
			d, n := table.Read(rest)
			r, size := utf8.DecodeRuneInString(rest)
			if want := rest[0] >= utf8.RuneSelf && (r != utf8.RuneError || size > 1); want != (n > 0) {
				t.Fatalf("%q: expected a character: %v, got: %d bytes", rest, want, n)
			}
			var step Data
			state := step.Open(rest[0])
			for i := 1; state == More && i < len(rest); i++ {
				state = table.Append(&step, rest[i])
			}
			if (state == Done) != (n > 0) || state == Done && step != d {
				t.Fatalf("%q: expected %v, got: %v in state %d", rest, d, step, state)
			}
		}
		if got := Merge(table.Split(s)); got != s {
			t.Fatalf("%q: expected the same text, got: %q", s, got)
		}
		if w := table.Width(table.PadRight(s, 20)); w < 20 {
			t.Fatalf("%q: expected 20 columns or more, got: %d", s, w)
		}
		if got := table.Sanitize(s); !Valid(got) || strings.ContainsAny(got, "\t\n") {
			t.Fatalf("%q: expected plain text, got: %q", s, got)
		}
		if got := Escape(s, VisOctal|VisCStyle|VisWhite); !Valid(got) {
			t.Fatalf("%q: expected valid text, got: %q", s, got)
		}
	})
}
