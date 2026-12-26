package colour

import "testing"

// These tests need no C tmux, so they run on every system.

func TestNamesReadBack(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		text string
		want Colour
	}{
		{"red", 1}, {"brightred", 91}, {"default", Default}, {"terminal", Terminal}, {"colour200", 200 | Flag256},
		{"#0a0b0c", RGB(10, 11, 12)}, {"thememagenta", ThemeMagenta | FlagTheme},
	} {
		got, ok := Parse(test.text)
		if !ok || got != test.want || got.String() != test.text {
			t.Errorf("%s: expected %d, got: %d as %s", test.text, test.want, got, got)
		}
	}
	for _, s := range []string{"", "colour256", "#12345g", "no colour", "grey101"} {
		if c, ok := Parse(s); ok || c != None {
			t.Errorf("%q: expected no colour, got: %s", s, c)
		}
	}
}

func TestNamesAreInOrder(t *testing.T) {
	t.Parallel()
	for i := range names[1:] {
		if names[i].name >= names[i+1].name {
			t.Errorf("expected %q before %q", names[i].name, names[i+1].name)
		}
	}
}

func TestX11Forms(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]Colour{
		"rgb:ff/00/80": RGB(255, 0, 128), "rgb:ffff/0000/8080": RGB(255, 0, 128), "#ff0080": RGB(255, 0, 128),
		"255,0,128": RGB(255, 0, 128), "cmy:0/1/1": RGB(255, 0, 0), "cmyk:0/0/0/1": RGB(0, 0, 0), "Alice Blue": RGB(0xf0, 0xf8, 0xff),
	} {
		if got, ok := ParseX11(s); !ok || got != want {
			t.Errorf("%q: expected %s, got: %s", s, want, got)
		}
	}
}

func TestAttributesReadBack(t *testing.T) {
	t.Parallel()
	for a := AttrBright; a < AttrNone; a <<= 1 {
		if got, ok := ParseAttr((a | AttrDim).String()); !ok || got != a|AttrDim {
			t.Errorf("expected %s, got: %s", a|AttrDim, got)
		}
	}
}
