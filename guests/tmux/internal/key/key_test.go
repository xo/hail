package key

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xo/hail/guests/tmux/internal/key/reftest"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
	"github.com/xo/hail/guests/tmux/internal/width"
)

// table packs characters as utf8.c of tmux does with its default options.
type table struct {
	index map[string]uint32
	data  []string
}

func newTable() *table {
	return &table{index: map[string]uint32{}}
}

func (tb *table) Pack(s string) (uint32, bool) {
	r, n := utf8.DecodeRuneInString(s)
	if n != len(s) || r == utf8.RuneError && n <= 1 {
		return 0, false
	}
	w := width.Rune(r)
	var low uint32
	if n <= 3 {
		for i := range n {
			low |= uint32(s[i]) << (8 * i)
		}
	} else {
		var ok bool
		if low, ok = tb.index[s]; !ok {
			low = uint32(len(tb.data))
			tb.index[s] = low
			tb.data = append(tb.data, s)
		}
	}
	return low | uint32(n)<<24 | uint32(w+1)<<29, true
}

func (tb *table) Unpack(c uint32) string {
	n := int(c >> 24 & 0x1f)
	if n <= 3 {
		return string([]byte{byte(c), byte(c >> 8), byte(c >> 16)}[:n])
	}
	if i := int(c & 0xffffff); i < len(tb.data) && n == len(tb.data[i]) {
		return tb.data[i]
	}
	return strings.Repeat(" ", n)
}

func TestParse(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		s    string
		want Code
	}{
		{"a", 'a'},
		{"C-a", Ctrl | 'a'},
		{"^A", Ctrl | 'a'},
		{"c-m-s-Up", Ctrl | Meta | Shift | Cursor | ImpliedMeta | Up},
		{"Up", Cursor | Up},
		{"none", None},
		{"ANY", Any},
		{"0x1b", C0ESC},
		{"0x41", 0x41000041},
		{"é", 0x4200a9c3},
		{"User7", User + 7},
		{"User1001", Unknown},
		{"MouseDown1Pane", MouseKey(TypeMouseDown, 1, LocationPane)},
		{"wheelupstatus", MouseKey(TypeWheelUp, 0, LocationStatus)},
		{"MouseMovePane", Unknown},
		{"MouseDown4Pane", Unknown},
		{"X-a", Unknown},
		{"C--", Ctrl | '-'},
		{"C-", Unknown},
		{"", Unknown},
		{"\xe0\x80\x80", Unknown},
	} {
		if got := Parse(test.s, newTable()); got != test.want {
			t.Errorf("%q: expected %v, got: %v", test.s, test.want, got)
		}
	}
}

func TestText(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		c     Code
		flags bool
		want  string
	}{
		{Ctrl | Meta | Shift | 'a', false, "C-M-S-a"},
		{Delete, false, "DC"},
		{Up | Cursor | ImpliedMeta, true, "Up[CI]"},
		{Literal | 'x', true, "x[L]"},
		{0x7f, false, "C-?"},
		{ReportDA, false, "Invalid#200000034"},
		{MouseKey(TypeTripleClick, 11, LocationSideStatusControl9), false, "TripleClick11SideStatusControl9"},
		{MouseKey(TypeMouseMove, 0, LocationBorder), false, "MouseMoveBorder"},
	} {
		if got := test.c.Text(newTable(), test.flags); got != test.want {
			t.Errorf("%v: expected %q, got: %q", test.c, test.want, got)
		}
	}
}

func TestAppend(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		s      string
		mode   Mode
		format Format
		want   string
	}{
		{"Up", 0, FormatXterm, "\x1b[A"},
		{"Up", ModeKeypadCursor, FormatXterm, "\x1bOA"},
		{"C-Up", ModeKeypadCursor, FormatXterm, "\x1b[1;5A"},
		{"M-a", 0, FormatXterm, "\x1ba"},
		{"C-a", 0, FormatXterm, "\x01"},
		{"C-a", ModeKeysExtended2, FormatXterm, "\x1b[27;5;97~"},
		{"C-a", ModeKeysExtended2, FormatCSIu, "\x1b[97;5u"},
		{"C-é", ModeKeysExtended2, FormatCSIu, "\x1b[233;5u"},
		{"BTab", ModeKeysExtended2, FormatCSIu, "\x1b[9;2u"},
		{"BTab", 0, FormatCSIu, "\x1b[Z"},
		{"BSpace", 0, FormatCSIu, "\x7f"},
		{"KP5", ModeKeypad, FormatCSIu, "\x1bOu"},
		{"KP5", 0, FormatCSIu, "5"},
		{"é", 0, FormatCSIu, "é"},
	} {
		chars := newTable()
		got, ok := Append(nil, Parse(test.s, chars), test.mode, Options{test.format, 0x7f}, chars)
		if !ok || string(got) != test.want {
			t.Errorf("%s with %#x: expected %q, got: %q, %v", test.s, test.mode, test.want, got, ok)
		}
	}
	if got, _ := Append(nil, PasteStart, 0, Options{}, nil); len(got) != 0 {
		t.Errorf("expected nothing, got: %q", got)
	}
	if got, _ := Append(nil, PasteStart, ModeBracketPaste, Options{}, nil); string(got) != "\x1b[200~" {
		t.Errorf("expected the start of a paste, got: %q", got)
	}
}

