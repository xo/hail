package tinfo

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/terminfo"
)

// The errors of a terminal that Setup finds and that cannot show a screen, in
// the words of ncurses. Setup returns the entry with the last two.
var (
	ErrGeneric    = errors.New("I need something more specific")
	ErrNotGeneric = errors.New("terminal is not really generic")
	ErrHardcopy   = errors.New("I can't handle hardcopy terminals")
	// ErrName is the error of a name that is too long.
	ErrName = fmt.Errorf("TERM environment must be 1..%d characters", maxName)
)

// Size is the size of the window of a terminal, for Setup.
type Size struct {
	// Window is the size that the terminal gives. A terminal can give 0.
	Window applet.WinSize
	// Terminal is false when there is no terminal that can give a size.
	Terminal bool
	// NoEnv is true when LINES and COLUMNS do not count, as after -T of
	// tput.
	NoEnv bool
}

// maxEnvSize is the largest size that LINES and COLUMNS can give, as in
// ncurses.
const maxEnvSize = 512

// Setup finds the entry of the terminal name, and gives its numbers lines and
// cols the size of the terminal, as setupterm of ncurses does. The variables
// LINES and COLUMNS win over the size of the window, and that wins over the
// entry.
func Setup(inv *applet.Invocation, name string, size Size) (*terminfo.Terminfo, error) {
	if len(name) > maxName {
		return nil, ErrName
	}
	ti, err := Load(inv, name)
	if err != nil {
		return nil, err
	}
	commandCharacter(ti, inv.Env.Get("CC"))
	for _, d := range []struct {
		num      int
		window   uint16
		env      string
		fallback int
	}{
		{terminfo.Lines, size.Window.Rows, "LINES", 24},
		{terminfo.Columns, size.Window.Cols, "COLUMNS", 80},
	} {
		have, ok := ti.Nums[d.num]
		if !ok {
			have = -1
		}
		n := have
		if size.Terminal {
			n = int(int16(d.window))
		}
		if !size.NoEnv {
			if v, ok := envSize(inv.Env.Get(d.env)); ok {
				n = min(v, maxEnvSize)
			}
			if n <= 0 {
				n = have
			}
			if n <= 0 {
				n = d.fallback
			}
		}
		ti.Nums[d.num] = n
	}
	has := func(i int) bool { return ti.Strings[i] != nil }
	switch {
	case ti.Bools[terminfo.GenericType]:
		// An old database marks some terminals as generic by mistake.
		if (has(terminfo.CursorAddress) || has(terminfo.CursorDown) && has(terminfo.CursorHome)) && has(terminfo.ClearScreen) {
			return ti, ErrNotGeneric
		}
		return nil, ErrGeneric
	case ti.Bools[terminfo.HardCopy]:
		return ti, ErrHardcopy
	}
	return ti, nil
}

// envSize reads the size s of LINES or COLUMNS, in the notation of C. It
// reports false for a size that is not a number above 0.
func envSize(s string) (int, bool) {
	n, rest, ok := Strtol(s)
	if !ok || rest != "" || n <= 0 || n > 0x7fffffff {
		return 0, false
	}
	return int(n), true
}

// commandCharacter puts the character of the variable CC in the place of the
// command character of the entry, when the entry has one. CC is often the name
// of the compiler of C, so only one character counts.
func commandCharacter(ti *terminfo.Terminfo, cc string) {
	proto := ti.Strings[terminfo.CommandCharacter]
	if len(cc) != 1 || len(proto) == 0 {
		return
	}
	old := proto[0]
	for i, s := range ti.Strings {
		if len(s) > 0 {
			ti.Strings[i] = []byte(strings.ReplaceAll(string(s), string([]byte{old}), cc))
		}
	}
}

// Strtol reads the number at the start of s as strtol of C reads it with the
// base 0: decimal, 0x for hexadecimal, and 0 for octal. It returns the number,
// what follows it, and whether s starts with a number.
func Strtol(s string) (n int64, rest string, ok bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if t != "" && (t[0] == '-' || t[0] == '+') {
		neg, t = t[0] == '-', t[1:]
	}
	base := 10
	switch {
	case len(t) > 2 && t[0] == '0' && t[1]|0x20 == 'x' && digit(t[2]) < 16:
		base, t = 16, t[2:]
	case t != "" && t[0] == '0':
		base = 8
	}
	i := 0
	for i < len(t) && digit(t[i]) < base {
		i++
	}
	if i == 0 {
		return 0, s, false
	}
	digits := t[:i]
	if neg {
		digits = "-" + digits
	}
	// A number out of range is the nearest one, as in C.
	n, _ = strconv.ParseInt(digits, base, 64)
	return n, t[i:], true
}

// digit returns the value of the digit c, or 99.
func digit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'z':
		return int(c|0x20-'a') + 10
	}
	return 99
}

// Puts writes the string s of the terminal ti to w, as tputs of ncurses does
// in a program that has no screen: it writes each padding that s asks for, also
// for a terminal with the flag xon. baud is the speed of the terminal, or 0 for
// none, as on a pipe, which gets no padding. lines is the count of lines that s
// changes.
func Puts(w io.Writer, ti *terminfo.Terminfo, s string, lines, baud int) error {
	return puts(w, ti, s, lines, baud, false)
}

// Putp writes the string s as putp of ncurses does in a program that has no
// screen. Unlike Puts, it writes only the padding with a "/", such as $<100/>.
func Putp(w io.Writer, ti *terminfo.Terminfo, s string, baud int) error {
	return puts(w, ti, s, 1, baud, true)
}

func puts(w io.Writer, ti *terminfo.Terminfo, s string, lines, baud int, mandatory bool) error {
	if !strings.Contains(s, "$<") {
		_, err := io.WriteString(w, s)
		return err //nolint:wrapcheck // the error of the output, as it is
	}
	// With xon, Puts of the module writes only the mandatory padding. Without
	// it, and with a least speed that every speed passes, it writes all. It
	// always pads the strings bel and flash, so it does not get them.
	pad := &terminfo.Terminfo{
		Bools:   map[int]bool{terminfo.XonXoff: mandatory, terminfo.NoPadChar: ti.Bools[terminfo.NoPadChar]},
		Nums:    map[int]int{terminfo.PaddingBaudRate: -1},
		Strings: map[int][]byte{terminfo.PadChar: ti.Strings[terminfo.PadChar]},
	}
	_, err := pad.Puts(w, s, lines, baud)
	return err //nolint:wrapcheck // as above
}

// WriteError writes the message of ncurses for the error err of Setup, for the
// terminal name.
func WriteError(inv *applet.Invocation, name string, err error) {
	if errors.Is(err, ErrName) {
		_, _ = fmt.Fprintf(inv.Stderr, "%s.\n", err)
		return
	}
	_, _ = fmt.Fprintf(inv.Stderr, "'%s': %s.\n", Printable(name), err)
}

// Printable returns s with a "?" for each control character, so that the name of
// a terminal or of a capability cannot change the terminal that shows a message
// (D82).
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 || r == 0xfffd {
			return '?'
		}
		return r
	}, s)
}
