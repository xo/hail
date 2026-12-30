// Package tabs is the applet tabs, which follows tabs of ncurses 6.6 (D47, D51,
// W325). It writes the strings of the terminfo entry of the terminal that clear
// the tab stops and set new ones. The package follows progs/tabs.c of ncurses,
// whose license is in LICENSE.ncurses.
package tabs

import (
	"bufio"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/ttyset"
	"github.com/xo/ox"
	"github.com/xo/terminfo"
)

// Tabs is the applet tabs.
var Tabs = &applet.Command{Name: "tabs", Run: run}

// maxMargin is the largest margin of +m that counts.
const maxMargin = 1 << 20

// options holds what the arguments ask for.
type options struct {
	// term is the type of the terminal.
	term string
	// debug prints a ruler with the tab stops, and dry writes nothing to the
	// terminal.
	debug, dry bool
	// list holds the tab stops, as in "1,9,17", or one interval, or "" for
	// the interval 8.
	list string
	// margin is the left margin, or -1.
	margin int
	// version is true after -V.
	version bool
	bad     bool
}

// The lists of the flags for the source of a language.
const (
	assembler  = "1,10,16,36,72"
	assembler2 = "1,10,16,40,72"
	cobol      = "1,8,12,16,20,55"
	cobol2     = "1,6,10,14,49"
	cobol3     = "1,6,10,14,18,22,26,30,34,38,42,46,50,54,58,62,67"
	fortran    = "1,7,11,15,19,23"
	pli        = "1,5,9,13,17,21,25,29,33,37,41,45,49,53,57,61"
	snobol     = "1,10,55"
	univac     = "1,12,20,44"
)

// run runs tabs.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	if i := slices.IndexFunc(inv.Args, func(s string) bool { return s == "--help" || s == "--version" }); i > 0 {
		inv.Args = []string{inv.Args[0], inv.Args[i]}
		_, res, _ := inv.Parse(helpSpec())
		return res
	}
	term := tinfo.Term(inv)
	if _, ok := inv.Env.Lookup("TERM"); !ok && term == "" {
		term = "ansi+tabs"
	}
	o := parse(inv.Args[min(1, len(inv.Args)):], term)
	switch {
	case o.version:
		inv.WriteVersion()
		return applet.Exit(0)
	case o.bad:
		return inv.Usage(1, "")
	}
	tty, closer, err := ttyset.Open(inv, false)
	if err != nil {
		return applet.Exit(1)
	}
	defer closer()
	ti, err := tinfo.Setup(inv, o.term, tty.Size())
	if err != nil {
		tinfo.WriteError(inv, o.term, err)
		return applet.Exit(1)
	}
	switch {
	case ti.Strings[terminfo.ClearAllTabs] == nil:
		inv.Errorf("terminal type '%s' cannot reset tabs", tinfo.Printable(o.term))
		return applet.Exit(1)
	case ti.Strings[terminfo.SetTab] == nil:
		inv.Errorf("terminal type '%s' cannot set tabs", tinfo.Printable(o.term))
		return applet.Exit(1)
	case !legal(inv, o.list):
		return applet.Exit(1)
	}
	if o.list == "" {
		o.list = "8"
	}
	w := &writer{Writer: bufio.NewWriter(inv.Stdout), ti: ti, baud: tty.Baud(), dry: o.dry, newline: "\n"}
	w.cols = ti.Nums[terminfo.Columns]
	if w.cols <= 0 {
		w.cols = 80
	}
	if o.margin > 0 {
		w.cols = max(w.cols-o.margin, 0)
	}
	if !o.dry && inv.IsTerminal(1) {
		if mode := ttyset.KeepCR(tty.Mode); mode != tty.Mode {
			_ = tty.Set(mode)
			defer tty.Set(tty.Mode) //nolint:errcheck // the terminal keeps its mode then
		}
		w.newline = "\r\n"
	}
	w.set(inv, o)
	if err := w.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// helpSpec returns the arguments for the help. tabs reads them itself, because
// some of its flags have two characters.
func helpSpec() applet.Spec {
	flag := func(short, usage string) (string, string, ox.Option, ox.Option) {
		return "x" + short, usage, ox.Short(short), ox.ShortOnly()
	}
	return applet.Spec{
		Usage:        "set the tab stops of the terminal",
		Operands:     "[+m[MARGIN]] [-INTERVAL | -a[2] | -c[2|3] | -f | -p | -s | -u | STOP[,STOP]...]",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool(flag("a", "set the stops for the assembler of S/370, and with -a2 for its second format")).
			Bool(flag("c", "set the stops for COBOL, and with -c2 and -c3 for its compact formats")).
			Bool(flag("d", "show a ruler with the stops that tabs asked for and the ones that the terminal has")).
			Bool(flag("f", "set the stops for FORTRAN")).
			Bool(flag("n", "change nothing on the terminal")).
			Bool(flag("p", "set the stops for PL/I")).
			Bool(flag("s", "set the stops for SNOBOL")).
			Bool(flag("u", "set the stops for the assembler of the UNIVAC 1100")).
			String("term", "use the terminal TYPE, not $TERM", ox.Short("T"), ox.ShortOnly(), ox.Spec("TYPE")),
	}
}