func TestAppendFocus(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		focused bool
		mode    Mode
		want    string
	}{
		{true, 0, ""},
		{true, ModeFocus, "\x1b[I"},
		{false, ModeFocus, "\x1b[O"},
	} {
		if got := string(AppendFocus(nil, test.focused, test.mode)); got != test.want {
			t.Errorf("%v with %#x: expected %q, got: %q", test.focused, test.mode, test.want, got)
		}
	}
}

// ask asks C tmux, and compares each answer with the one of got.
func ask(t *testing.T, bin string, lines []string, got func(i int) string) {
	t.Helper()
	bad := 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if g := got(i); g != want {
			if bad++; bad <= 20 {
				t.Errorf("%s: expected %s, got: %s", lines[i], want, g)
			}
		}
	}
	t.Logf("%d of %d differ", bad, len(lines))
}

func TestTheNumbersAgreeWithC(t *testing.T) {
	t.Parallel()
	numbers := []uint64{
		uint64(Meta), uint64(Ctrl), uint64(Shift), uint64(Literal), uint64(Keypad), uint64(Cursor),
		uint64(ImpliedMeta), uint64(BuildModifiers), uint64(VI), uint64(Sent), uint64(Paste),
		uint64(MaskType), uint64(MaskModifiers), uint64(MaskFlags), uint64(MaskKey),
		MaxUser, ClickTimeout, uint64(TypeNone),
		uint64(LocationNowhere), uint64(User), uint64(None), uint64(Unknown),
		uint64(FocusIn), uint64(FocusOut), uint64(Any), uint64(PasteStart),
		uint64(PasteEnd), uint64(Backspace), uint64(F1), uint64(BackTab), uint64(Up), uint64(Right),
		uint64(KPSlash), uint64(KPPeriod), uint64(ReportDarkTheme),
		uint64(ReportLightTheme), uint64(ReportClipboard), uint64(ReportSync),
		uint64(ReportKittyGraphics), uint64(ReportDA), uint64(ReportDA2),
		uint64(ReportXDA), uint64(ReportColours), uint64(ReportPalette),
		uint64(ReportWindowSize), uint64(ReportProgramStatus), uint64(Mouse),
		uint64(Dragging), uint64(DoubleClick), uint64(MouseKey(TypeMouseMove, 0, LocationPane)),
		uint64(MouseKey(TypeTripleClick, 11, LocationSideStatusControl9)), uint64(MouseKey(TypeWheelUp, 0, LocationEmpty)),
		uint64(ModeCursor), uint64(ModeInsert), uint64(ModeKeypadCursor), uint64(ModeKeypad), uint64(ModeWrap),
		uint64(ModeMouseStandard), uint64(ModeMouseButton), uint64(ModeCursorBlinking),
		uint64(ModeMouseUTF8), uint64(ModeMouseSGR), uint64(ModeBracketPaste), uint64(ModeFocus),
		uint64(ModeMouseAll), uint64(ModeOrigin), uint64(ModeCRLF), uint64(ModeKeysExtended),
		uint64(ModeCursorVeryVisible), uint64(ModeCursorBlinkingSet),
		uint64(ModeKeysExtended2), uint64(ModeThemeUpdates), uint64(ModeSync), uint64(AllModes),
		uint64(AllMouseModes), uint64(MotionMouseModes), uint64(CursorModes), uint64(ExtendedKeyModes),
		uint64(MouseButtons), uint64(MouseShift), uint64(MouseMeta), uint64(MouseCtrl),
		uint64(MouseDrag), uint64(MouseModifiers), uint64(WheelUp), uint64(WheelDown),
		uint64(Button1), uint64(Button2), uint64(Button3), uint64(Button6),
		uint64(Button7), uint64(Button8), uint64(Button9), uint64(Button10),
		uint64(Button11), MouseMax, MouseUTF8Max,
		MouseButtonOffset, MousePositionOffset,
	}
	var b strings.Builder
	for _, n := range numbers {
		b.WriteString(strconv.FormatUint(n, 16) + " ")
	}
	ask(t, reftest.Build(t, "key"), []string{"const"}, func(int) string { return b.String() })
}

