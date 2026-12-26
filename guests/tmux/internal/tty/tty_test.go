package tty

import (
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/guests/tmux/internal/grid"
	"github.com/xo/hail/guests/tmux/internal/screen"
)

// xtermCaps is a small description, for the tests that need no database.
var xtermCaps = []string{
	"am=1", "AX=1", "bce=1", "colors=256", "clear=\x1b[H\x1b[J", "cup=\x1b[%i%p1%d;%p2%dH", "csr=\x1b[%i%p1%d;%p2%dr",
	"setaf=\x1b[3%p1%dm", "setab=\x1b[4%p1%dm", "sgr0=\x1b[m", "el=\x1b[K", "ed=\x1b[J", "kmous=\x1b[M", "home=\x1b[H",
	"cub1=\b", "cuf1=\x1b[C", "indn=\x1b[%p1%dS", "ri=\x1bM", "XT=1",
}

func (d *driver) openXterm(more ...string) {
	d.options = Options{EscapeTime: 10}
	d.t = New(Config{Host: d, Options: &d.options, Chars: d.chars, Erase: 0x7f, Now: func() time.Time { return d.clock.now }, After: d.clock.after},
		Features{UTF8: true})
	d.t.Resize(&WindowSize{Cols: 80, Rows: 24})
	if err := d.t.Open("xterm", append(more, xtermCaps...), ""); err != nil {
		panic(err)
	}
	d.events.Reset()
	d.t.out = nil
}

// TestPartial checks that a part of a sequence waits, and what the end of the
// time makes of it.
func TestPartial(t *testing.T) {
	t.Parallel()
	d := newDriver(1)
	d.openXterm()
	d.t.Input([]byte("\x1b[1;5"))
	if got := d.events.String(); got != "" || d.t.keyTimer == nil {
		t.Fatalf("a part of a key gave %q", got)
	}
	d.t.Input([]byte("A"))
	if got := d.events.String(); !strings.HasSuffix(got, ",1b5b313b3541;") || d.t.keyTimer != nil {
		t.Errorf("the whole key gave %q", got)
	}
	d.events.Reset()
	d.t.Input([]byte("\x1b"))
	d.t.keyTimer.(*testTimer).fn()
	if got := d.events.String(); !strings.HasPrefix(got, "K1b,") {
		t.Errorf("an escape alone gave %q", got)
	}
}

// TestInputLimit checks that an answer without an end takes no memory forever,
// and little time.
func TestInputLimit(t *testing.T) {
	t.Parallel()
	h := &quietHost{}
	d := newDriver(1)
	d.openXterm()
	d.t.host = h
	part := []byte(strings.Repeat("\x1b]52;c;", 1<<14))
	for range maxInput/len(part) + 2 {
		d.t.Input(part)
	}
	if n := len(d.t.in); n > maxInput {
		t.Errorf("%d bytes wait", n)
	}
	if h.keys == 0 {
		t.Error("no key arrived")
	}
}

// quietHost counts the keys.
type quietHost struct{ keys int }

func (*quietHost) Attached() bool                 { return true }
func (*quietHost) AwaitsReply() bool              { return false }
func (*quietHost) Redraw()                        {}
func (*quietHost) OutputReady()                   {}
func (*quietHost) Scrolled(*screen.Command, bool) {}
func (h *quietHost) Handle(e Event) {
	if _, ok := e.(KeyEvent); ok {
		h.keys++
	}
}

func FuzzInput(f *testing.F) {
	for _, s := range sequences {
		f.Add([]byte(s), 3)
	}
	f.Fuzz(func(t *testing.T, data []byte, part int) {
		d := newDriver(1)
		d.openXterm()
		h := &quietHost{}
		d.t.host = h
		d.t.QuerySize()
		d.t.QueryClipboard()
		part = max(part%16, 1)
		for len(data) > 0 {
			n := min(part, len(data))
			d.t.Input(data[:n])
			data = data[n:]
		}
		// Each end of the timer takes at least one byte.
		for range len(d.t.in) {
			if timer, ok := d.t.keyTimer.(*testTimer); ok {
				timer.fn()
			}
		}
		if len(d.t.in) != 0 {
			t.Errorf("%q waits without a timer", d.t.in)
		}
	})
}

