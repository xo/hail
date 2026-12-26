package style

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// state writes a style as test/oracle/style.c does.
func state(ok bool, s *Style) string {
	c := &s.Cell
	return fmt.Sprintf("%d:%d,%d,%d,%d,%d:%d,%d,%d,%d:%d,%d,%d:%d,%d,%s:%d,%d,%d:%s:%s ", bit(ok)-1,
		c.FG, c.BG, c.US, c.Attr, c.Flags, s.Fill, s.Dim, bit(s.Ignore), bit(s.NewLine), s.Align, s.List, s.Default,
		s.Range, s.RangeArgument, oracletest.Hex(s.RangeString), s.Width, bit(s.WidthPercent), s.Pad,
		oracletest.Hex(s.Link), oracletest.Hex(s.String()))
}

// words are the parts of the styles that the test makes.
func words() []string {
	list := []string{
		"default", "DEFAULT", "ignore", "NoIgnore", "push-default", "pop-default", "set-default", "nl", "NL", "nolist",
		"list=on", "LIST=Focus", "list=left-marker", "list=right-marker", "list=", "list=off", "list",
		"norange", "range=left", "range=RIGHT", "range=left|1", "range=right|", "range=control|0", "range=control|9",
		"range=control|10", "range=control", "range=control|", "range=pane|%0", "range=pane|%4294967295",
		"range=pane|%4294967296", "range=pane|5", "range=pane|%", "range=pane", "range=window|7", "range=window|+7",
		"range=window|-1", "range=window|x", "range=window", "range=session|$3", "range=session|3", "range=session|$",
		"range=user|abc", "range=user|0123456789abcdefgh", "range=user|a|b=c", "range=user|", "range=user",
		"range=user|aaaaaaaaaaaaaa\u00e9", "range=other", "range=other|x", "range=other|", "range=|x", "range=", "range",
		"noalign", "align=left", "align=Centre", "align=center", "align=right", "align=absolute-centre", "align=", "ALIGN=left",
		"fill=red", "fill=default", "fill=nothing", "fill=", "fill=#010203", "dim=5", "dim=100%", "dim=101", "dim=%", "dim=-1",
		"dim=5%%", "dim=", "dim=0", "dim", "fg=red", "FG=Blue", "fg=default", "fg=colour200", "fg=terminal", "fg=none", "fg=",
		"bg=green", "Bg=default", "bg=#ff00aa", "bg=brightred", "xg=red", "xg=nothing", "us=cyan", "US=default", "us=x", "us=",
		"fg=themered", "none", "NONE", "nolink", "noLink", "NOlink", "noattr", "noAttr", "NOattr", "nobold", "NoBright",
		"no", "nonone", "nodefault", "nothing", "bold", "BOLD", "bright|dim", "bold|", "italics|nothing", "nobold|dim",
		"acs", "noacs", "strikethrough", "overline", "curly-underscore", "underscore", "width=0", "width=1000", "width=1001",
		"width=50%", "width=100%", "width=101%", "width=%", "width=5%%", "width=", "width=-1", "width", "pad=0", "pad=1000",
		"pad=1001", "pad=", "pad=5%", "pad", "link=http://a/b?c=d", "LINK=x", "link=", "link=\\x\x01\u00e9\xff\"", "link",
		"a=b", "=", "=x", "\t", "\tbold", "bold\t", "fg=\tred", "pad=\t5", "nobo\u017fd", "blin\u212a", "lin\u212a=x", "\x80",
		"link=" + strings.Repeat("x", maxURI), "link=" + strings.Repeat("x", maxURI+1), "link=" + strings.Repeat("\x01", 1500),
		"link=" + strings.Repeat("x", maxWord-5), "link=" + strings.Repeat("x", maxWord-4), "bold=" + strings.Repeat("x", 5000),
	}
	return list
}

func TestStylesAgreeWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "style")
	r := rand.New(rand.NewPCG(1, 2))
	var lines, got []string
	parse := func(base grid.Cell, texts ...string) {
		var line, answer strings.Builder
		fmt.Fprintf(&line, "parse %d %d %d %d %d", base.FG, base.BG, base.US, base.Attr, base.Flags)
		s := NewDefault()
		for _, text := range texts {
			line.WriteString(" " + oracletest.Hex(text))
			answer.WriteString(state(s.Parse(&base, text), &s))
		}
		lines, got = append(lines, line.String()), append(got, answer.String())
	}
	list := words()
	base := grid.DefaultCell()
	odd := base
	odd.FG, odd.BG, odd.US, odd.Attr, odd.Flags = 1, colour.RGB(1, 2, 3), 200|colour.Flag256, colour.AttrBlink, grid.FlagNoPalette
	for _, word := range list {
		for _, b := range []grid.Cell{base, odd} {
			parse(b, word)
			parse(b, "fg=blue,bold,link=y,list=on,range=user|z,pad=3 width=7%", word, "default", word)
			parse(b, "bg=blue "+word, word+",,\n nobold")
		}
	}
	separators := []string{",", " ", "\n", ", ", ",,", "", "|", "="}
	for range 20000 {
		texts := make([]string, 1+r.IntN(4))
		for i := range texts {
			var b strings.Builder
			for range r.IntN(5) {
				word := list[r.IntN(len(list)-6)]
				if r.IntN(20) == 0 {
					at := r.IntN(len(word) + 1)
					word = word[:at] + string(rune(1+r.IntN(126))) + word[at:]
				}
				b.WriteString(word)
				b.WriteString(separators[min(r.IntN(40), len(separators)-1)%len(separators)])
			}
			texts[i] = b.String()
		}
		parse([]grid.Cell{base, odd}[r.IntN(2)], texts...)
	}
	for _, text := range []string{"", "red", "default", "Default", "nothing", "none", "8", "#123456", "fg=red", " red"} {
		for _, fg := range []colour.Colour{colour.Default, 3} {
			b := base
			b.FG = fg
			var s Style
			ok := s.ParseColour(&b, text)
			lines, got = append(lines, fmt.Sprintf("colour %d %s", fg, oracletest.Hex(text))), append(got, state(ok, &s))
		}
	}
	const fallback = "bg=themedarkgrey,fg=themelightgrey,width=1,pad=0"
	for _, text := range []string{"", "fg=red", "width=5,pad=2", "width=0", "pad=1,width=50%", "nothing", "default", "bold,nothing"} {
		s := Scrollbar(fallback, text)
		lines, got = append(lines, "scrollbar "+oracletest.Hex(text)), append(got, state(true, &s))
	}

	bad := 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if got[i] != want {
			if bad++; bad <= 10 {
				t.Errorf("%.300s:\nexpected %.900s\ngot:     %.900s", lines[i], want, got[i])
			}
		}
	}
	t.Logf("%d of %d answers differ from C tmux", bad, len(lines))
}

func TestStringReadsBack(t *testing.T) {
	t.Parallel()
	base := grid.DefaultCell()
	for _, text := range []string{
		"default", "list=focus,range=window|3,align=right,push-default,fill=red,dim=5%,fg=red,bg=blue,us=green,bright,width=5%,pad=2,link=x",
	} {
		s := NewDefault()
		if !s.Parse(&base, text) || s.String() != text {
			t.Errorf("expected %q, got: %q", text, s.String())
		}
	}
}

func TestAddTo(t *testing.T) {
	t.Parallel()
	c := grid.DefaultCell()
	c.FG, c.BG, c.Attr = 1, 2, colour.AttrDim
	base := grid.DefaultCell()
	s := NewDefault()
	if !s.Parse(&base, "bg=blue,us=red,bold") {
		t.Fatal("expected a valid style")
	}
	s.AddTo(&c)
	if c.FG != 1 || c.BG != 4 || c.US != 1 || c.Attr != colour.AttrDim|colour.AttrBright {
		t.Errorf("expected the colours of both, got: %+v", c)
	}
}

func TestRanges(t *testing.T) {
	t.Parallel()
	r := Ranges{{Type: RangeLeft, Start: 0, End: 3}, {Type: RangeRight, Start: 2, End: 5}, {Type: RangeUser, Start: 0, End: 9, Row: 1}}
	for _, test := range []struct {
		x, y      int
		line, row RangeType
	}{
		{0, 0, RangeLeft, RangeLeft}, {2, 0, RangeLeft, RangeLeft}, {3, 0, RangeRight, RangeRight},
		{3, 1, RangeRight, RangeUser}, {5, 0, RangeUser, RangeNone}, {9, 1, RangeNone, RangeNone},
	} {
		line, ok := r.At(test.x)
		if line.Type != test.line || ok != (test.line != RangeNone) {
			t.Errorf("column %d: expected %d, got: %d", test.x, test.line, line.Type)
		}
		row, ok := r.AtRow(test.x, test.y)
		if row.Type != test.row || ok != (test.row != RangeNone) {
			t.Errorf("column %d of row %d: expected %d, got: %d", test.x, test.y, test.row, row.Type)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, word := range words() {
		f.Add(word)
	}
	f.Fuzz(func(t *testing.T, text string) {
		base := grid.DefaultCell()
		s := NewDefault()
		before := s
		if !s.Parse(&base, text) && s != before {
			t.Errorf("%q: expected no change without success", text)
		}
		if len(s.Link) > maxURI || len(s.RangeString) > maxRangeString {
			t.Errorf("%q: expected short texts", text)
		}
		_ = s.String()
	})
}
