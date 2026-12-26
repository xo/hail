package colour

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// question is a line for test/oracle/char.c and the answer of the port.
type question struct{ line, got string }

func compare(t *testing.T, list []question) {
	t.Helper()
	bin := tmuxtest.Build(t, "char")
	lines := make([]string, len(list))
	for i := range list {
		lines[i] = list[i].line
	}
	bad := 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if list[i].got != want {
			if bad++; bad <= 10 {
				t.Errorf("%s: expected %s, got: %s", list[i].line, want, list[i].got)
			}
		}
	}
	t.Logf("%d of %d answers differ from C tmux", bad, len(list))
}

func colourAnswer(c Colour, dim int) string {
	theme := new([ThemeCount]Colour)
	for i := range theme {
		theme[i] = Colour(90 + i%8)
	}
	theme[3], theme[4] = 8, 0x2123456
	outputs := []*Output{
		{Has256: true, Colours: 8, Theme: theme},
		{HasRGB: true, Colours: 8, Theme: theme},
		{Colours: 8, Theme: theme},
		{Colours: 16, Theme: theme},
		{HasRGB: true, Colours: -1, Theme: theme},
		{Has256: true, HasRGB: true, Theme: theme},
		nil,
	}
	var s strings.Builder
	fmt.Fprintf(&s, "%s %d %d %d %d %d", c, c.ForceRGB(), c.Dim(dim), c.Theme(), c.ToRGB(), c.To16())
	for _, o := range outputs {
		for _, background := range []bool{false, true} {
			sgr := c.SGR(o, background)
			if sgr == "" {
				sgr = "\x1b-"
			}
			s.WriteString(" " + sgr[1:])
		}
	}
	return s.String()
}

func TestColoursAgreeWithC(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(5, 6))
	var list []question
	add := func(c Colour, dim int) {
		list = append(list, question{fmt.Sprintf("colour %d %d", c, dim), colourAnswer(c, dim)})
	}
	for n := Colour(-1); n < 300; n++ {
		add(n, r.IntN(110))
		add(n&0xff|Flag256, r.IntN(110))
		add(n&0xff|FlagTheme, r.IntN(110))
	}
	for range 20000 {
		add(Colour(r.IntN(1<<24))|FlagRGB, r.IntN(110))
	}
	h := uint64(14695981039346656037)
	for red := 0; red < 256; red += 3 {
		for green := 0; green < 256; green += 3 {
			for blue := range 256 {
				h = (h ^ uint64(Nearest(uint8(red), uint8(green), uint8(blue)))) * 1099511628211
			}
		}
	}
	list = append(list, question{"nearest", fmt.Sprintf("%x", h)})
	for a := range 1 << 15 {
		list = append(list, question{fmt.Sprintf("attr %d", a), Attr(a).String()})
	}
	compare(t, list)
}