// keyNames returns the names of the tables, and names that are almost right.
func keyNames(r *rand.Rand) []string {
	all := make([]string, 0, 70000)
	for _, n := range names {
		all = append(all, n.name)
	}
	for _, n := range specialNames {
		all = append(all, n.name)
	}
	for _, t := range typeNames {
		for _, b := range []string{"", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "01"} {
			for _, l := range locationNames {
				all = append(all, t+b+l)
			}
		}
	}
	for _, n := range []string{"0", "1", "7", "999", "1000", "1001", "+5", " 5", "-1", "-0", "5x", "", "4294967297", "4294967296", "18446744073709551617", "-4294967295", "007"} {
		all = append(all, "User"+n, "user"+n)
	}
	for _, n := range []string{"0", "1f", "20", "41", "7f", "80", "e9", "e9z", "4e16", "1F600", "d800", "dfff", "fffd", "fffe", "10ffff", "110000",
		"ffffffff", "-1", " 41", "+41", "0x41", "0X41", "0x", "0xz", "x", "", "z", "100000041", "10000000000000041", "0", "1f1e6", "1f3fb", "300", "ad"} {
		all = append(all, "0x"+n, "0X"+n)
	}
	for i := range 256 {
		all = append(all, string([]byte{byte(i)}))
	}
	for range 3000 {
		all = append(all, string(rune(r.IntN(0x30000))))
	}
	for range 3000 {
		b := make([]byte, 1+r.IntN(5))
		for i := range b {
			b[i] = byte(1 + r.IntN(255))
		}
		if r.IntN(2) == 0 {
			b[0] = byte(0xc0 + r.IntN(64))
			for i := range b[1:] {
				b[i+1] = byte(0x80 + r.IntN(64))
			}
		}
		all = append(all, string(b))
	}
	prefixes := []string{"C-", "M-", "S-", "c-", "m-", "s-", "^", "C-M-", "C-M-S-", "^M-", "X-", "-", "C--"}
	n := len(all)
	for range 40000 {
		all = append(all, prefixes[r.IntN(len(prefixes))]+all[r.IntN(n)])
	}
	for range 3000 {
		s := all[r.IntN(n)]
		all = append(all, strings.ToLower(s), strings.ToUpper(s), s+"x")
	}
	return all
}

func TestParseAgreesWithC(t *testing.T) {
	t.Parallel()
	var all, lines []string
	for _, s := range keyNames(rand.New(rand.NewPCG(1, 2))) {
		// A text of C has no NUL.
		if !strings.Contains(s, "\x00") {
			all = append(all, s)
			lines = append(lines, "parse "+oracletest.Hex(s))
		}
	}
	chars := newTable()
	ask(t, reftest.Build(t, "key"), lines, func(i int) string {
		return strconv.FormatUint(uint64(Parse(all[i], chars)), 16)
	})
}

// codes returns the keys that the tests give to C.
func codes(r *rand.Rand) []Code {
	all := make([]Code, 0, 4000)
	for i := range Code(0x100) {
		all = append(all, i, User+i, None+i)
	}
	all = append(all, User+1000, User+0xffffffff)
	for _, s := range []string{"é", "ß", "\u0300", "世", "\u00ad", "\ufffd"} {
		c, _ := newTable().Pack(s)
		all = append(all, Code(c))
	}
	for range 3000 {
		all = append(all, Code(r.Uint32()))
	}
	return all
}

func TestTextAgreesWithC(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	all := codes(r)
	for ty := range Type(20) {
		for b := range uint8(14) {
			for l := range LocationNowhere + 3 {
				all = append(all, MouseKey(ty, b, l))
			}
		}
	}
	for range 100000 {
		all = append(all, all[r.IntN(len(all))].Base()|Code(r.Uint64()<<40))
	}
	lines := make([]string, len(all))
	for i, c := range all {
		lines[i] = fmt.Sprintf("text %d %x", i%2, uint64(c))
	}
	chars := newTable()
	ask(t, reftest.Build(t, "key"), lines, func(i int) string {
		return oracletest.Hex(all[i].Text(chars, i%2 == 1))
	})
}

