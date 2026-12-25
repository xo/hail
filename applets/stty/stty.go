// Package stty is the applet stty, which follows stty of GNU coreutils
// (D47, D51). It reads and changes the settings of a terminal through the
// part Terms of the host. The terminal is the standard input, or the file
// of -F.
package stty

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Stty is the applet stty.
var Stty = &applet.Command{Name: "stty", Run: run}

// options holds what the command line asks for.
type options struct {
	all, save bool
	device    string
	hasDevice bool
	// settings holds the arguments that are not flags, in order.
	settings []string
}

// errModes is the error of a setting beside -a or -g.
const errModes = "when specifying an output style, modes may not be set"

// run runs stty.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o, res, ok := scan(inv)
	if !ok {
		return res
	}
	if o.all && o.save {
		inv.Errorf("the options for verbose and stty-readable output styles are\nmutually exclusive")
		return applet.Exit(1)
	}
	counted := false
	for _, s := range o.settings {
		if s != "drain" && s != "-drain" {
			counted = true
		}
	}
	if (o.all || o.save) && counted {
		inv.Errorf(errModes)
		return applet.Exit(1)
	}
	if !validate(inv, o.settings) {
		return applet.Exit(1)
	}
	terms := inv.Host.Terms
	f, name := any(inv.Stdin), inv.QuoteFile("standard input")
	if o.hasDevice {
		name = inv.QuoteFile(o.device)
		file, err := inv.OpenFile(o.device, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
		if err != nil {
			inv.Errorf("%s: %s", name, applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer file.Close()
		f = file
	}
	if terms == nil {
		inv.Errorf("%s: %s", name, applet.ErrorText(syscall.ENOTTY))
		return applet.Exit(1)
	}
	t, err := terms.Attr(f)
	if err != nil {
		inv.Errorf("%s: %s", name, termError(err))
		return applet.Exit(1)
	}
	normalize(&t)
	out := bufio.NewWriter(inv.Stdout)
	st := &state{inv: inv, terms: terms, f: f, name: name, out: out}
	switch {
	case o.save:
		st.save(t)
	case o.all || !counted:
		st.display(t, o.all)
	default:
		if !st.apply(ctx, t, o.settings) {
			if err := out.Flush(); err != nil {
				return inv.WriteError(err)
			}
			return applet.Exit(1)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// termError returns the text of the error err of the part Terms. A
// platform where hail reads no terminal answers as for a file that is not a
// terminal.
func termError(err error) string {
	if errors.Is(err, errors.ErrUnsupported) {
		err = syscall.ENOTTY
	}
	return applet.ErrorText(err)
}

// longFlags holds the long flags of stty. Each starts with its own letter,
// so that every abbreviation is unique.
var longFlags = [...]string{"all", "save", "file", "help", "version"}

// scan reads the flags of the command line. stty reads them by hand,
// because a setting such as -echo looks like a flag: an argument that
// starts with "-" and holds a letter that is not a flag is a setting.
func scan(inv *applet.Invocation) (options, applet.Result, bool) {
	var o options
	args := inv.Args[1:]
	setDevice := func(d string) bool {
		if o.hasDevice {
			inv.Errorf("only one device may be specified")
			return false
		}
		o.device, o.hasDevice = d, true
		return true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if len(o.settings) == 0 {
				return o, applet.Result{}, true
			}
			o.settings = append(o.settings, a)
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			flag := ""
			for _, f := range longFlags {
				if name != "" && strings.HasPrefix(f, name) {
					flag = f
				}
			}
			switch {
			case flag == "" || hasVal && flag != "file":
				o.settings = append(o.settings, a)
			case flag == "help":
				return o, help(inv), false
			case flag == "version":
				inv.WriteVersion()
				return o, applet.Exit(0), false
			case flag == "all":
				o.all = true
			case flag == "save":
				o.save = true
			case hasVal:
				if !setDevice(val) {
					return o, applet.Exit(1), false
				}
			case i+1 < len(args):
				i++
				if !setDevice(args[i]) {
					return o, applet.Exit(1), false
				}
			default:
				o.settings = append(o.settings, a)
			}
		case len(a) > 1 && a[0] == '-':
		letters:
			for j := 1; j < len(a); j++ {
				switch a[j] {
				case 'a':
					o.all = true
				case 'g':
					o.save = true
				case 'F':
					d := a[j+1:]
					if d == "" {
						if i+1 >= len(args) {
							o.settings = append(o.settings, a)
							break letters
						}
						i++
						d = args[i]
					}
					if !setDevice(d) {
						return o, applet.Exit(1), false
					}
					break letters
				default:
					o.settings = append(o.settings, a)
					break letters
				}
			}
		default:
			o.settings = append(o.settings, a)
		}
	}
	return o, applet.Result{}, true
}

// help writes the help of stty, from the flags that ox knows.
func help(inv *applet.Invocation) applet.Result {
	sub := *inv
	sub.Args = []string{inv.Name(), "--help"}
	_, res, _ := sub.Parse(applet.Spec{
		Usage:    "print or change the settings of a terminal",
		Operands: "[SETTING]...",
		Flags: ox.Flags().
			Bool("all", "print every setting in a form that a person reads", ox.Short("a")).
			Bool("save", "print every setting in a form that stty reads back", ox.Short("g")).
			String("file", "use the terminal DEVICE in place of the standard input", ox.Short("F"), ox.Spec("DEVICE")),
	})
	return res
}

// argKind says what a setting takes after it.
type argKind int

const (
	argNone argKind = iota
	argChar
	argCount
	argSize
	argSpeed
	argLine
)

// special returns what the special setting name takes, and false when
// name is not a special setting.
func special(name string) (argKind, bool) {
	switch name {
	case "ispeed", "ospeed":
		return argSpeed, true
	case "rows", "cols", "columns":
		return argSize, true
	case "line":
		return argLine, true
	case "min", "time":
		return argCount, true
	case "size", "speed":
		return argNone, true
	}
	if findChar(name) != nil {
		return argChar, true
	}
	return argNone, false
}

// validate checks the settings before stty opens the terminal, as the
// reference does: the names, the arguments that are missing, and the
// numbers of control characters, speeds, min, time and line.
func validate(inv *applet.Invocation, settings []string) bool {
	for i := 0; i < len(settings); i++ {
		s := settings[i]
		name, off := strings.CutPrefix(s, "-")
		if m := findMode(name); m != nil {
			if off && m.marks&rev == 0 {
				return invalid(inv, s)
			}
			continue
		}
		if _, neg, ok := combo(name); ok {
			if off && neg == nil {
				return invalid(inv, s)
			}
			continue
		}
		if name == "drain" {
			continue
		}
		if k, ok := special(name); ok {
			if off {
				return invalid(inv, s)
			}
			if k == argNone {
				continue
			}
			if i+1 >= len(settings) {
				inv.Usage(1, "missing argument to %s", inv.Quote(s))
				return false
			}
			i++
			v := settings[i]
			switch k {
			case argChar:
				if _, ok := charValue(inv, v); !ok {
					return false
				}
			case argSpeed:
				if _, ok := parseSpeed(v); !ok {
					inv.Usage(1, "invalid %s %s", name, inv.Quote(v))
					return false
				}
			case argCount:
				if _, ok := number(inv, v, math.MaxUint8); !ok {
					return false
				}
			case argLine:
				if _, ok := lineValue(inv, v); !ok {
					return false
				}
			}
			continue
		}
		if off {
			return invalid(inv, s)
		}
		if _, ok := parseSpeed(s); ok {
			continue
		}
		if _, ok := parseSaved(s); ok {
			continue
		}
		return invalid(inv, s)
	}
	return true
}

// invalid writes the error of an argument that is not a setting.
func invalid(inv *applet.Invocation, s string) bool {
	inv.Usage(1, "invalid argument %s", inv.Quote(s))
	return false
}

// errRange is the text of a number past its limit.
const errRange = "Value too large for defined data type"

// parseUint reads an unsigned number as strtoul with the base 0 reads it:
// 0x for hexadecimal and 0 for octal, after blanks and a "+". It refuses a
// sign "-". tooBig is true when the number does not fit in 64 bits.
func parseUint(s string) (n uint64, tooBig, ok bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	s = strings.TrimPrefix(s, "+")
	base := 10
	switch {
	case len(s) > 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X'):
		base, s = 16, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, s = 8, s[1:]
	}
	if s == "" || s[0] == '+' || s[0] == '-' {
		return 0, false, false
	}
	n, err := strconv.ParseUint(s, base, 64)
	var ne *strconv.NumError
	if errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange) {
		return 0, true, true
	}
	return n, false, err == nil
}

// number reads a number up to limit, and writes the error of the
// reference for a bad one.
func number(inv *applet.Invocation, s string, limit uint64) (uint64, bool) {
	n, tooBig, ok := parseUint(s)
	switch {
	case !ok:
		inv.Errorf("invalid integer argument: %s", inv.Quote(s))
		return 0, false
	case tooBig || n > limit:
		inv.Errorf("invalid integer argument: %s: %s", inv.Quote(s), errRange)
		return 0, false
	}
	return n, true
}

// lineValue reads the number of a line discipline. A number past 255 gives
// a warning, and stty keeps its low byte, as the reference does.
func lineValue(inv *applet.Invocation, s string) (uint8, bool) {
	n, ok := number(inv, s, math.MaxUint64)
	if !ok {
		return 0, false
	}
	if n > math.MaxUint8 {
		inv.Errorf("invalid line discipline %s: %s", inv.Quote(s), errRange)
	}
	return uint8(n), true
}

// charValue reads the value of a control character: one character as it
// is, ^X for a control character, ^? for DEL, ^- or undef for none, or a
// number up to 255.
func charValue(inv *applet.Invocation, s string) (uint8, bool) {
	switch {
	case len(s) == 1:
		return s[0], true
	case s == "^-" || s == "undef":
		return 0, true
	case s == "^?":
		return 0x7f, true
	case len(s) == 2 && s[0] == '^':
		return s[1] & 0x1f, true
	}
	n, ok := number(inv, s, math.MaxUint8)
	return uint8(n), ok
}

// parseSpeed reads a speed in bits per second, as strtod reads it, rounded
// to the nearest whole number, with a half to the even one. exta and extb
// are 19200 and 38400.
func parseSpeed(s string) (uint32, bool) {
	switch s {
	case "exta":
		return 19200, true
	case "extb":
		return 38400, true
	}
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	s = strings.TrimPrefix(s, "+")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" && frac == "" || strings.Trim(whole+frac, "0123456789") != "" {
		return 0, false
	}
	whole = strings.TrimLeft(whole, "0")
	if len(whole) > 10 {
		return 0, false
	}
	n := uint64(0)
	if whole != "" {
		n, _ = strconv.ParseUint(whole, 10, 64)
	}
	if frac != "" {
		half := "5" + strings.Repeat("0", len(frac)-1)
		switch {
		case frac > half:
			n++
		case frac == half && n%2 == 1:
			n++
		}
	}
	if n > math.MaxUint32 {
		return 0, false
	}
	return uint32(n), true
}

// savedFields is the number of fields of the output of stty -g: the four
// flags and the 32 control characters of glibc.
const (
	savedChars  = 32
	savedFields = 4 + savedChars
)

// parseSaved reads the output of stty -g: the four flags and the 32
// control characters, in hexadecimal, between colons.
func parseSaved(s string) (applet.Termios, bool) {
	var t applet.Termios
	fields := strings.Split(s, ":")
	if len(fields) != savedFields {
		return t, false
	}
	for i, f := range fields {
		if len(f) > 2 && f[0] == '0' && (f[1] == 'x' || f[1] == 'X') {
			f = f[2:]
		}
		limit := 32
		if i >= 4 {
			limit = 8
		}
		if f == "" || f[0] == '+' || f[0] == '-' {
			return t, false
		}
		n, err := strconv.ParseUint(f, 16, limit)
		if err != nil {
			return t, false
		}
		switch {
		case i == 0:
			t.Iflag = uint32(n)
		case i == 1:
			t.Oflag = uint32(n)
		case i == 2:
			t.Cflag = uint32(n)
		case i == 3:
			t.Lflag = uint32(n)
		case i-4 < len(t.Cc):
			t.Cc[i-4] = uint8(n)
		}
	}
	return t, true
}

// state holds the terminal that stty reads and changes.
type state struct {
	inv   *applet.Invocation
	terms applet.Terminals
	f     any
	name  string
	out   *bufio.Writer
}

// save writes the settings t in the form that stty reads back.
func (st *state) save(t applet.Termios) {
	fmt.Fprintf(st.out, "%x:%x:%x:%x", t.Iflag, t.Oflag, t.Cflag, t.Lflag)
	for i := range savedChars {
		c := uint8(0)
		if i < len(t.Cc) {
			c = t.Cc[i]
		}
		fmt.Fprintf(st.out, ":%x", c)
	}
	st.out.WriteString("\n")
}

// apply changes the settings t by the settings settings, in order, and
// writes them to the terminal. It returns false after an error, which it
// wrote.
func (st *state) apply(ctx context.Context, t applet.Termios, settings []string) bool {
	inv := st.inv
	drain, changed := true, false
	ispeed, ospeed := inputSpeed(t), outputSpeed(t)
	for i := 0; i < len(settings); i++ {
		if ctx.Err() != nil {
			return false
		}
		s := settings[i]
		name, off := strings.CutPrefix(s, "-")
		if m := findMode(name); m != nil {
			m.set(&t, off)
			changed = true
			continue
		}
		if on, neg, ok := combo(name); ok {
			list := on
			if off {
				list = neg
			}
			for _, n := range list {
				n, o := strings.CutPrefix(n, "-")
				findMode(n).set(&t, o)
			}
			switch {
			case name == "sane":
				for _, c := range chars {
					t.Cc[c.index] = c.def
				}
				t.Cc[vmin], t.Cc[vtime] = 1, 0
			case name == "ek":
				t.Cc[verase], t.Cc[vkill] = 0x7f, 'U'&0x1f
			case name == "dec":
				t.Cc[vintr], t.Cc[verase], t.Cc[vkill] = 'C'&0x1f, 0x7f, 'U'&0x1f
			case !off && name == "raw" || off && name == "cooked":
				t.Cc[vmin], t.Cc[vtime] = 1, 0
			}
			changed = true
			continue
		}
		if name == "drain" {
			drain = !off
			continue
		}
		if k, ok := special(name); ok {
			var v string
			if k != argNone {
				i++
				v = settings[i]
			}
			switch {
			case k == argChar:
				c, _ := charValue(inv, v)
				t.Cc[findChar(name).index] = c
				changed = true
			case name == "min" || name == "time":
				n, _ := number(inv, v, math.MaxUint8)
				if name == "min" {
					t.Cc[vmin] = uint8(n)
				} else {
					t.Cc[vtime] = uint8(n)
				}
				changed = true
			case k == argLine:
				t.Line, _ = lineValue(inv, v)
				changed = true
			case k == argSpeed:
				sp, ok := parseSpeed(v)
				if !ok {
					inv.Usage(1, "invalid %s %s", name, inv.Quote(v))
					return false
				}
				if name == "ispeed" {
					ispeed = sp
				} else {
					ospeed = sp
				}
				changed = true
			case k == argSize:
				n, ok := number(inv, v, math.MaxInt32)
				if !ok {
					return false
				}
				ws, err := st.terms.Size(st.f)
				if err != nil {
					ws = applet.WinSize{}
				}
				if name == "rows" {
					ws.Rows = uint16(n)
				} else {
					ws.Cols = uint16(n)
				}
				if err := st.terms.SetSize(st.f, ws); err != nil {
					inv.Errorf("%s: %s", st.name, termError(err))
					return false
				}
			case name == "size":
				ws, err := st.terms.Size(st.f)
				if err != nil {
					inv.Errorf("%s: %s", st.name, termError(err))
					return false
				}
				fmt.Fprintf(st.out, "%d %d\n", ws.Rows, ws.Cols)
			case name == "speed":
				writeSpeed(st.out, ispeed, ospeed, false)
			}
			continue
		}
		if sp, ok := parseSpeed(s); ok {
			ispeed, ospeed = sp, sp
			changed = true
			continue
		}
		if saved, ok := parseSaved(s); ok {
			t.Iflag, t.Oflag, t.Cflag, t.Lflag = saved.Iflag, saved.Oflag, saved.Cflag, saved.Lflag
			t.Cc = saved.Cc
			ispeed, ospeed = inputSpeed(t), outputSpeed(t)
			changed = true
		}
	}
	if !changed {
		return true
	}
	setSpeeds(&t, ispeed, ospeed)
	when := applet.SetNow
	if drain {
		when = applet.SetDrain
	}
	if err := st.out.Flush(); err != nil {
		inv.WriteError(err)
		return false
	}
	if err := st.terms.SetAttr(st.f, when, t); err != nil {
		inv.Errorf("%s: %s", st.name, termError(err))
		return false
	}
	got, err := st.terms.Attr(st.f)
	if err != nil {
		inv.Errorf("%s: %s", st.name, termError(err))
		return false
	}
	normalize(&got)
	if !same(got, t) {
		inv.Errorf("%s: unable to perform all requested operations", st.name)
		return false
	}
	return true
}

// same reports whether the terminal holds the settings want.
func same(got, want applet.Termios) bool {
	return got.Iflag == want.Iflag && got.Oflag == want.Oflag && got.Cflag == want.Cflag &&
		got.Lflag == want.Lflag && got.Line == want.Line && got.Cc == want.Cc &&
		outputSpeed(got) == outputSpeed(want) && inputSpeed(got) == inputSpeed(want)
}

// codeSpeed returns the speed of the code c of the flags, or false when c
// is BOTHER or unknown.
func codeSpeed(c uint32) (uint32, bool) {
	for _, s := range speeds {
		if s.code == c {
			return s.speed, true
		}
	}
	return 0, false
}

// speedCode returns the code of the speed sp in the flags, or BOTHER when
// it has no code.
func speedCode(sp uint32) uint32 {
	for _, s := range speeds {
		if s.speed == sp {
			return s.code
		}
	}
	return bother
}

// outputSpeed returns the output speed of t.
func outputSpeed(t applet.Termios) uint32 {
	if sp, ok := codeSpeed(t.Cflag & cbaud); ok {
		return sp
	}
	return t.Ospeed
}

// inputSpeed returns the input speed of t. A code of 0 means the output
// speed.
func inputSpeed(t applet.Termios) uint32 {
	c := t.Cflag & cibaud >> ibshift
	if c == 0 {
		return outputSpeed(t)
	}
	if sp, ok := codeSpeed(c); ok {
		return sp
	}
	return t.Ispeed
}

// ibshift is the shift of the input speed in the flags.
const ibshift = 16

// setSpeeds puts the speeds ispeed and ospeed in t, as glibc does: the
// code of each speed, or BOTHER and the speed in Ispeed or Ospeed. An input
// speed of 0 is the output speed.
func setSpeeds(t *applet.Termios, ispeed, ospeed uint32) {
	if ispeed == 0 {
		ispeed = ospeed
	}
	t.Cflag = t.Cflag&^(cbaud|cibaud) | speedCode(ospeed) | speedCode(ispeed)<<ibshift
	t.Ispeed, t.Ospeed = ispeed, ospeed
}

// normalize puts the code of the input speed in the flags of t where they
// hold 0, which means the output speed, as tcgetattr of glibc does.
func normalize(t *applet.Termios) {
	setSpeeds(t, inputSpeed(*t), outputSpeed(*t))
}

// writeSpeed writes the speeds, as "stty speed" writes them, or as the
// first item of a listing when list is true.
func writeSpeed(w io.Writer, ispeed, ospeed uint32, list bool) string {
	var s string
	switch {
	case ispeed == ospeed && list:
		s = fmt.Sprintf("speed %d baud;", ospeed)
	case list:
		s = fmt.Sprintf("ispeed %d baud; ospeed %d baud;", ispeed, ospeed)
	case ispeed == ospeed:
		s = fmt.Sprintf("%d\n", ospeed)
	default:
		s = fmt.Sprintf("%d %d\n", ispeed, ospeed)
	}
	if w != nil {
		_, _ = io.WriteString(w, s)
	}
	return s
}