// FuzzOverride reads an entry of terminal-overrides and uses its capabilities.
func FuzzOverride(f *testing.F) {
	f.Add("cup=\\E[%i%p1%d;%p2%dH:am@:colors=88:a::b=\\012")
	f.Add("Ms=\\E]52;%p1%s;%p2%s\\007:setaf=%?%p1%{8}%<%t%p1%d%e%;")
	f.Fuzz(func(_ *testing.T, s string) {
		o := &Options{Overrides: []string{"*:" + s}, Features: []string{"*:" + s}}
		term, err := NewTerm("xterm", xtermCaps, "", o, &Features{})
		if err != nil {
			return
		}
		for c := range NumCaps {
			term.Describe(c)
			term.Expand(c, 1)
			term.Expand(c, 1, 2)
			term.Expand(c, 1, 2, 3)
			term.Expand(c, "a")
			term.Expand(c, "a", "b")
		}
	})
}

// TestReplyKeys checks that an answer never becomes a key.
func TestReplyKeys(t *testing.T) {
	t.Parallel()
	d := newDriver(1)
	d.openXterm()
	d.t.SendRequests()
	d.t.Input([]byte("\x1b[?62;4;52c"))
	if got := d.events.String(); strings.Contains(got, "K") {
		t.Errorf("an answer gave the event %q", got)
	}
	if d.t.Flags&allRequests != allRequests || !d.t.term.HasFeature("clipboard") {
		t.Errorf("the flags are %x after the last answer", d.t.Flags)
	}
	d.t.Input([]byte("\x1b[?62;4;52c"))
	if got := d.events.String(); !strings.Contains(got, "K") {
		t.Errorf("a second answer gave %q", got)
	}
}

func TestParseColour(t *testing.T) {
	t.Parallel()
	d := newDriver(1)
	d.openXterm()
	for _, tt := range []struct {
		in    string
		which byte
		want  string
		ok    bool
	}{
		{"\x1b]10;rgb:ffff/0000/8080\x1b\\", Foreground, "#ff0080", true},
		{"\x1b]11;#010203\a", Background, "#010203", true},
		{"\x1b]12;#010203\a", 0, "", false},
		{"\x1b]11;nothing\a", 0, "", false},
		{"\x1b]11;#010203", 0, "", false},
		{"", 0, "", false},
	} {
		which, c, ok := d.t.ParseColour(tt.in)
		if ok != tt.ok || ok && (which != tt.which || c.String() != tt.want) {
			t.Errorf("ParseColour(%q) = %d, %v, %v", tt.in, which, c, ok)
		}
	}
}

// A floating pane can start above its window, with its cursor there. The client
// then shows the top of a window that is not higher than the terminal, and not a
// place billions of rows below it.
func TestViewAboveTheWindow(t *testing.T) {
	t.Parallel()
	d := newDriver(1)
	d.openXterm()
	d.t.UpdateView(Window{SX: 100, SY: 12, Cursor: &Point{X: 4, Y: -1}}, 1, 0)
	if want := (View{X: 0, Y: 0, SX: 80, SY: 23, Bigger: true}); d.t.View != want {
		t.Errorf("got %+v, want %+v", d.t.View, want)
	}
}

// A border has no link, and no table of links. The link of the cell before it
// ends there.
func TestLinkEndsAtABorder(t *testing.T) {
	t.Parallel()
	d := newDriver(1)
	d.openXterm("Hls=<%p1%s,%p2%s>")
	links := grid.NewLinkPool().NewLinks()
	c, border := grid.DefaultCell(), grid.DefaultCell()
	c.Link = links.Put("http://a", "")
	style := DefaultStyle()
	d.t.DrawCell(&c, &Style{Style: style.Style, Links: links})
	d.t.out = nil
	d.t.DrawCell(&border, &style)
	if got := string(d.t.out); !strings.HasPrefix(got, "<,>") {
		t.Errorf("got %q", got)
	}
}
