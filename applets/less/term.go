package less

import (
	"runtime"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/terminfo"
)

// caps holds the strings of the terminal that less writes, from its
// terminfo entry.
type caps struct {
	ti, te string // enter and leave the screen of full-screen programs
	ks, ke string // enter and leave the mode of the keypad
	cup    string // move the cursor, with two parameters
	el     string // clear to the end of the line
	clear  string // clear the screen and go home
	home   string // go to the top left corner
	ri     string // scroll the screen down by one line
	cr     string // go to the left edge
	bel    string // ring the bell
	so, se string // enter and leave standout
	md     string // enter bold
	me     string // leave every attribute
	us, ue string // enter and leave underline
	// am and xenl say that the terminal wraps at the right margin, and
	// that it waits for the next character before it wraps.
	am, xenl bool
	// keys maps the sequences of the keys of the terminal to the names
	// of less: "up", "down", "right", "left", "home", "end", "pgup",
	// "pgdn".
	keys map[string]string
	ti2  *terminfo.Terminfo
}

// xterm holds the strings of xterm, for a terminfo entry that holds only
// the names and the colors of a terminal, as the database of the tests
// does.
var xterm = caps{
	ti: "\x1b[?1049h\x1b[22;0;0t", te: "\x1b[?1049l\x1b[23;0;0t",
	ks: "\x1b[?1h\x1b=", ke: "\x1b[?1l\x1b>",
	cup: "\x1b[%i%p1%d;%p2%dH", el: "\x1b[K", clear: "\x1b[H\x1b[2J",
	home: "\x1b[H", ri: "\x1bM", cr: "\r", bel: "\a",
	so: "\x1b[7m", se: "\x1b[27m", md: "\x1b[1m", me: "\x1b(B\x1b[m",
	us: "\x1b[4m", ue: "\x1b[24m",
	am: true, xenl: true,
	keys: map[string]string{
		"\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
		"\x1bOH": "home", "\x1bOF": "end", "\x1b[5~": "pgup", "\x1b[6~": "pgdn",
	},
}

// dumb holds the strings of a terminal that can only print.
var dumb = caps{cr: "\r", bel: "\a", am: true}

// loadCaps reads the terminfo entry of the terminal of TERM. An entry that
// holds no strings, such as the entries of the database of the tests,
// takes the strings of xterm when its name starts with xterm, and those of
// a dumb terminal otherwise.
//
// Windows, FreeBSD and NetBSD have no database that hail reads. So a terminal
// without an entry that acts as xterm takes the strings of xterm. less of C
// takes such a terminal as a dumb one.
func loadCaps(inv *applet.Invocation) *caps {
	term := inv.Env.Get("TERM")
	ti, err := tinfo.Load(inv, term)
	if err != nil {
		c := dumb
		if likeXterm(term, runtime.GOOS) {
			c = xterm
		}
		return &c
	}
	if len(ti.Strings) == 0 || (ti.Strings[terminfo.CursorAddress] == nil && ti.Strings[terminfo.ClrEol] == nil) {
		c := dumb
		if strings.HasPrefix(term, "xterm") {
			c = xterm
		}
		return &c
	}
	s := func(i int) string {
		if i < len(ti.Strings) {
			return string(ti.Strings[i])
		}
		return ""
	}
	b := func(i int) bool {
		return i < len(ti.Bools) && ti.Bools[i]
	}
	c := &caps{
		ti: s(terminfo.EnterCaMode), te: s(terminfo.ExitCaMode),
		ks: s(terminfo.KeypadXmit), ke: s(terminfo.KeypadLocal),
		cup: s(terminfo.CursorAddress), el: s(terminfo.ClrEol),
		clear: s(terminfo.ClearScreen), home: s(terminfo.CursorHome),
		ri: s(terminfo.ScrollReverse), cr: s(terminfo.CarriageReturn),
		bel: s(terminfo.Bell),
		so:  s(terminfo.EnterStandoutMode), se: s(terminfo.ExitStandoutMode),
		md: s(terminfo.EnterBoldMode), me: s(terminfo.ExitAttributeMode),
		us: s(terminfo.EnterUnderlineMode), ue: s(terminfo.ExitUnderlineMode),
		am: b(terminfo.AutoRightMargin), xenl: b(terminfo.EatNewlineGlitch),
		keys: map[string]string{},
		ti2:  ti,
	}
	if c.cr == "" {
		c.cr = "\r"
	}
	for _, f := range []*string{&c.ti, &c.te, &c.ks, &c.ke, &c.el, &c.clear, &c.home, &c.ri, &c.cr, &c.bel, &c.so, &c.se, &c.md, &c.me, &c.us, &c.ue} {
		*f = c.put(*f)
	}
	for i, name := range map[int]string{
		terminfo.KeyUp: "up", terminfo.KeyDown: "down", terminfo.KeyRight: "right",
		terminfo.KeyLeft: "left", terminfo.KeyHome: "home", terminfo.KeyEnd: "end",
		terminfo.KeyPpage: "pgup", terminfo.KeyNpage: "pgdn",
	} {
		if k := s(i); k != "" {
			c.keys[k] = name
		}
	}
	return c
}

// likeXterm reports whether the terminal term reads the sequences of xterm. The
// console of Windows does, and Windows does not set TERM (D115).
func likeXterm(term, system string) bool {
	return term == "" && system == "windows" ||
		slices.ContainsFunc([]string{"xterm", "screen", "tmux"}, func(name string) bool {
			return term == name || strings.HasPrefix(term, name+"-")
		})
}

// goTo returns the string that moves the cursor to the row row and the
// column col, from 0.
func (c *caps) goTo(row, col int) string {
	if c.cup == "" {
		return ""
	}
	return terminfo.Printf([]byte(c.cup), row, col)
}

// put returns the string s without its marks of padding.
func (c *caps) put(s string) string {
	if !strings.Contains(s, "$<") {
		return s
	}
	var b strings.Builder
	if c.ti2 != nil {
		_, _ = c.ti2.Puts(&b, s, 1, 0)
		return b.String()
	}
	return s
}
