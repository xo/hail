package pr

import (
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// The suffixes of the messages for a bad number.
const (
	tooLarge   = ": Value too large for defined data type"
	outOfRange = ": Numerical result out of range"
)

// parseInt reads all of s as a decimal integer, after white space and an
// optional sign. It returns the value, and "", tooLarge for one that does
// not fit in an int, or "bad" for one that is not a number.
func parseInt(s string) (int, string) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" {
		return 0, "bad"
	}
	neg := false
	if t[0] == '+' || t[0] == '-' {
		neg = t[0] == '-'
		t = t[1:]
	}
	if t == "" {
		return 0, "bad"
	}
	var v int64
	over := false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if c < '0' || c > '9' {
			return 0, "bad"
		}
		if v > (math.MaxInt32-int64(c-'0'))/10 {
			over = true
			continue
		}
		v = v*10 + int64(c-'0')
	}
	if over {
		return 0, tooLarge
	}
	if neg {
		v = -v
	}
	return int(v), ""
}

// positive reads the value of a flag that must be a number above 0, and
// writes the message of the reference, which starts with what, for a bad
// one.
func positive(inv *applet.Invocation, what, s string) (int, error) {
	v, msg := parseInt(s)
	switch {
	case msg == "bad":
		inv.Errorf("%s: %s", what, inv.Quote(s))
	case msg != "":
		inv.Errorf("%s: %s%s", what, inv.Quote(s), msg)
	case v <= 0:
		inv.Errorf("%s: %s%s", what, inv.Quote(s), outOfRange)
	default:
		return v, nil
	}
	return 0, &applet.Stop{Status: 1}
}

// tabArg reads the value of -e, -i and -n: an optional character that is
// not a digit, then an optional number above 0. def and defWidth are the
// values that the flag had before, which stay where the value leaves them
// out.
func tabArg(inv *applet.Invocation, flag, s string, def byte, defWidth int) (byte, int, error) {
	c, width := def, defWidth
	rest := s
	if rest != "" && (rest[0] < '0' || rest[0] > '9') {
		c = rest[0]
		rest = rest[1:]
	}
	if rest != "" {
		v, msg := parseInt(rest)
		if rest[0] == '+' || rest[0] == '-' || isSpaceByte(rest[0]) {
			msg = "bad"
		}
		switch {
		case msg == tooLarge:
			inv.Errorf("%s extra characters or invalid number in the argument: %s%s", inv.QuoteAlways(flag), inv.Quote(rest), tooLarge)
			return 0, 0, &applet.Stop{Status: 1, Usage: true}
		case msg != "" || v <= 0:
			inv.Errorf("%s extra characters or invalid number in the argument: %s", inv.QuoteAlways(flag), inv.Quote(rest))
			return 0, 0, &applet.Stop{Status: 1, Usage: true}
		}
		width = v
	}
	return c, width, nil
}

// isSpaceByte reports whether c is white space in the C locale.
func isSpaceByte(c byte) bool {
	return c == ' ' || c >= '\t' && c <= '\r'
}