func TestParsersAgreeWithC(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(7, 8))
	number := func(c Colour, ok bool) int {
		if !ok && c != None {
			t.Errorf("expected none without a colour, got: %d", c)
		}
		return int(c)
	}
	var list []question
	add := func(s string) {
		list = append(list, question{"parse " + oracletest.Hex(s),
			fmt.Sprintf("%d %d %d", number(Parse(s)), number(ParseX11(s)), number(ByName(s)))})
	}
	words := []string{"red", "BLACK", "bright", "brightred", "BrightWhite", "default", "Terminal", "none", "0", "7", "8", "90", "97", "colour", "Color",
		"colour255", "colour256", "color 1", "color+1", "colour-0", "themered", "ThemeLightGrey", "theme", "grey", "gray50", "Grey100", "grey101", "GREY 7",
		"alice blue", "AliceBlue", "yellow4", "navy\u212a", "#ff00aA", "#ff00ag", "#ff00a", "", " ", " red ", "\tred",
		"rgb:ff/00/80", "rgb:ffff/0000/8000", "#ffff00008000", "1,2,3", " 1, 2, 3x", "-1,300,99999999999999999999", "+1,2,3",
		"cmyk:0/0/0/0", "cmyk:0.1/.5/1./1e-1", "cmy:0/1/0.5", "cmy:0x.8p0/0/0", "cmy:1e/0/0", "cmy:nan/0/0", "cmy:inf/0/0", "cmy:0x/0/0", "cmy:-0/0/0", "cmy:1/2/0", "cmy:0/0", "cmy:./0/0",
		"rgb:0x/11/22", "rgb: 1/ 2/ 3", "rgb:-1/+2/33", "#0x1y2z3", "#-1-2-3", "#+1 2 3", "#   1 2", "rgb:0x1f/0xff/0x01", "rgb:0x1/-0x1/+123"}
	for _, w := range words {
		add(w)
	}
	for _, n := range names {
		add(n.name)
		add(strings.ToUpper(n.name))
	}
	for i := range 140 {
		add(fmt.Sprintf("grey%d", i))
		add(fmt.Sprint(i))
	}
	letters := "0123456789abcfFxX+-. /,:#e%pgn"
	forms := []string{"rgb:??/??/??", "rgb:????/????/????", "#??????", "#????????????", "?,?,?", "??,???,??", "cmyk:???/??/?/??", "cmy:???/???/????", "????"}
	for range 200000 {
		b := []byte(forms[r.IntN(len(forms))])
		for i := range b {
			if b[i] == '?' || r.IntN(40) == 0 {
				n := len(letters)
				if r.IntN(3) > 0 {
					n = 14
				}
				b[i] = letters[r.IntN(n)]
			}
		}
		add(string(b))
	}
	for range 20000 {
		var s []string
		for range 1 + r.IntN(4) {
			s = append(s, attrNames[r.IntN(len(attrNames))].name)
		}
		if r.IntN(3) == 0 {
			s = append(s, []string{"bold", "Default", "none", "", "x", "BLINK"}[r.IntN(6)])
		}
		text := strings.Join(s, []string{",", " ", "|", ", ", "||"}[r.IntN(5)])
		if r.IntN(10) == 0 {
			text = strings.ToUpper(text[:1]) + text[1:]
		}
		a, ok := ParseAttr(text)
		got := int(a)
		if !ok {
			got = -1
		}
		list = append(list, question{"parseattr " + oracletest.Hex(text), fmt.Sprint(got)})
	}
	compare(t, list)
}

func TestPaletteAgreesWithC(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(9, 10))
	list := make([]question, 0, 21000)
	for n := range ThemeCount + 2 {
		for _, theme := range []Theme{ThemeUnknown, ThemeLight, ThemeDark} {
			list = append(list, question{fmt.Sprintf("theme %d %d", n, theme), fmt.Sprintf("%s %d", ThemeOption(n, theme), ThemeTerminal(n))})
		}
	}
	p := NewPalette()
	option := make(map[int]Colour)
	for range 20000 {
		n, c := r.IntN(20), Colour(r.IntN(8))
		op, got := "get", "ok"
		switch r.IntN(8) {
		case 0, 1:
			op = "set"
			n = r.IntN(22) - 1
			if n == 20 {
				n = 256
			}
			if r.IntN(3) == 0 {
				c = None
			}
			got = "0"
			if p.Set(n, c) {
				got = "1"
			}
		case 2:
			op = "default"
			option[n] = c
			p.SetDefaults(option)
		case 3:
			switch r.IntN(30) {
			case 0:
				op = "clear"
				p.Clear()
			case 1:
				op = "nodefaults"
				clear(option)
				p.SetDefaults(option)
			}
		}
		if op == "get" {
			n = []int{n, 90 + n%10, n | int(Flag256), int(Flag256) | 255}[r.IntN(4)]
			got = fmt.Sprint(int(p.Get(Colour(n))))
		}
		list = append(list, question{fmt.Sprintf("palette %s %d %d", op, n, c), got})
	}
	compare(t, list)
}