// parse reads the arguments args. term is the type of the terminal without -T.
func parse(args []string, term string) options {
	o := options{term: term, margin: -1}
	// joined holds the stops of the operands, and fromJoined is true when they
	// gave the list last.
	joined, fromJoined := "", false
	pick := func(list string) { o.list, fromJoined = list, false }
	for n := 0; n < len(args); n++ {
		arg := args[n]
		switch {
		case strings.HasPrefix(arg, "-"):
			for i := 1; i < len(arg); i++ {
				next := byte(0)
				if i+1 < len(arg) {
					next = arg[i+1]
				}
				switch c := arg[i]; {
				case c == 'a' && next == '2':
					pick(assembler2)
					i++
				case c == 'a':
					pick(assembler)
				case c == 'c' && next == '2':
					pick(cobol2)
					i++
				case c == 'c' && next == '3':
					pick(cobol3)
					i++
				case c == 'c':
					pick(cobol)
				case c == 'd':
					o.debug = true
				case c == 'f':
					pick(fortran)
				case c == 'n':
					o.dry = true
				case c == 'p':
					pick(pli)
				case c == 's':
					pick(snobol)
				case c == 'u':
					pick(univac)
				case c == 'T' && next != 0:
					o.term, i = arg[i+1:], len(arg)
				case c == 'T':
					if n++; n < len(args) {
						o.term = args[n]
					}
				case c == 'V':
					o.version = true
					return o
				case isDigit(c):
					end := i
					for end < len(arg) && (isDigit(arg[end]) || isSpace(arg[end]) || arg[end] == '+' || arg[end] == ',') {
						end++
					}
					pick(arg[i:end])
					i = end - 1
				default:
					o.bad = true
					return o
				}
			}
		case strings.HasPrefix(arg, "+m"):
			o.margin = 10
			if digits := arg[2:]; digits != "" {
				v, err := strconv.ParseUint(digits, 10, 64)
				if err != nil && strings.Trim(digits, "0123456789") != "" {
					o.bad = true
					return o
				}
				o.margin = int(min(v, maxMargin))
			}
		case arg == "+":
		default:
			// A list after one of the flags starts again.
			if !strings.HasPrefix(arg, "+") && !fromJoined {
				joined = ""
			}
			joined = join(joined, trim(arg))
			o.list, fromJoined = joined, true
		}
	}
	return o
}

// trim removes the blanks at the ends of the list s and after a comma, and
// changes each other blank to a comma.
func trim(s string) string {
	var out []byte
	last := byte(0)
	for i := range len(s) {
		c := s[i]
		switch {
		case isSpace(c):
			if last == 0 {
				continue
			}
			if isDigit(last) || last == ',' {
				c = ','
			}
		case c == ',':
		default:
			if last == ',' {
				out = append(out, ',')
			}
			out = append(out, c)
		}
		last = c
	}
	return string(out)
}

// join adds the list more to the list list.
func join(list, more string) string {
	switch {
	case more == "":
		return list
	case list == "" || strings.HasSuffix(list, ",") || strings.HasPrefix(more, ","):
		return list + more
	}
	return list + "," + more
}

// legal reports whether list is a list of numbers, and writes an error when it
// is not.
func legal(inv *applet.Invocation, list string) bool {
	if list == "" {
		return true
	}
	if strings.HasSuffix(list, ",") {
		inv.Errorf("trailing comma found '%s'", tinfo.Printable(list))
		return false
	}
	for i := range len(list) {
		if c := list[i]; !isDigit(c) && c != ',' && c != '+' {
			inv.Errorf("unexpected character found '%s'", tinfo.Printable(string([]byte{c})))
			return false
		}
	}
	return true
}

// decode returns the columns of the stops of list, from 1. A list of one number
// is an interval. It writes an error and returns nil when the stops do not rise.
func decode(inv *applet.Invocation, list string, cols, margin int) []int {
	margin = max(margin, 0)
	var stops []int
	value, prior := 0, 0
	for i := range len(list) {
		switch c := list[i]; {
		case isDigit(c):
			value = min(value*10+int(c-'0'), cols)
		case c == ',':
			stop := value + prior + margin
			if n := len(stops); n > 0 && stop <= stops[n-1] {
				inv.Errorf("tab-stops are not in increasing order: %d %d", value, stops[n-1])
				return nil
			}
			stops = append(stops, stop)
			value, prior = 0, 0
		case len(stops) > 0:
			prior = stops[len(stops)-1]
		}
	}
	if len(stops) == 0 && value > 0 {
		step := value
		value = 1
		for len(stops) < cols-1 {
			stops = append(stops, value+margin)
			value += step
		}
	}
	return append(stops, value+prior+margin)
}