// flags returns the flags of pr, which set o.
func flags(inv *applet.Invocation, o *options) *ox.FlagSet {
	columns := func(s string) error {
		v, err := positive(inv, "invalid number of columns", s)
		if err == nil {
			o.columns, o.columnsSet = v, true
		}
		return err
	}
	length := func(s string) error {
		v, err := positive(inv, "'-l PAGE_LENGTH' invalid number of lines", s)
		o.length = v
		return err
	}
	width := func(s string) error {
		v, err := positive(inv, "'-w PAGE_WIDTH' invalid number of characters", s)
		o.width, o.widthSet, o.cut = v, true, false
		return err
	}
	pageWidth := func(s string) error {
		v, err := positive(inv, "'-W PAGE_WIDTH' invalid number of characters", s)
		o.pageWidth, o.pageWidthSet, o.cut = v, true, true
		return err
	}
	indent := func(s string) error {
		v, msg := parseInt(s)
		switch {
		case msg == "bad":
			inv.Errorf("'-o MARGIN' invalid line offset: %s", inv.Quote(s))
		case msg != "" || v < 0:
			inv.Errorf("'-o MARGIN' invalid line offset: %s%s", inv.Quote(s), tooLarge)
		default:
			o.indent = v
			return nil
		}
		return &applet.Stop{Status: 1}
	}
	firstLine := func(s string) error {
		v, msg := parseInt(s)
		switch {
		case msg == "bad":
			inv.Errorf("'-N NUMBER' invalid starting line number: %s", inv.Quote(s))
		case msg != "":
			inv.Errorf("'-N NUMBER' invalid starting line number: %s%s", inv.Quote(s), msg)
		default:
			o.firstLine, o.firstLineSet = v, true
			return nil
		}
		return &applet.Stop{Status: 1}
	}
	expand := func(s string) error {
		c, w, err := tabArg(inv, "-e", s, o.expand.char, o.expand.width)
		o.expand = tabSpec{set: true, char: c, width: w}
		return err
	}
	outTabs := func(s string) error {
		c, w, err := tabArg(inv, "-i", s, o.outTabs.char, o.outTabs.width)
		o.outTabs = tabSpec{set: true, char: c, width: w}
		return err
	}
	number := func(s string) error {
		c, w, err := tabArg(inv, "-n", s, o.numSep, o.numDigits)
		o.number, o.numSep, o.numDigits = true, c, w
		return err
	}
	separator := func(s string) {
		o.sepChar = true
		o.sepCharValue = ""
		if s != "" {
			o.sepCharValue = s[:1]
		}
	}
	sepString := func(s string) {
		o.sepString, o.sepStringSet = s, true
	}
	pages := func(s string) error {
		first, last, kind := parsePages(s)
		switch kind {
		case pagesSyntax:
			inv.Errorf("invalid --pages argument %s", inv.Quote(s))
			return &applet.Stop{Status: 1}
		case pagesRange:
			inv.Errorf("invalid page range %s", inv.Quote(s))
			return &applet.Stop{Status: 1}
		}
		o.firstPage, o.lastPage, o.pagesSet = first, last, true
		return nil
	}
	return ox.Flags().
		Var("pages", "write from page FIRST_PAGE, and stop after page LAST_PAGE", ox.HookT,
			ox.Default(pages), ox.Spec("FIRST_PAGE[:LAST_PAGE]")).
		Var("columns", "set the text in COLS columns, down each column unless -a is given", ox.HookT,
			ox.Default(columns), ox.Spec("COLS")).
		Bool("across", "fill the columns across, a row at a time", ox.Short("a"), ox.Bind(&o.across)).
		Bool("show-control-chars", "write control characters as ^G and other bytes as \\ooo", ox.Short("c"), ox.Bind(&o.showCtl)).
		Bool("double-space", "write an empty line after each line", ox.Short("d"), ox.Bind(&o.double)).
		String("date-format", "write the date of the header in FORMAT", ox.Short("D"), ox.Spec("FORMAT"), ox.Bind(&o.dateFormat)).
		Var("expand-tabs", "expand each input CHAR, a tab by default, to stops WIDTH apart, 8 by default", ox.HookT,
			ox.Default(expand), ox.Short("e"), ox.NoArg(true, ""), ox.OptionalValue("CHAR[WIDTH]"), ox.Spec("CHAR[WIDTH]")).
		Bool("form-feed", "end each page with a form feed, not with empty lines", ox.Short("F"), ox.Bind(&o.formFeed)).
		Bool("f", "the same as -F", ox.Short("f"), ox.ShortOnly(), ox.Bind(&o.formFeed)).
		String("header", "put HEADER in the middle of the header, not the name of the file", ox.Short("h"), ox.Spec("HEADER"),
			ox.BindSet(&o.header, &o.headerSet)).
		Var("output-tabs", "write runs of spaces as CHAR, a tab by default, at stops WIDTH apart", ox.HookT,
			ox.Default(outTabs), ox.Short("i"), ox.NoArg(true, ""), ox.OptionalValue("CHAR[WIDTH]"), ox.Spec("CHAR[WIDTH]")).
		Bool("join-lines", "write whole lines in the columns, without padding or a cut", ox.Short("J"), ox.Bind(&o.join)).
		Var("length", "make each page PAGE_LENGTH lines long, 66 by default", ox.HookT,
			ox.Default(length), ox.Short("l"), ox.Spec("PAGE_LENGTH")).
		Bool("merge", "write the files side by side, one in each column", ox.Short("m"), ox.Bind(&o.merge)).
		Var("number-lines", "number the lines with DIGITS digits, 5 by default, then SEP, a tab by default", ox.HookT,
			ox.Default(number), ox.Short("n"), ox.NoArg(true, ""), ox.OptionalValue("SEP[DIGITS]"), ox.Spec("SEP[DIGITS]")).
		Var("first-line-number", "number the first line of the first page that pr writes NUMBER", ox.HookT,
			ox.Default(firstLine), ox.Short("N"), ox.Spec("NUMBER")).
		Var("indent", "put MARGIN spaces before each line", ox.HookT,
			ox.Default(indent), ox.Short("o"), ox.Spec("MARGIN")).
		Bool("no-file-warnings", "write no message for a file that pr cannot open", ox.Short("r"), ox.Bind(&o.noWarn)).
		Var("separator", "put the character CHAR between columns, and do not pad them", ox.HookT,
			ox.Default(separator), ox.Short("s"), ox.NoArg(true, ""), ox.OptionalValue("CHAR"), ox.Spec("CHAR")).
		Var("sep-string", "put STRING between columns", ox.HookT,
			ox.Default(sepString), ox.Short("S"), ox.NoArg(true, ""), ox.OptionalValue("STRING"), ox.Spec("STRING")).
		Bool("omit-header", "write no header and no trailer", ox.Short("t"), ox.Bind(&o.omitHeader)).
		Bool("omit-pagination", "write no header and no trailer, and drop the form feeds of the input", ox.Short("T"), ox.Bind(&o.omitPaging)).
		Bool("show-nonprinting", "write each byte that does not print as \\ooo", ox.Short("v"), ox.Bind(&o.showOctal)).
		Var("width", "make lines in columns PAGE_WIDTH characters wide, 72 by default", ox.HookT,
			ox.Default(width), ox.Short("w"), ox.Spec("PAGE_WIDTH")).
		Var("page-width", "make every line PAGE_WIDTH characters wide, and cut what is longer", ox.HookT,
			ox.Default(pageWidth), ox.Short("W"), ox.Spec("PAGE_WIDTH"))
}

