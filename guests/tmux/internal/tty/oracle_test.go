package tty

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/colour"
	"github.com/xo/hail/guests/tmux/internal/feature"
	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/key"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
	"github.com/xo/hail/guests/tmux/internal/screen"
	"github.com/xo/hail/guests/tmux/internal/termcap"
)

// terminals are the types that the tests compare.
var terminals = []string{
	"xterm-256color", "xterm", "xterm-direct", "screen", "screen-256color", "tmux", "tmux-256color", "linux",
	"vt100", "vt102", "vt220", "vt420", "ansi", "rxvt", "rxvt-256color", "putty", "st-256color",
	"foot", "alacritty", "kitty", "iterm2", "konsole", "cygwin", "sun", "wsvt25", "dumb", "vt52", "hp", "teraterm",
}

func shell(s string) string {
	if s == "" {
		return "-"
	}
	return hex.EncodeToString([]byte(s))
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// clock runs the timers when a test says so.
type clock struct{ now time.Time }

type testTimer struct {
	fn func()
	d  time.Duration
}

func (*testTimer) Stop() {}

func (c *clock) after(d time.Duration, fn func()) Timer { return &testTimer{fn: fn, d: d} }

// driver does the same operations on the port and on the program
// test/oracle/tty.c.
type driver struct {
	*rand.Rand
	clock  clock
	place  Place
	chars  *char.Table
	pool   *grid.Pool
	shared *screen.Shared

	t       *TTY
	options Options
	screen  *screen.Screen
	style   Style
	palette *colour.Palette
	events  strings.Builder
	redraw  bool
	raw     []byte

	detached, awaits bool
	lines, side      int
	hold             bool

	questions, answers []string
}

func newDriver(seed uint64) *driver {
	d := &driver{
		Rand: rand.New(rand.NewPCG(seed, 1)), clock: clock{time.Unix(1000000000, 0)},
		chars: char.NewTable(), palette: colour.NewPalette(), style: DefaultStyle(),
	}
	d.pool = grid.NewPool(d.chars, d.clock.now)
	d.shared = &screen.Shared{Pool: d.pool, Links: grid.NewLinkPool()}
	d.screen = d.shared.New(1, 1, 0)
	return d
}

func (d *driver) Attached() bool    { return !d.detached }
func (d *driver) AwaitsReply() bool { return d.awaits }
func (d *driver) Redraw()           { d.redraw = true }
func (d *driver) OutputReady()      {}
func (d *driver) event(format string, args ...any) {
	fmt.Fprintf(&d.events, format, args...)
}
func (d *driver) Scrolled(_ *screen.Command, failed bool) { d.event("S%d;", bit(failed)) }

func (d *driver) Handle(e Event) {
	switch e := e.(type) {
	case KeyEvent:
		m := &e.Mouse
		d.event("K%x,%d,%d,%d,%d,%d,%d,%d,%d,%s;", uint64(e.Key), m.X, m.Y, m.B, m.LastX, m.LastY, m.LastB,
			m.SGRType, m.SGRB, shell(string(e.Data)))
	case FocusEvent:
		d.event("F%d;", bit(e.In))
	case ClipboardEvent:
		d.event("C%d,%d,%s;", e.Clip, bit(e.Paste), shell(string(e.Data)))
	case PaletteEvent:
		d.event("P%d,%d;", e.Index, e.Colour)
	case BackgroundEvent:
		d.event("B;")
	case ColoursEvent:
		d.event("T;")
	case SizeEvent:
		d.event("Z%d,%d;", e.SX, e.SY)
	case PixelsEvent:
		d.event("X;")
	case ProgramStatusEvent:
		d.event("M;")
	}
}

// noImages reports the scrolls of a terminal without images.
type noImages struct{ d *driver }

func (noImages) Update() bool { return false }
func (noImages) MapCell(_ *grid.Grid, _, _ int, c *grid.Cell, _ *int) *grid.Cell {
	return c
}
func (noImages) HasAt(*grid.Grid, int, int) bool { return false }
func (i noImages) Scroll(x, y, sx, sy, n int) {
	i.d.event("I%d,%d,%d,%d,%d;", uint32(x), uint32(y), sx, sy, n)
}
func (noImages) SizeChanged() {}
func (noImages) Free(bool)    {}

// ask records an operation and the answer of the port.
func (d *driver) ask(answer string, format string, args ...any) {
	d.questions = append(d.questions, fmt.Sprintf(format, args...))
	d.answers = append(d.answers, answer)
}

// do records an operation on the terminal and its state after it.
func (d *driver) do(format string, args ...any) {
	if op, _, _ := strings.Cut(fmt.Sprintf(format, args...), " "); d.t.term == nil {
		switch op {
		case "screen", "link", "set", "clear", "wrap", "select", "style", "palette", "theme", "hold", "time", "options",
			"open":
		default:
			d.ask("closed", format, args...)
			return
		}
	}
	d.ask(d.state(), format, args...)
}

func look(c *grid.Cell) string {
	return fmt.Sprintf(" %x,%d,%d,%d,%d", uint16(c.Attr), c.FG, c.BG, c.US, c.Link)
}

func delay(t Timer) int64 {
	if t, ok := t.(*testTimer); ok && t != nil {
		return t.d.Milliseconds()
	}
	return -1
}

func (d *driver) state() string {
	t := d.t
	var s strings.Builder
	if d.hold {
		fmt.Fprintf(&s, "%d ", len(t.Output()))
	} else {
		fmt.Fprintf(&s, "%s ", shell(string(t.Output())))
		t.out, t.sent = nil, 0
	}
	fmt.Fprintf(&s, "%s ", shell(string(d.raw)))
	d.raw = nil
	if d.redraw {
		d.event("R;")
	}
	d.redraw = false
	if d.events.Len() == 0 {
		d.event("-")
	}
	s.WriteString(d.events.String())
	d.events.Reset()
	fmt.Fprintf(&s, " %x", uint32(t.Flags))
	if t.term != nil {
		fmt.Fprintf(&s, " %d,%d %d,%d %d,%d", int32(t.cx), int32(t.cy), int32(t.rupper), int32(t.rlower),
			int32(t.rleft), int32(t.rright))
		s.WriteString(look(&t.cell) + look(&t.last))
		fmt.Fprintf(&s, " %x %d,%d %d,%d,%d,%d %d,%d %d,%d,%d,%d", uint32(t.Mode), t.FG, t.BG, t.SX, t.SY, t.XPixel,
			t.YPixel, t.cursorStyle, t.cursorColour, delay(t.keyTimer), delay(t.startTimer), delay(t.clipboardTimer),
			delay(t.blockTimer))
		fmt.Fprintf(&s, " %d %x %x %x %d,%d", bit(t.BracketPaste), int32(t.Features.On), int32(t.Features.Off),
			uint32(t.term.flags), t.BytesWritten, t.BytesDiscarded)
		v := t.View
		fmt.Fprintf(&s, " %d,%d,%d,%d,%d", bit(v.Bigger), v.X, v.Y, v.SX, v.SY)
		fmt.Fprintf(&s, " %s", t.Type)
	}
	return s.String()
}

// setup is how a test opens a terminal.
type setup struct {
	name, colorterm string
	caps            []string
	sx, sy          int
	utf8            bool
	erase           byte
	options         Options
	features        string
}

func capsOf(_ testing.TB, name string) []string {
	caps, err := termcap.Read(name, os.Getenv)
	if err != nil {
		return nil // The terminal then has no clear.
	}
	return caps
}

func plainSetup(t testing.TB, name string) setup {
	return setup{
		name: name, caps: capsOf(t, name), sx: 80, sy: 24, utf8: true, erase: 0x7f,
		options: Options{EscapeTime: 10, ClearOnAttach: true, DefaultTerminal: "screen", FocusEvents: true},
	}
}

func (d *driver) open(s setup) {
	d.options = s.options
	var q strings.Builder
	o := &s.options
	fmt.Fprintf(&q, "open %s %s %d %d %d %d %d %d %d %d %d %s %s", shell(s.name), shell(s.colorterm), s.sx, s.sy,
		bit(s.utf8), s.erase, bit(o.ClearOnAttach), bit(o.ExtendedKeys), bit(o.FocusEvents), bit(o.DisableBackoff),
		o.EscapeTime, shell(o.DefaultTerminal), shell(s.features))
	for _, list := range [][]string{o.Overrides, o.Features} {
		fmt.Fprintf(&q, " %d", len(list))
		for i, e := range list {
			fmt.Fprintf(&q, " %d %s", i, shell(e))
		}
	}
	fmt.Fprintf(&q, " %d", len(o.UserKeys))
	for i := range key.MaxUser + 1 {
		if e, ok := o.UserKeys[i]; ok {
			fmt.Fprintf(&q, " %d %s", i, shell(e))
		}
	}
	fmt.Fprintf(&q, " %d", len(s.caps))
	for _, c := range s.caps {
		q.WriteString(" " + shell(c))
	}

	features := Features{UTF8: s.utf8}
	features.Parse(s.features, ",")
	d.t = New(Config{
		Host: d, Options: &d.options, Chars: d.chars, Erase: s.erase,
		Now: func() time.Time { return d.clock.now }, After: d.clock.after,
	}, features)
	d.t.Images = noImages{d}
	d.t.Resize(&WindowSize{Cols: s.sx, Rows: s.sy})
	if err := d.t.Open(s.name, s.caps, s.colorterm); err != nil {
		d.event("E%v;", err)
	}
	d.do("%s", q.String())
}

// compare asks the program the questions.
func (d *driver) compare(t *testing.T) {
	t.Helper()
	got := oracletest.Ask(t, tmuxtest.Build(t, "tty"), nil, d.questions)
	bad := 0
	for i, want := range got {
		if want == d.answers[i] {
			continue
		}
		q := d.questions[i]
		// A long answer shows only the place of the difference.
		at := 0
		if len(want) > 2000 {
			for at < min(len(want), len(d.answers[i])) && want[at] == d.answers[i][at] {
				at++
			}
			at = max(at-40, 0)
		}
		t.Errorf("operation %d\n %.300s\ngot  %.900s\nwant %.900s", i, q, show(d.answers[i][min(at, len(d.answers[i])):]), show(want[at:]))
		for j := max(0, i-4); j < i; j++ {
			t.Logf("before: %.200s\n   %.400s", d.questions[j], show(got[j]))
		}
		if bad++; bad == 2 {
			t.FailNow()
		}
	}
	t.Logf("%d operations", len(got))
}

// show makes the output in an answer easy to read.
func show(s string) string {
	first, rest, _ := strings.Cut(s, " ")
	if b, err := hex.DecodeString(first); err == nil && len(b) > 0 {
		first = strconv.Quote(string(b))
	}
	return first + " " + rest
}

func (d *driver) pick(list ...string) string { return list[d.IntN(len(list))] }

func TestTerm(t *testing.T) {
	t.Parallel()
	d := newDriver(1)
	var names []string
	for _, f := range feature.Set(-1).All() {
		names = append(names, f.Name)
	}
	names = append(names, "utf8", "nothing", "UTF8")
	overrides := []string{
		"xterm*:Tc", "*:smxx=\\E[9m", "screen*:sitm@", "*:colors=88", "*:colors=x", "*:U8=0", "linux:AX@",
		"*256col*:RGB", "vt*:cup=\\E[%i%p1%d;%p2%dH:am@", "*:Ms=\\E]52;%p1%s;%p2%s\\007", "*:Ms=\\E]52;c;%p1%s\\007",
		"*:acsc=", "*:acsc=``aaff", "*:clear=\\E[H\\E[J", "dumb:cup=\\E[%i%p1%d;%p2%dH:clear=\\E[2J", "*:Tc@", "*::x:RGB",
		"*:setrgbf=\\E[38;2;%p1%d;%p2%d;%p3%dm:setrgbb=x%p1%d", "*:XT", "*:Enmg=\\E[?69h:Clmg=\\E[s:Cmg=\\E[%i%p1%d;%p2%ds",
		"*:kf1=::a::", "*:nothing=1:bel=^G\\^\\072", "*:ncv=3", "*:indn@:ind@", "xterm*", ":", "", "*:", "[xv]*:kmous=\\E[M:=:@",
		"*:cup=\\u001b\\M-a\\M^b\\x41\\s\\n\\0\\012\\777\\q",
	}
	features := []string{
		"xterm*:RGB:clipboard", "*:256", "*:overline:usstyle", "*:hyperlinks:sixel", "*:margins:rectfill", "*:ignorefkeys",
		"*:sync:progressbar", "*:RGB@", "*:nothing:RGB", "tmux*:utf8:title@", "vt*:kittygraphics:mouse", "*:osc7:extkeys",
		"screen*:strikethrough:ccolour:cstyle", "*:programstatus:pointer", "*:focus:bpaste",
	}
	setups := make([]setup, 0, len(terminals))
	for _, name := range terminals {
		setups = append(setups, plainSetup(t, name))
	}
	for i := range 40 * len(terminals) {
		s := setups[i%len(terminals)]
		if i >= len(terminals) {
			s.colorterm = d.pick("", "", "truecolor", "24BIT", "x256color", "yes")
			s.options.DefaultTerminal = d.pick("screen", "tmux-256color", "screen-x", "screenx")
			s.options.ExtendedKeys, s.options.ClearOnAttach = d.IntN(2) == 0, d.IntN(2) == 0
			s.utf8 = d.IntN(2) == 0
			s.features = d.pick("", "", "RGB,utf8", "256,title@", "margins")
			for range d.IntN(5) {
				s.options.Overrides = append(s.options.Overrides, d.pick(overrides...))
			}
			for range d.IntN(4) {
				s.options.Features = append(s.options.Features, d.pick(features...))
			}
		}
		d.open(s)
		if d.t.term != nil {
			var b strings.Builder
			for c := range NumCaps {
				b.WriteString(d.t.term.Describe(c) + "|")
			}
			d.ask(b.String(), "describe")
			b.Reset()
			for c := range 256 {
				if s := d.t.ACS(byte(c)); s != "" {
					fmt.Fprintf(&b, "%d=%s;", c, s)
				}
			}
			d.ask(b.String(), "acs")
			b.Reset()
			for _, n := range names {
				b.WriteString(strconv.Itoa(bit(d.t.term.HasFeature(n))))
			}
			d.ask(b.String(), "present %s", strings.Join(names, " "))
		}
		d.t.SendRequests()
		d.do("requests")
		d.raw = d.t.Stop(s.sy)
		d.do("stop 0")
		d.t.Start()
		d.do("start")
	}
	d.compare(t)
}

// input gives the bytes to the terminal, in parts.
func (d *driver) input(s string) {
	for s != "" {
		n := len(s)
		if d.IntN(3) == 0 {
			n = 1 + d.IntN(n)
		}
		d.t.Input([]byte(s[:n]))
		d.do("input %s", shell(s[:n]))
		s = s[n:]
		if d.IntN(8) == 0 {
			d.fire(0)
		}
	}
}

// fire ends the time of a timer.
func (d *driver) fire(n int) {
	timers := []*Timer{&d.t.keyTimer, &d.t.startTimer, &d.t.clipboardTimer, &d.t.blockTimer}
	if timer, ok := (*timers[n]).(*testTimer); ok {
		timer.fn()
	}
	d.do("fire %d", n)
}

// sequences are parts of the input of a terminal. A # becomes a random number.
var sequences = []string{
	"\x1b]52;c;aGVsbG8=\a", "\x1b]52;;aGVsbG8=\x1b\\", "\x1b]52;cp;aGVs bG8=\a", "\x1b]52;c;\a", "\x1b]52;\a", "\x1b]52;c\a",
	"\x1b]52;c;aGVsbG8\a", "\x1b]52;c;a\x00Gs=\a", "\x1b]52;p;/+==\x1b\\", "\x1b]52;c;////\a", "\x1b]52;c;YW==\a", "\x1b]52;c;",
	"\x1b]52;c;YQ=\n=\t\a", "\x1b]52;c;YWI=x\a", "\x1b]52;\x1b\\",
	"\x1b]7501;?:version=1\x1b\\", "\x1b]7501;?\a", "\x1b]7501;?\x1b\\", "\x1b]7501;?x", "\x1b]7501;?\x1bx", "\x1b]7501;?:a\x1b[",
	"\x1b[?2026;#$y", "\x1b[?2026;2$y", "\x1b[?2026;0$y", "\x1b[?2026;5$y", "\x1b[?2026;1$x",
	"\x1b[?62;4;21;28;52c", "\x1b[?1;2c", "\x1b[?64;#;#c", "\x1b[?317;4c", "\x1b[?-195;+52; 28c", "\x1b[?62;4x;21c", "\x1b[?x", "\x1b[?c",
	"\x1b[?99999999999999999999;4c", "\x1b[?1;2;3;4;5;6;7;8;9;10;11;12;13;14;15;16;17;18;19;20;21;22;23;24;25;26;27;28;29;30;31;32;33;34;35c",
	"\x1b[>77;0;0c", "\x1b[>84;0;0c", "\x1b[>85;95;0c", "\x1b[>#;1;0c", "\x1b[>c", "\x1b[>1;1h",
	"\x1bP>|iTerm2 3.5\x1b\\", "\x1bP>|tmux 3.6\x1b\\", "\x1bP>|XTerm(390)\x1b\\", "\x1bP>|mintty 3\x1b\\", "\x1bP>|foot(1.2)\x1b\\",
	"\x1bP>|kitty(0.3)\x1b\\", "\x1bP>|WezTerm 2\x1b\\", "\x1bP>|ghostty 1\x1b\\", "\x1bP>|Rio 1\x1b\\", "\x1bP>|\x1b\\", "\x1bP>|a\\b\x1b\\", "\x1bP>x",
	"\x1b]10;rgb:ffff/0000/8080\x1b\\", "\x1b]11;rgb:00/00/00\a", "\x1b]11;#ffffff\a", "\x1b]10;red\a", "\x1b]11;nothing\a", "\x1b]11;\a",
	"\x1b]11;rgb:12/34/56\x1b\a", "\x1b]12;red\a", "\x1b]11;\x1b\\", "\x1b]10;cmy:0/1/0.5\x1b\\",
	"\x1b]4;#;rgb:12/34/56\a", "\x1b]4;1;red\x1b\\", "\x1b]4;;red\a", "\x1b]4;256;red\a", "\x1b]4; 3;red\a", "\x1b]4;4294967297;red\a", "\x1b]4;x;red\a",
	"\x1b]4;5;zzz\a", "\x1b]4;\a", "\x1b]4;5\a", "\x1b]4;-0;red;\a", "\x1b]4;99999999999999999999;blue\a", "\x1b]4;+7;blue\a",
	"\x1b[8;24;80t", "\x1b[8;#;#t", "\x1b[4;600;800t", "\x1b[4;#;#t", "\x1b[8;0;5t", "\x1b[8;10001;5t", "\x1b[8;24t", "\x1b[5;1;2t", "\x1b[8;24;80;5t",
	"\x1b[8;4294967296;99999999999999999999t", "\x1b[4;;5t",
	"\x1b_Gi=31;OK\x1b\\", "\x1b_Gi=31;ENOENT:x\x1b\\", "\x1b_Gi=31;\x1b\\", "\x1b_Gi=31;O\x1bK", "\x1b_Gi=31;\x01", "\x1b_Gi=32;OK\x1b\\", "\x1b_Gi=31;\xff",
	"\x1b[M !!", "\x1b[M\x20\x20\x20", "\x1b[M#$%", "\x1b[MCaa", "\x1b[M\xff\xff\xff", "\x1b[M\x1f!!", "\x1b[M`!!",
	"\x1b[<0;1;1M", "\x1b[<0;1;1m", "\x1b[<#;#;#M", "\x1b[<#;#;#m", "\x1b[<64;5;5m", "\x1b[<65;5;5M", "\x1b[<0;0;1M", "\x1b[<;;M", "\x1b[<0;1M", "\x1b[<0;4294967298;3M",
	"\x1b[<35;4;5M", "\x1b[<16;4;5M", "\x1b[<0;1;x",
	"\x1b[27;5;97~", "\x1b[27;#;#~", "\x1b[#;#u", "\x1b[97;5u", "\x1b[9;2u", "\x1b[9;6u", "\x1b[127;5u", "\x1b[65;2u", "\x1b[8364;2u", "\x1b[8364;5u",
	"\x1b[1114112;5u", "\x1b[55296;5u", "\x1b[97u", "\x1b[97;5;1u", "\x1b[13;2u", "\x1b[32;2u", "\x1b[27;5~", "\x1b[8;1u", "\x1b[97;0u", "\x1b[4294967393;9u",
	"\x1b[111111111111111111111111111111111111111111111111111111111111111;5u", "\x1b[11111111111111111111;11111111111111111111111111111111111111;5u",
	"\x1b[200~", "\x1b[201~", "\x1b[200~hello \x1b[A world\x1b[201~", "\x1b[200~\x1b]11;red\a\x1b[20", "\x1b[200~\x1b\x1b[201~",
	"\x1b[I", "\x1b[O", "\x1b\x1b[I", "\x1b[?997;1n", "\x1b[?997;2n", "\x1b\x1b[?997;1n",
	"\x1bOA", "\x1b[A", "\x1b[1;5A", "\x1b[1;#A", "\x1b\x1b[1;3D", "\x1b\x1b[A", "\x1bOP", "\x1b[3~", "\x1b[15~", "\x1b[3;5~", "\x1b[Z", "\x1b[H", "\x1b[1;2P", "\x1bOM", "\x1bO", "\x1b[",
	"\x1b", "\x1b\x1b", "\x1ba", "\x1b\x7f", "\x7f", "\b", "\x1b\b", "\x00", "\x1b\x00", "\x01", "\x1b\x01", "\t", "\r", "\n", "\x1b\r", "\x1c", "\x1f", "\x1b]", "\x1bP", "\x1b_",
	"abc", "\u00e9", "\u20ac", "\U0001f600", "\x1b\u00e9", "\xc3", "\xe2\x82", "\xff", "\x80", "\xc0\x80", "\xf4\x90\x80\x80", "\x1b\xe2", "\x1b\xff", "\u0301", "\xed\xa0\x80",
	"USERKEY", "USERKEYS", "USE", "\x1b[9999~", "x",
}

func (d *driver) sequence() string {
	s := sequences[d.IntN(len(sequences))]
	for strings.Contains(s, "#") && !strings.Contains(s, "]11;#") {
		n := []int{d.IntN(10), d.IntN(300), d.IntN(100000)}[d.IntN(3)]
		s = strings.Replace(s, "#", strconv.Itoa(n), 1)
	}
	if d.IntN(12) == 0 {
		b := []byte(s)
		b[d.IntN(len(b))] = byte(d.IntN(256))
		s = string(b)
	}
	return s
}

func TestInput(t *testing.T) {
	t.Parallel()
	d := newDriver(2)
	setups := make([]setup, 0, len(terminals))
	for _, name := range terminals {
		if s := plainSetup(t, name); len(s.caps) > 0 {
			setups = append(setups, s)
		}
	}
	for i := range 400 {
		s := setups[i%len(setups)]
		s.utf8 = d.IntN(4) != 0
		s.erase = []byte{0x7f, 8, 0, 'a'}[d.IntN(4)]
		s.options.EscapeTime = []int{0, 10, 500, 1234}[d.IntN(4)]
		s.options.ExtendedKeys = d.IntN(2) == 0
		s.options.UserKeys = map[int]string{}
		if d.IntN(2) == 0 {
			s.options.UserKeys = map[int]string{0: "USERKEY", 3: "USERKEYS", 7: "\x1b[9999~", 1000: "\x1bOAx", 5: "\x1b[1;5", 9: "\x1b[I"}
		}
		d.open(s)
		for range 100 {
			switch d.IntN(40) {
			case 0:
				d.t.SendRequests()
				d.do("requests")
			case 1:
				d.t.QuerySize()
				d.do("querysize")
			case 2:
				d.t.QueryClipboard()
				d.do("queryclipboard")
			case 3:
				d.t.Resize(&WindowSize{Cols: 80, Rows: 24})
				d.do("resize 0 80 24 0 0")
			case 4:
				n := d.IntN(8)
				d.clock.now = d.clock.now.Add(time.Duration(n) * time.Second)
				d.do("time %d", n)
			case 5:
				d.awaits, d.detached = d.IntN(2) == 0, d.IntN(4) == 0
				d.do("options 0 0 %d %d", bit(d.awaits), bit(!d.detached))
			case 6:
				d.fire(1 + d.IntN(3))
			case 7:
				force := d.IntN(2) == 0
				d.t.RepeatRequests(force)
				d.do("repeat %d", bit(force))
			default:
				s := d.sequence()
				for d.IntN(3) == 0 {
					s += d.sequence()
				}
				d.input(s)
			}
		}
		d.fire(0)
	}
	d.input("\x1b]7501;?:" + strings.Repeat("a", 4100) + "\a")
	d.fire(0)
	d.compare(t)
}

func (d *driver) colour() colour.Colour {
	switch d.IntN(8) {
	case 0:
		return colour.Colour(d.IntN(8))
	case 1:
		return colour.Colour(90 + d.IntN(8))
	case 2, 3:
		return colour.Flag256 | colour.Colour(d.IntN(256))
	case 4:
		return colour.RGB(uint8(d.Uint32()), uint8(d.Uint32()), uint8(d.Uint32()))
	case 5:
		return colour.FlagTheme | colour.Colour(d.IntN(colour.ThemeCount+1))
	case 6:
		return colour.Terminal
	}
	return colour.Default
}

// cell returns a cell and its form for the program.
func (d *driver) cell() (grid.Cell, string) {
	c := grid.DefaultCell()
	text, tab := string(rune(' '+d.IntN(95))), 0
	switch d.IntN(12) {
	case 0:
		text = d.pick("\u00e9", "\u0416", "\u2502", "\u2500", "\u2510", "\u00b7", "\u2588", "\u2563")
	case 1:
		text = d.pick("\u3042", "\U0001f600", "\uac00")
	case 2:
		text = " "
	case 3:
		tab = 1 + d.IntN(8)
	case 4:
		text = d.pick("q", "x", "~", "\x7f", "\x01")
	}
	if len(text) == 1 {
		c.Data = char.OneByte(text[0])
	} else {
		c.Data, _ = d.chars.Read(text)
	}
	if tab > 0 {
		c.SetTab(tab)
	}
	if d.IntN(3) == 0 {
		c.Attr = grid.Attr(1 << d.IntN(14))
		c.Attr |= grid.Attr(1 << d.IntN(14))
	}
	if d.IntN(10) == 0 {
		c.Attr |= grid.AttrCharset
	}
	extra := grid.CellFlags(0)
	if d.IntN(6) == 0 {
		extra = []grid.CellFlags{grid.FlagSelected, grid.FlagNoPalette, grid.FlagCleared, grid.FlagNoErase}[d.IntN(4)]
	}
	c.Flags |= extra
	if d.IntN(2) == 0 {
		c.FG = d.colour()
	}
	if d.IntN(3) == 0 {
		c.BG = d.colour()
	}
	if d.IntN(8) == 0 {
		c.US = d.colour()
	}
	if d.IntN(8) == 0 {
		c.Link = uint32(d.IntN(5))
	}
	return c, fmt.Sprintf("%d %s %d %d %d %d %d %d", tab, shell(text), uint16(c.Attr), extra, c.FG, c.BG, c.US, c.Link)
}

// newScreen makes a screen with random cells.
func (d *driver) newScreen(sx, sy int) {
	d.screen.Free()
	d.screen = d.shared.New(sx, sy, 0)
	d.do("screen %d %d", sx, sy)
	for i := range 3 {
		uri, id := fmt.Sprintf("http://x/%d", i), d.pick("", "a", "b")
		d.screen.Links.Put(uri, id)
		d.do("link %s %s", shell(uri), shell(id))
	}
	g := d.screen.Grid
	for range d.IntN(sx*sy/4 + 1) {
		d.setRun(g)
	}
	for range d.IntN(4) {
		x, y := d.IntN(sx), d.IntN(sy)
		nx, ny, bg := 1+d.IntN(sx-x), 1+d.IntN(sy-y), d.colour()
		g.Clear(x, y, nx, ny, bg)
		d.do("clear %d %d %d %d %d", x, y, nx, ny, bg)
	}
	if d.IntN(2) == 0 {
		y := d.IntN(sy)
		g.Line(y).Flags |= grid.LineWrapped
		d.do("wrap %d", y)
	}
	if d.IntN(2) == 0 {
		c, s := d.cell()
		d.screen.SetSelection(screen.Selection{EndX: 1000, EndY: 1000, Cell: c})
		d.do("select %s", s)
	}
}

// setRun stores some cells with one style.
func (d *driver) setRun(g *grid.Grid) {
	c, s := d.cell()
	x, y := d.IntN(g.SX), d.IntN(g.SY)
	for range 1 + d.IntN(8) {
		width := int(c.Data.Width)
		if x+width > g.SX {
			return
		}
		g.SetCell(x, y, &c)
		if c.Flags&grid.FlagTab == 0 {
			for i := 1; i < width; i++ {
				g.SetPadding(x+i, y, colour.Default)
			}
		}
		d.do("set %d %d %s", x, y, s)
		x += max(width, 1)
	}
}

func (d *driver) setStyle() {
	d.style = DefaultStyle()
	if d.IntN(2) == 0 {
		d.style.FG, d.style.BG = d.colour(), d.colour()
	}
	if d.IntN(4) == 0 {
		d.style.Dim = d.IntN(110)
	}
	if d.IntN(2) == 0 {
		d.style.Palette = d.palette
	}
	d.do("style %d %d %d %d", d.style.FG, d.style.BG, d.style.Dim, bit(d.style.Palette != nil))
	if d.IntN(2) == 0 {
		n, c := d.IntN(256), d.colour()
		d.palette.Set(n, c)
		d.do("palette %d %d", n, c)
	}
	if d.IntN(4) == 0 {
		d.t.Theme = colour.Theme(d.IntN(3))
		var s strings.Builder
		for i := range d.t.ThemeColours {
			d.t.ThemeColours[i] = d.colour()
			fmt.Fprintf(&s, " %d", d.t.ThemeColours[i])
		}
		d.do("theme %d%s", d.t.Theme, s.String())
	}
}

// commandNames has the name of each command in the order of screen.Op.
var commandNames = []string{
	"syncstart", "cell", "cells", "redrawline", "insertcharacter", "deletecharacter", "clearcharacter", "insertline",
	"deleteline", "reverseindex", "scrollup", "scrolldown", "clearendofscreen", "clearstartofscreen", "clearscreen",
	"alignmenttest", "setselection", "rawstring",
}

// paneHost is the host of a pane. It keeps a command, because only a pane makes
// one that can ask for a redraw.
type paneHost struct {
	screen.Host
	d    *driver
	last screen.Command
}

func (h *paneHost) Draw(c *screen.Command) { h.last = *c }
func (h *paneHost) Damage(_, y, _, n int)  { h.d.event("D%d,%d;", y, n) }
func (h *paneHost) Style() screen.Style    { return h.d.style.Style }
func (h *paneHost) AwaitsRedraw() bool     { return false }
func (h *paneHost) IsObscured() bool       { return false }
func (h *paneHost) IsActive() bool         { return true }

func (d *driver) command() {
	s := d.screen
	sx, sy := s.SX(), s.SY()
	h := &paneHost{d: d}
	w := screen.NewPane(s, h).Writer(nil)
	w.RawString([]byte("x"), false)
	cell, text := d.cell()
	c := h.last
	c.Op = screen.Op(d.IntN(len(commandNames)))
	c.Sync, c.Wrapped, c.Invalidate, c.Obscured = d.IntN(2) == 0, d.IntN(3) == 0, d.IntN(4) == 0, d.IntN(8) == 0
	c.Screen, c.SX, c.SY, c.X, c.Y = s, sx, sy, d.IntN(sx), d.IntN(sy)
	c.Upper, c.Lower, c.Background = 0, sy-1, colour.Default
	c.Cell, c.Clipboard, c.Style = &cell, d.pick("", "c", "p"), d.style.Style
	if d.IntN(2) == 0 {
		c.Upper = d.IntN(sy)
		c.Lower = c.Upper + d.IntN(sy-c.Upper)
	}
	if d.IntN(3) == 0 {
		c.Background = d.colour()
	}
	switch d.IntN(8) {
	case 0:
		c.X = sx
	case 1:
		c.X = 0
	}
	if d.IntN(3) == 0 {
		c.Y = c.Upper
	}
	left := max(sx-c.X, 1)
	c.N = min(1+d.IntN(5), left)
	c.Text = []byte("hello, world"[:1+d.IntN(min(12, left))])
	p := Place{X: d.place.X, Y: d.place.Y, Top: d.lines, Left: d.side}
	d.t.Draw(&c, p)
	flags := bit(c.Wrapped) | bit(c.Sync)<<3 | bit(c.Invalidate)<<5 | bit(c.Obscured)<<6
	d.do("cmd %s %d %d %d %d %d %d %d %d %d %d %d %s %s %s", commandNames[c.Op], flags, c.X, c.Y, c.Upper, c.Lower, c.N,
		c.Background, p.X, p.Y, p.Top, p.Left, text, shell(c.Clipboard), shell(string(c.Text)))
}

func (d *driver) view() {
	// The window has space for the pane. C tmux ends with an error when a pane is
	// larger than its window.
	d.place = Place{}
	if d.IntN(3) == 0 {
		d.place = Place{X: d.IntN(10), Y: d.IntN(5)}
	}
	w := Window{SX: d.screen.SX() + d.place.X, SY: d.screen.SY() + d.place.Y}
	if d.IntN(3) == 0 {
		w.SX, w.SY = w.SX+d.IntN(100), w.SY+d.IntN(30)
	}
	x, y, on, pan := d.IntN(w.SX+1), d.IntN(w.SY), d.IntN(4) != 0, d.IntN(4) == 0
	if on {
		w.Cursor = &Point{x, y}
	}
	px, py := d.IntN(100), d.IntN(40)
	if pan {
		w.Pan = &Point{px, py}
	}
	d.lines, d.side = d.IntN(min(3, d.t.SY)), min(d.IntN(3)*5, d.t.SX-1)
	d.do("options %d %d 0 1", d.lines, d.side)
	if d.t.UpdateView(w, d.lines, d.side) {
		d.redraw = true
	}
	if pan && d.t.View.Bigger {
		d.event("O%d,%d;", w.Pan.X, w.Pan.Y)
	}
	d.do("view %d %d %d %d %d %d %d %d", w.SX, w.SY, bit(on), x, y, bit(pan), px, py)
}

func (d *driver) setMode() {
	mode, use := screen.Mode(d.Uint32())&0x1fffff, d.IntN(3) != 0
	s := d.screen
	s.CursorStyle, s.DefaultCursorStyle = screen.CursorStyle(d.IntN(4)), screen.CursorStyle(d.IntN(4))
	s.CursorColour, s.DefaultCursorColour, s.DefaultMode = colour.None, colour.None, 0
	if d.IntN(3) == 0 {
		s.CursorColour = d.colour()
	}
	if d.IntN(3) == 0 {
		s.DefaultCursorColour = d.colour()
	}
	if d.IntN(2) == 0 {
		s.DefaultMode = screen.ModeCursorBlinking
	}
	arg := s
	if !use {
		arg = nil
	}
	d.t.UpdateMode(mode, arg)
	d.do("mode %d %d %d %d %d %d %d", mode, bit(use), s.CursorStyle, s.DefaultCursorStyle, s.CursorColour,
		s.DefaultCursorColour, s.DefaultMode)
}

// leaveMargin moves the cursor away from the last column. On a terminal that
// does not wrap, C tmux reads after the end of a text when it starts there.
func (d *driver) leaveMargin() {
	x, y := d.IntN(d.t.SX), d.IntN(d.t.SY)
	d.t.Cursor(x, y)
	d.do("cursor %d %d", x, y)
}

// step does one random operation that draws.
func (d *driver) step() {
	t, s := d.t, d.screen
	switch d.IntN(30) {
	case 0:
		d.setStyle()
	case 1:
		d.view()
	case 2:
		d.setMode()
	case 3:
		x, y := d.IntN(t.SX+2), d.IntN(t.SY)
		t.Cursor(x, y)
		d.do("cursor %d %d", x, y)
	case 4:
		t.Reset()
		d.do("reset")
	case 5:
		t.RegionOff()
		t.MarginOff()
		d.do("regionoff")
	case 6:
		t.SyncEnd()
		d.do("syncend")
	case 7:
		title := d.pick("a title", "", "x\u00e9")
		t.SetTitle(title)
		d.do("title %s", shell(title))
		t.SetPath(title)
		d.do("path %s", shell(title))
	case 8:
		shape := d.pick("pointer", "text", "a b", "", "x-Y_9", "a[")
		t.SetPointer(shape)
		d.do("pointer %s", shell(shape))
	case 9:
		t.ResetPointer()
		d.do("resetpointer")
	case 10:
		p := screen.Progress{State: screen.ProgressState(d.IntN(5)), Percent: d.IntN(101)}
		t.SetProgress(p)
		d.do("progress %d %d", p.State, p.Percent)
	case 11:
		app, message := d.pick("", "vim"), d.pick("", "hello")
		p := &ProgramStatus{State: d.pick("idle", "blocked"), Kind: d.pick("", "input")}
		has := d.IntN(8)
		if has&1 != 0 {
			p.App = &app
		}
		if has&2 != 0 {
			p.Message = &message
		}
		question := fmt.Sprintf("status %s %s %d %s %s", shell(p.State), shell(p.Kind), has, shell(app), shell(message))
		if has&4 != 0 {
			p = nil
		}
		t.SetProgramStatus(p)
		d.do("%s", question)
	case 12:
		n := d.IntN(5)
		if d.IntN(10) == 0 {
			n = d.IntN(1300)
		}
		if t.term.flags&feature.NoWrap != 0 {
			d.leaveMargin()
			n = min(n, t.SX)
		}
		t.PutSpaces(n)
		d.do("spaces %d", n)
	case 13, 14:
		if t.term.flags&feature.NoWrap != 0 {
			d.leaveMargin()
		}
		c, text := d.cell()
		t.DrawCell(&c, &Style{Style: d.style.Style, Links: s.Links})
		d.do("cell %s", text)
	case 15, 16, 17, 18:
		px, py := d.IntN(s.SX()), d.IntN(s.SY())
		n, x, y, own := 1+d.IntN(s.SX()), d.IntN(t.SX+1), d.IntN(t.SY), d.IntN(4) != 0
		if d.IntN(2) == 0 {
			px, x, n = 0, 0, s.SX()
		}
		var style *Style
		if own {
			style = &Style{Style: d.style.Style, Links: s.Links}
		}
		t.DrawLine(s, px, py, n, x, y, style)
		d.do("line %d %d %d %d %d %d", px, py, n, x, y, bit(own))
	default:
		d.command()
	}
}

func TestDraw(t *testing.T) {
	t.Parallel()
	setups := make([]setup, 0, len(terminals))
	for _, name := range terminals {
		if s := plainSetup(t, name); len(s.caps) > 0 {
			setups = append(setups, s)
		}
	}
	d := newDriver(3)
	for i := range 6 * len(setups) {
		s := setups[i%len(setups)]
		s.sx, s.sy = 5+d.IntN(80), 2+d.IntN(24)
		s.utf8 = d.IntN(3) != 0
		s.features = d.pick("", "", "RGB", "256", "margins", "rectfill,margins", "hyperlinks,usstyle,overline,sync",
			"cstyle,ccolour,pointer,progressbar,programstatus", "ecmasgr,strikethrough,title,osc7,clipboard")
		s.options.DefaultTerminal = d.pick("screen", "tmux-256color", "tmux-256color")
		if d.IntN(5) == 0 {
			s.options.Overrides = []string{d.pick("*:am@", "*:ncv=127", "*:AX@", "*:bce@", "*:setab@", "*:hpa@:vpa@", "*:Nobr", "*:indn@")}
		}
		d.open(s)
		if d.t.term == nil {
			continue // Such as dumb, which has no clear.
		}
		for range 3 {
			sx, sy := s.sx, s.sy
			if d.IntN(2) == 0 {
				sx, sy = 1+d.IntN(s.sx+20), 1+d.IntN(s.sy+4)
			}
			d.newScreen(sx, sy)
			d.view()
			d.setStyle()
			for range 80 {
				d.step()
			}
		}
	}
	d.compare(t)
}

// TestSlow compares a terminal that does not take its output, and one that
// stops, starts and changes its size.
func TestSlow(t *testing.T) {
	t.Parallel()
	s := plainSetup(t, "xterm-256color")
	s.sx, s.sy = 20, 5
	d := newDriver(4)
	for i := range 150 {
		s.options.DisableBackoff = i%10 == 9
		s.options.ClearOnAttach = i%3 != 0
		s.features = d.pick("sync", "programstatus,cstyle,ccolour,pointer", "margins,focus,extkeys")
		d.open(s)
		d.hold = true
		d.do("hold 1")
		d.newScreen(20, 5)
		d.view()
		for range 100 {
			switch d.IntN(12) {
			case 0, 1, 2:
				n := d.IntN(200)
				if d.IntN(4) == 0 {
					n = 100000
				}
				if d.t.waiting {
					d.t.Sent(min(n, len(d.t.Output())))
				}
				d.do("sent %d", n)
			case 3, 4:
				d.fire(3)
			case 5:
				d.t.RedrawDone()
				d.do("redrawn")
			case 6:
				if d.IntN(4) == 0 {
					ws := WindowSize{Cols: d.IntN(4) * 10, Rows: d.IntN(3) * 5, XPixel: d.IntN(2) * 200, YPixel: d.IntN(2) * 100}
					unknown := d.IntN(5) == 0
					if unknown {
						d.t.Resize(nil)
					} else {
						d.t.Resize(&ws)
					}
					d.do("resize %d %d %d %d %d", bit(unknown), ws.Cols, ws.Rows, ws.XPixel, ws.YPixel)
					// The other operations need the first size.
					d.t.Resize(&WindowSize{Cols: 20, Rows: 5})
					d.do("resize 0 20 5 0 0")
				}
			case 7:
				if d.IntN(4) == 0 {
					rows := 5
					if d.IntN(4) == 0 {
						rows = -1
					}
					d.raw = d.t.Stop(rows)
					d.do("stop %d", bit(rows < 0))
					d.t.Start()
					d.do("start")
				}
			case 8:
				text := strings.Repeat("x", d.IntN(400))
				d.t.Puts(text)
				d.t.Invalidate()
				d.do("text %s", shell(text))
			default:
				d.step()
			}
		}
		d.hold = false
		d.do("hold 0")
	}
	d.compare(t)
}

func TestExpand(t *testing.T) {
	t.Parallel()
	d := newDriver(5)
	params := func(kind int) ([]any, string) {
		// C ends the string at a character that is 256.
		a, b, c := d.IntN(200), d.IntN(10), d.IntN(256)
		switch kind {
		case 1:
			return []any{a}, fmt.Sprint(a)
		case 2:
			return []any{a, b}, fmt.Sprint(a, b)
		case 3:
			return []any{a, b, c}, fmt.Sprint(a, b, c)
		case 4:
			return []any{"some text"}, shell("some text")
		}
		return []any{"", "aGk="}, "- " + shell("aGk=")
	}
	ask := func(s string) {
		for kind := 1; kind <= 5; kind++ {
			p, args := params(kind)
			d.ask(shell(expand(s, p...))+" ", "expand %s %d %s", shell(s), kind, args)
		}
	}
	// Each string of the database is one that a user can have.
	for _, name := range terminals {
		for _, c := range capsOf(t, name) {
			if _, s, ok := strings.Cut(c, "="); ok && strings.Contains(s, "%") {
				ask(s)
			}
		}
	}
	for _, s := range []string{
		"", "%", "%%", "%i%d;%d", "%d", "%d;%d", "%s", "%p1%s;%p2%s", "%p1%d;%p1%d", "%p2%d", "%p3%d", "%i%p1%d", "a%", "%p", "%px", "%+",
		"%p1%:-5dx", "%p1%05d", "%p1%.3d", "%p1%x%p1%X%p1%o", "%p1%5.2s|", "%p1%l%d", "%p1%'a'%+%c", "%p1%{10}%/%d%p1%{10}%m%d",
	} {
		ask(s)
	}
	binary := []string{"+", "-", "*", "&", "|", "^", "=", "<", ">", "A", "O", "/", "m"}
	for range 3000 {
		var b strings.Builder
		if d.IntN(3) == 0 {
			b.WriteString("%i")
		}
		for range 1 + d.IntN(4) {
			value := func() string { return d.pick("%p1", "%p2", "%p3", "%{7}", "%'a'", "%{100}") }
			b.WriteString(d.pick("", ";", "\x1b[", "m"))
			switch d.IntN(4) {
			case 0:
				b.WriteString("%?" + value() + d.pick("%t", "%!%t") + value() + "%d" + d.pick("", "%ex", "%e"+value()+"%t1%ey") + "%;")
			case 1:
				b.WriteString(value() + value() + "%" + d.pick(binary...) + d.pick("%d", "%x", "%3d"))
			default:
				b.WriteString(value() + d.pick("%d", "%02d", "%x"))
			}
		}
		ask(b.String())
	}
	d.compare(t)
}

func TestUnvis(t *testing.T) {
	t.Parallel()
	d := newDriver(6)
	parts := []string{
		"\\", "\\\\", "\\n", "\\r", "\\b", "\\a", "\\v", "\\t", "\\f", "\\s", "\\E", "\\$", "\\M", "-", "^", "\\^", "\\M-", "\\M^", "?",
		"0", "1", "7", "8", "377", "\\012", "\\x41", "x", "\n", "\\\n", "a", "\u00e9", "\\0", "\\#", "%", "=",
	}
	for range 20000 {
		var b strings.Builder
		for range d.IntN(7) {
			b.WriteString(d.pick(parts...))
		}
		s, ok := unvis(b.String())
		answer := "0 "
		if ok {
			s, _, _ = strings.Cut(s, "\x00")
			answer = "1 " + shell(s) + " "
		}
		d.ask(answer, "unvis %s", shell(b.String()))
	}
	d.compare(t)
}

// TestCharacters compares the characters that a terminal without UTF-8 shows,
// and those of the borders.
func TestCharacters(t *testing.T) {
	t.Parallel()
	d := newDriver(7)
	var b strings.Builder
	for kind := 1; kind < 13; kind++ {
		for _, borders := range []Borders{DoubleBorders, HeavyBorders, RoundedBorders} {
			c := borders.Data(kind)
			b.WriteString(shell(c.String()))
		}
	}
	d.ask(b.String(), "borders")
	s := plainSetup(t, "vt100")
	s.utf8 = false
	d.open(s)
	for r := rune(0xa0); r < 0x2700; r++ {
		c := grid.DefaultCell()
		if data, ok := d.chars.FromRune(r); ok {
			c.Data = data
			d.t.DrawCell(&c, nil)
			d.do("cell 0 %s 0 0 8 8 8 0", shell(string(r)))
		}
	}
	d.compare(t)
}