// writer writes to the terminal.
type writer struct {
	*bufio.Writer

	ti *terminfo.Terminfo
	// cols is the number of columns, without the margin.
	cols, baud int
	dry        bool
	// newline ends a line of the ruler.
	newline string
}

// put writes the string str of the entry.
func (w *writer) put(str []byte, params ...any) {
	s := string(str)
	if len(params) > 0 {
		s = terminfo.Printf(str, params...)
	}
	_ = tinfo.Puts(w, w.ti, s, 1, w.baud)
}

// set clears the tab stops and sets those of o.
func (w *writer) set(inv *applet.Invocation, o options) {
	if clear := w.ti.Strings[terminfo.ClearAllTabs]; !w.dry {
		// The sequence of ANSI works in each column.
		if s := string(clear); s != "\x1b[3g" && s != "\x9b3g" && s != "3g" {
			w.WriteByte('\r')
		}
		w.put(clear)
	}
	margin := o.margin
	if margin >= 0 {
		w.WriteByte('\r')
		if margin > 0 && w.margin(0) {
			w.WriteByte('\r')
		}
		if w.margin(margin) {
			margin = -1
		}
	}
	stops := decode(inv, o.list, w.cols, margin)
	if stops != nil && !w.dry {
		w.stops(stops)
	}
	if o.debug {
		w.WriteString("tabs " + o.list + w.newline)
		if stops != nil {
			w.ruler(stops)
			w.show(stops)
		}
	}
}

// margin sets the left margin, or clears it when margin is 0. It reports
// whether the terminal can do so.
func (w *writer) margin(margin int) bool {
	str := w.ti.Strings
	if margin == 0 {
		if clear := str[terminfo.ClearMargins]; clear != nil {
			if !w.dry {
				w.put(clear)
			}
			return true
		}
		return false
	}
	// The strings count columns from 0.
	margin--
	left, right, both := str[terminfo.SetLeftMarginParm], str[terminfo.SetRightMarginParm], str[terminfo.SetLrMargin]
	switch {
	case str[terminfo.SetLeftMargin] == nil && left == nil && both == nil:
		return false
	case w.dry:
	case str[terminfo.SetLeftMargin] != nil:
		switch {
		case str[terminfo.ColumnAddress] != nil:
			w.put(str[terminfo.ColumnAddress], margin)
		case margin == 0:
		case str[terminfo.ParmRightCursor] != nil:
			w.put(str[terminfo.ParmRightCursor], margin)
		default:
			w.WriteString(strings.Repeat(" ", margin))
		}
		w.put(str[terminfo.SetLeftMargin])
	case left != nil && right != nil:
		w.put(left, margin)
	case left != nil:
		w.put(left, margin, w.cols)
	default:
		w.put(both, margin, w.cols)
	}
	return true
}

// stops moves the cursor to each stop, and sets it.
func (w *writer) stops(stops []int) {
	last := 1
	for i, stop := range stops {
		if stop <= 0 {
			break
		}
		if i == 0 {
			w.WriteByte('\r')
		}
		if last < stop {
			w.WriteString(strings.Repeat(" ", max(min(stop, w.cols)-last, 0)))
		}
		if stop > w.cols {
			break
		}
		w.put(w.ti.Strings[terminfo.SetTab])
		last = stop
	}
	w.WriteByte('\r')
}

// ruler prints the numbers of the columns, and below them a "*" at each stop.
func (w *writer) ruler(stops []int) {
	for n := 0; n < w.cols; n += 10 {
		c := byte(1 + n/10)
		if c < 10 {
			c += '0'
		} else {
			c += 'A' - 10
		}
		// ncurses goes on after Z with the next characters of ASCII. A
		// terminal of more than 350 columns gets a "+" there.
		if n >= 350 {
			c = '+'
		}
		part := "----+----" + string([]byte{c})
		w.WriteString(part[:min(w.cols-n, 10)])
	}
	w.WriteString(w.newline)
	marks := []byte(strings.Repeat("-", w.cols))
	for _, stop := range stops {
		if stop <= 0 {
			break
		}
		if stop <= w.cols {
			marks[stop-1] = '*'
		}
	}
	w.Write(marks)
	w.WriteString(w.newline)
}

// show writes a "*" at each stop of the terminal, to compare with the ruler, and
// a "+" at the stop after them.
func (w *writer) show(stops []int) {
	last := 0
	for _, stop := range stops {
		if last = stop; stop <= 0 || stop > w.cols {
			break
		}
		if stop == 1 {
			w.WriteByte('*')
		} else {
			w.WriteString("\t*")
		}
		last = 0
	}
	if last < w.cols {
		w.WriteString("\t+")
	}
	w.WriteString(w.newline)
}

// isDigit reports whether c is a digit of ASCII.
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// isSpace reports whether c is a blank of the locale C.
func isSpace(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}