// The kinds of errors of parsePages.
const (
	pagesOK = iota
	pagesSyntax
	pagesRange
)

// parsePages reads FIRST[:LAST]. A part that is not a number is a fault of
// syntax. A page 0, a last page before the first or more after the first
// number is a fault of range.
func parsePages(s string) (first, last, kind int) {
	num := func(t string) (int, string, bool) {
		i := 0
		for i < len(t) && isSpaceByte(t[i]) {
			i++
		}
		j := i
		for j < len(t) && t[j] >= '0' && t[j] <= '9' {
			j++
		}
		if j == i {
			return 0, t, false
		}
		v, err := strconv.Atoi(t[i:j])
		if err != nil {
			v = math.MaxInt32
		}
		return v, t[j:], true
	}
	first, rest, ok := num(s)
	if !ok {
		return 0, 0, pagesSyntax
	}
	if strings.HasPrefix(rest, ":") {
		l, r2, ok := num(rest[1:])
		if !ok {
			return 0, 0, pagesSyntax
		}
		last, rest = l, r2
		if rest != "" || last < first {
			return 0, 0, pagesRange
		}
	} else if rest != "" {
		return 0, 0, pagesRange
	}
	if first == 0 {
		return 0, 0, pagesRange
	}
	return first, last, pagesOK
}

// shortArg holds the short flags that take a value in the next word or
// the rest of their word, and shortOpt those whose value is the rest of
// their word only.
const (
	shortArg = "DhlNowW"
	shortOpt = "einsS"
)

// preparse reads what getopt of the reference reads by hand: the digits
// of -COLUMN, which add up across words until another flag comes, and the
// arguments +FIRST_PAGE[:LAST_PAGE]. It returns the other arguments.
func preparse(inv *applet.Invocation, o *options) ([]string, applet.Result, bool) {
	var out []string
	args := inv.Args[1:]
	digits := ""
	inDigits := false
	flush := func() {
		if digits != "" {
			out = append(out, "--columns="+digits)
		}
		digits = ""
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			flush()
			return append(out, args[i:]...), applet.Exit(0), true
		case strings.HasPrefix(a, "--"):
			flush()
			inDigits = false
			out = append(out, a)
			name, _, eq := strings.Cut(a[2:], "=")
			if !eq && name != "" && takesArg(name) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		case len(a) > 1 && a[0] == '+':
			first, last, kind := parsePages(a[1:])
			switch kind {
			case pagesOK:
				o.firstPage, o.lastPage, o.pagesSet = first, last, true
				continue
			case pagesSyntax:
				inv.Errorf("invalid + argument %s", inv.Quote(a[1:]))
				return nil, applet.Exit(1), false
			}
			out = append(out, a)
			continue
		case a == "+":
			inv.Errorf("invalid + argument %s", inv.Quote(""))
			return nil, applet.Exit(1), false
		case len(a) < 2 || a[0] != '-':
			out = append(out, a)
			continue
		}
		var rest strings.Builder
		for j := 1; j < len(a); j++ {
			c := a[j]
			if c >= '0' && c <= '9' {
				if !inDigits {
					digits = ""
				}
				digits += string(c)
				inDigits = true
				continue
			}
			if inDigits {
				flush()
				inDigits = false
			}
			rest.WriteByte(c)
			if strings.IndexByte(shortOpt, c) >= 0 {
				rest.WriteString(a[j+1:])
				break
			}
			if strings.IndexByte(shortArg, c) >= 0 {
				rest.WriteString(a[j+1:])
				if j == len(a)-1 && i+1 < len(args) {
					out = append(out, "-"+rest.String())
					rest.Reset()
					i++
					out = append(out, args[i])
				}
				break
			}
		}
		if rest.Len() > 0 {
			out = append(out, "-"+rest.String())
		}
	}
	flush()
	return out, applet.Exit(0), true
}

// takesArg reports whether the long flag name, which can be an
// abbreviation, takes a value in the next word.
func takesArg(name string) bool {
	for _, n := range []string{"pages", "columns", "date-format", "header", "length",
		"first-line-number", "indent", "width", "page-width"} {
		if strings.HasPrefix(n, name) {
			return true
		}
	}
	return false
}
