package nano

import (
	"bufio"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestLayout checks the glyphs and the columns of a line.
func TestLayout(t *testing.T) {
	tests := []struct {
		in   string
		tab  int
		want []string
		cols []int
	}{
		{"ab", 8, []string{"a", "b"}, []int{0, 1}},
		{"a\tb", 4, []string{"a", "   ", "b"}, []int{0, 1, 4}},
		{"中x", 8, []string{"中", "x"}, []int{0, 2}},
		{"éx", 8, []string{"é", "x"}, []int{0, 1}},
		{"́x", 8, []string{" ́", "x"}, []int{0, 1}},
		{"\x01\x7f", 8, []string{"^A", "^?"}, []int{0, 2}},
		{"\xffa", 8, []string{"�", "a"}, []int{0, 1}},
		{"\u0085", 8, []string{"~E"}, []int{0}},
		{"\t́", 8, []string{"        ", " ́"}, []int{0, 8}},
	}
	for _, test := range tests {
		gs := layout([]byte(test.in), test.tab, -1)
		var got []string
		var cols []int
		for _, g := range gs {
			got = append(got, g.s)
			cols = append(cols, g.col)
		}
		if strings.Join(got, "|") != strings.Join(test.want, "|") || len(cols) != len(test.cols) {
			t.Errorf("layout(%q) = %q, want %q", test.in, got, test.want)
			continue
		}
		for i := range cols {
			if cols[i] != test.cols[i] {
				t.Errorf("layout(%q) columns %v, want %v", test.in, cols, test.cols)
				break
			}
		}
	}
}

// TestColumns checks columnOf and offsetOf.
func TestColumns(t *testing.T) {
	b := []byte("a\t中b")
	for _, test := range []struct{ off, col int }{{0, 0}, {1, 1}, {2, 8}, {5, 10}, {6, 11}} {
		if got := columnOf(b, 8, test.off); got != test.col {
			t.Errorf("columnOf(%d) = %d, want %d", test.off, got, test.col)
		}
	}
	for _, test := range []struct{ col, off int }{{0, 0}, {1, 1}, {5, 1}, {8, 2}, {9, 2}, {10, 5}, {40, 6}} {
		if got := offsetOf(b, 8, test.col); got != test.off {
			t.Errorf("offsetOf(%d) = %d, want %d", test.col, got, test.off)
		}
	}
}

// TestScreenDiff draws random frames, and checks that the model of the
// terminal shows each frame after the diff, and that a frame that does not
// change writes no cell.
func TestScreenDiff(t *testing.T) {
	var out strings.Builder
	w := bufio.NewWriter(&out)
	tc := vt100
	s := newScreen(&tc, w, 6, 20)
	v := newVT(6, 20)
	rng := rand.New(rand.NewPCG(1, 2))
	words := []string{"ab", "中文", "é", "\t", "x", "  ", "\x01"}
	for frame := range 200 {
		s.clear()
		for row := range 6 {
			col := rng.IntN(20)
			var b strings.Builder
			for range rng.IntN(8) {
				b.WriteString(words[rng.IntN(len(words))])
			}
			s.put(row, col, b.String(), rng.IntN(3) == 0)
		}
		if frame%50 == 0 {
			s.prev = nil
		}
		if err := s.flush(0, 0, true); err != nil {
			t.Fatal(err)
		}
		v.feed(out.String())
		for i := range 6 {
			var want strings.Builder
			for _, c := range s.cur[i] {
				want.WriteString(c.s)
			}
			if got, w := v.line(i), strings.TrimRight(want.String(), " "); got != w {
				t.Fatalf("frame %d row %d: the terminal shows %q, want %q", frame, i, got, w)
			}
			for j, c := range s.cur[i] {
				if c.s != "" && c.s != " " && v.revAt(i, j) != c.rev {
					t.Fatalf("frame %d row %d col %d: reverse %v, want %v", frame, i, j, v.revAt(i, j), c.rev)
				}
			}
		}
		n := out.Len()
		if err := s.flush(0, 0, true); err != nil {
			t.Fatal(err)
		}
		if extra := out.String()[n:]; extra != tc.hide+tc.goTo(0, 0)+tc.show {
			t.Fatalf("frame %d: a frame that did not change wrote %q", frame, extra)
		}
	}
}

// TestScreenEdge checks that the last cell of the last row stays blank, so
// that the terminal does not scroll.
func TestScreenEdge(t *testing.T) {
	var out strings.Builder
	tc := vt100
	s := newScreen(&tc, bufio.NewWriter(&out), 2, 4)
	s.put(1, 0, "abcdef", false)
	s.put(0, 3, "中", false)
	if s.cur[1][3] != blank || s.cur[1][2].s != "c" {
		t.Errorf("the last row is %v", s.cur[1])
	}
	if s.cur[0][3].s != " " {
		t.Errorf("a wide character at the edge left %q", s.cur[0][3].s)
	}
}

// TestNoDatabase loads the strings of a terminal that the system does not know.
// The console of Linux hides its cursor in its own way.
func TestNoDatabase(t *testing.T) {
	inv := &applet.Invocation{FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"TERM=linux"}}
	if c := loadCaps(inv); c.hide != "\x1b[?25l\x1b[?1c" || c.cup == "" {
		t.Errorf("got %+v", c)
	}
}