func TestAppendAgreesWithC(t *testing.T) {
	t.Parallel()
	type question struct {
		c    Code
		mode Mode
		o    Options
	}
	r := rand.New(rand.NewPCG(5, 6))
	all := make([]question, 0, 350000)
	modes := []Mode{0, ModeKeypad, ModeKeypadCursor, ModeKeypad | ModeKeypadCursor, ModeBracketPaste}
	extended := []Mode{0, ModeKeysExtended, ModeKeysExtended2, ExtendedKeyModes}
	flags := []Code{0, ImpliedMeta, Cursor, Keypad, Cursor | ImpliedMeta, Keypad | ImpliedMeta, Literal, Sent, Paste, BuildModifiers, VI}
	backspaces := []Code{0x7f, 8, 0xff, 0, Ctrl | '?', Ctrl | 'h', Ctrl | 'H', Ctrl | '1', Meta | 'x', 'x', F1, 0x4200a9c3, Ctrl | Meta | 'a'}
	for _, c := range codes(r)[:0x300+8] {
		for m := range Code(8) {
			for _, f := range flags {
				for _, e := range extended {
					all = append(all, question{c | m*Meta | f, modes[r.IntN(len(modes))] | e, Options{Format(r.IntN(2)), 0x7f}})
				}
			}
		}
	}
	for m := range Code(16) {
		for _, f := range flags {
			for _, e := range extended {
				for _, b := range backspaces {
					all = append(all, question{Backspace | m*Meta | f, e, Options{Format(r.IntN(2)), b}})
				}
			}
		}
	}
	random := codes(r)
	for range 50000 {
		c := random[r.IntN(len(random))]
		if r.IntN(4) == 0 {
			c = Code(r.Uint64())
		} else {
			c |= Code(r.Uint64() << 40)
		}
		all = append(all, question{c, Mode(r.Uint32()), Options{Format(r.IntN(2)), backspaces[r.IntN(len(backspaces))]}})
	}
	lines := make([]string, len(all))
	for i, q := range all {
		lines[i] = fmt.Sprintf("input %x %d %x %x", uint32(q.mode), q.o.Extended, uint64(q.o.Backspace), uint64(q.c))
	}
	chars := newTable()
	ask(t, reftest.Build(t, "key"), lines, func(i int) string {
		out, ok := Append(nil, all[i].c, all[i].mode, all[i].o, chars)
		return result(out, ok, "-1", "0")
	})
}

func TestAppendMouseAgreesWithC(t *testing.T) {
	t.Parallel()
	type question struct {
		m    MouseEvent
		x, y uint32
		mode Mode
	}
	r := rand.New(rand.NewPCG(7, 8))
	places := []uint32{0, 1, 93, 94, 95, 221, 222, 223, 255, 2013, 2014, 2015, 1 << 31, 1<<32 - 1, 1<<32 - 0x21}
	place := func() uint32 {
		if r.IntN(2) == 0 {
			return uint32(r.IntN(300))
		}
		return places[r.IntN(len(places))]
	}
	button := func() Buttons {
		switch r.IntN(10) {
		case 0:
			return Buttons(places[r.IntN(len(places))])
		case 1:
			return Buttons(r.Uint32())
		case 2:
			return MouseDrag | buttonRelease
		}
		return Buttons(r.IntN(256))
	}
	all := make([]question, 200000)
	lines := make([]string, len(all))
	for i := range all {
		q := &all[i]
		q.m = MouseEvent{B: button(), LastB: button(), SGRType: " Mm"[r.IntN(3)], SGRB: button()}
		q.x, q.y = place(), place()
		q.mode = Mode(r.Uint32()) & (AllMouseModes | ModeMouseSGR | ModeMouseUTF8)
		lines[i] = fmt.Sprintf("mouse %x %d %d %d %d %d %d", uint32(q.mode), q.m.B, q.m.LastB, q.m.SGRType, q.m.SGRB, q.x, q.y)
	}
	ask(t, reftest.Build(t, "key"), lines, func(i int) string {
		out, ok := AppendMouse(nil, &all[i].m, all[i].x, all[i].y, all[i].mode)
		return result(out, ok, "0", "1")
	})
}

func result(out []byte, ok bool, bad, good string) string {
	if ok {
		return good + " " + oracletest.Hex(string(out))
	}
	return bad + " " + oracletest.Hex(string(out))
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"C-M-a", "^a", "0x41", "é", "User5", "MouseDown1Pane", "KP*", "[NUL]", "\xf0\x9f\x98\x80"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		chars := newTable()
		c := Parse(s, chars)
		name := c.Text(chars, false)
		// A name stands for the same key again, but for a control character
		// that has no other name than C-?.
		if c == Unknown || c.Base() == 0x7f {
			return
		}
		again := Parse(name, chars)
		if again == c || again&^ImpliedMeta == c&^ImpliedMeta {
			return
		}
		// A character of ASCII from its number is packed, and its name is not.
		if c.IsUnicode() && len(chars.Unpack(uint32(c))) == 1 {
			return
		}
		// The short form ^a takes any byte.
		if len(s) == 2 && s[0] == '^' {
			return
		}
		t.Errorf("%q is %v with the name %q, which is %v", s, c, name, again)
	})
}
