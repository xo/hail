// Package cal is the applet cal, which follows cal of util-linux (D47,
// D51). It prints months in the layout of util-linux, with the reform of
// the calendar in September 1752 by default. On a terminal with colors it
// shows today, or the day of the operands, and the week of --week in
// reverse video, as util-linux does, unless NO_COLOR or a file of
// terminal-colors.d turns the colors off.
package cal

import (
	"bufio"
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	dt "github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/termcolors"
	"github.com/xo/ox"
)

// Cal is the applet cal.
var Cal = &applet.Command{Name: "cal", Run: run}

// The reforms of the calendar.
const (
	reform1752 = iota
	reformGregorian
	reformJulian
)

var (
	monthNames = []string{"January", "February", "March", "April", "May", "June", "July",
		"August", "September", "October", "November", "December"}
	dayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
)

// options holds the flags of cal.
type options struct {
	one, three, span, sunday, monday, julian, year, twelve, vertical bool
	months, columns, reform, color                                   string
	monthsSet, columnsSet, reformSet, iso, colorSet                  bool
	week                                                             string
	weekSet                                                          bool
}

// run runs cal.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "print a calendar",
		Operands:     "[[[DAY] MONTH] YEAR]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("one", "print one month, the default", ox.Short("1"), ox.Bind(&o.one)).
			Bool("three", "print the month before, the month and the month after", ox.Short("3"), ox.Bind(&o.three)).
			String("months", "print NUM months from the month", ox.Short("n"), ox.Spec("NUM"), ox.BindSet(&o.months, &o.monthsSet)).
			Bool("span", "center the months on the month", ox.Short("S"), ox.Bind(&o.span)).
			Bool("sunday", "start the week on Sunday", ox.Short("s"), ox.Bind(&o.sunday)).
			Bool("monday", "start the week on Monday", ox.Short("m"), ox.Bind(&o.monday)).
			Bool("julian", "number the days from the start of the year", ox.Short("j"), ox.Bind(&o.julian)).
			String("reform", "the reform of the calendar: 1752, gregorian, iso or julian", ox.Spec("VAL"), ox.BindSet(&o.reform, &o.reformSet)).
			Bool("iso", "the same as --reform=iso", ox.Bind(&o.iso)).
			Bool("year", "print the whole year", ox.Short("y"), ox.Bind(&o.year)).
			Bool("twelve", "print twelve months from the month", ox.Short("Y"), ox.Bind(&o.twelve)).
			String("week", "print the numbers of the weeks, US or ISO 8601, and mark the week NUM", ox.Spec("NUM"), ox.NoArg(true, ""), ox.OptionalValue("NUM"), ox.BindSet(&o.week, &o.weekSet)).
			Hook("w", "print the numbers of the weeks", func(*ox.Context) { o.weekSet = true }, ox.Short("w"), ox.ShortOnly()).
			Bool("vertical", "print the days of each week in a column", ox.Short("v"), ox.Bind(&o.vertical)).
			String("columns", "print NUM months on a line", ox.Short("c"), ox.Spec("NUM"), ox.BindSet(&o.columns, &o.columnsSet)).
			String("color", "color the output: auto, always or never", ox.Spec("WHEN"), ox.NoArg(true, "auto"), ox.OptionalValue("WHEN"), ox.BindSet(&o.color, &o.colorSet)),
	})
	if !ok {
		return res
	}
	switch o.color {
	case termcolors.Auto, termcolors.Always, termcolors.Never:
	case termcolors.Default:
		if o.colorSet {
			inv.Errorf("unsupported color mode: %s", o.color)
			return applet.Exit(1)
		}
	default:
		inv.Errorf("unsupported color mode: %s", o.color)
		return applet.Exit(1)
	}
	c := &calendar{monday: o.monday && !o.sunday, julian: o.julian, vertical: o.vertical}
	if termcolors.Enabled(inv, "cal", o.color) {
		s := termcolors.Load(inv, "cal")
		// cal looks up the color of the titles first. After a scheme
		// that stopped at a bad name, that lookup gives nothing, and the
		// first title has no color but ends with a reset.
		c.headLost = s.Has("header") && s.Get("header", "") == ""
		c.headColor = s.Get("header", "")
		c.dayColor = s.Get("today", "\x1b[7m")
		c.weekColor = s.Get("weeknumber", "\x1b[7m")
		c.workColor = s.Get("workday", "")
		c.endColor = s.Get("weekend", "")
	}
	if o.monday && o.sunday {
		// The last of -s and -m wins in util-linux. ox does not give
		// the order, so -m wins.
		c.monday = true
	}
	switch {
	case o.iso:
		c.reform = reformGregorian
	case o.reformSet:
		switch o.reform {
		case "1752":
			c.reform = reform1752
		case "gregorian", "iso":
			c.reform = reformGregorian
		case "julian":
			c.reform = reformJulian
		default:
			inv.Errorf("invalid --reform value: %s", "'"+o.reform+"'")
			return applet.Exit(1)
		}
	}
	weekNum := 0
	if o.weekSet {
		c.week = true
		if o.week != "" {
			n, err := strconv.Atoi(o.week)
			if err != nil || n < 1 || n > 54 {
				inv.Errorf("illegal week value: use 1-54")
				return applet.Exit(1)
			}
			weekNum = n
		}
	}
	nMonths := 1
	if o.monthsSet {
		n, err := strconv.Atoi(o.months)
		if err != nil {
			inv.Errorf("invalid month argument: %s", "'"+o.months+"'")
			return applet.Exit(1)
		}
		nMonths = max(n, 1)
	}
	perRow := 3
	autoColumns := o.columnsSet && o.columns == "auto"
	if o.columnsSet && !autoColumns {
		n, err := strconv.Atoi(o.columns)
		if err != nil {
			inv.Errorf("failed to parse columns: %s: Invalid argument", "'"+o.columns+"'")
			return applet.Exit(1)
		}
		perRow = max(n, 1)
	}
	loc := inv.Zone()
	now := inv.Now().In(loc)
	year, month := now.Year(), int(now.Month())
	yearOnly := false
	// The day to show in color: today, or the day of the operands.
	c.mark = ymd{now.Year(), int(now.Month()), now.Day()}
	switch len(operands) {
	case 0:
	case 1:
		if n, err := strconv.Atoi(operands[0]); err == nil {
			if n < 1 {
				inv.Errorf("illegal year value: use positive integer")
				return applet.Exit(1)
			}
			year, yearOnly = n, true
		} else if m, ok := monthByName(operands[0]); ok {
			month = m
		} else if t, err := timestamp(inv, operands[0], loc); err == nil {
			t = t.In(loc)
			year, month = t.Year(), int(t.Month())
			c.mark = ymd{year, month, t.Day()}
		} else {
			inv.Errorf("failed to parse timestamp or unknown month name: %s", operands[0])
			return applet.Exit(1)
		}
	case 2, 3:
		ops := operands
		day := 0
		if len(ops) == 3 {
			d, err := strconv.Atoi(ops[0])
			if err != nil || d < 1 || d > 31 {
				inv.Errorf("illegal day value: use 1-31")
				return applet.Exit(1)
			}
			day, ops = d, ops[1:]
		}
		y, err := strconv.Atoi(ops[1])
		if err != nil || y < 1 {
			inv.Errorf("illegal year value: use positive integer")
			return applet.Exit(1)
		}
		m, err := strconv.Atoi(ops[0])
		if err != nil {
			var ok bool
			if m, ok = monthByName(ops[0]); !ok {
				inv.Errorf("unknown month name: %s", ops[0])
				return applet.Exit(1)
			}
		} else if m < 1 || m > 12 {
			inv.Errorf("illegal month value: use 1-12")
			return applet.Exit(1)
		}
		if day > c.monthLen(y, m) {
			inv.Errorf("illegal day value: use 1-%d", c.monthLen(y, m))
			return applet.Exit(1)
		}
		year, month = y, m
		if day > 0 {
			c.mark = ymd{y, m, day}
		}
	default:
		return inv.Usage(1, "bad usage")
	}
	c.markWeek = weekNum
	if weekNum != 0 && len(operands) < 2 && (len(operands) == 0 || yearOnly) {
		// The month comes from the week, and no day is marked.
		c.mark = ymd{}
		m, ok := c.weekMonth(year, weekNum)
		if !ok {
			inv.Errorf("illegal week value: year %d doesn't have week %d", year, weekNum)
			return applet.Exit(1)
		}
		month, yearOnly = m, false
	}
	mode := ""
	switch {
	case o.year:
		mode = "year"
	case o.twelve:
		mode = "twelve"
	case o.three:
		nMonths = 3
	case yearOnly && !o.one && !o.monthsSet:
		mode = "year"
	}
	first := month
	switch {
	case mode == "year":
		first, nMonths = 1, 12
	case mode == "twelve":
		nMonths = 12
	case o.three:
		first = month - 1
	case o.span:
		first = month - nMonths/2
	}
	var months []ym
	for i := 0; i < nMonths; i++ {
		y, m := year, first+i
		for m < 1 {
			y, m = y-1, m+12
		}
		for m > 12 {
			y, m = y+1, m-12
		}
		months = append(months, ym{y, m})
	}
	gap := 2
	if mode != "" {
		gap = 3
	}
	if c.vertical {
		gap = 1
	}
	if !o.columnsSet || autoColumns {
		// On a terminal, as many months as its width holds, and no more
		// than three unless --columns=auto.
		if ws, err := inv.TerminalSize(1); err == nil && ws.Cols > 0 {
			w := 20
			if c.julian {
				w = 27
			}
			fit := max((int(ws.Cols)+gap)/(w+gap), 1)
			if autoColumns {
				perRow = fit
			} else {
				perRow = min(perRow, fit)
			}
		}
	}
	var lines []string
	if c.vertical {
		lines = c.verticalLines(months, perRow, mode == "year", year)
	} else {
		lines = c.lines(months, perRow, gap, mode == "year", year)
	}
	out := bufio.NewWriter(inv.Stdout)
	for _, l := range lines {
		out.WriteString(l)
		out.WriteByte('\n')
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// timestamp reads an operand that is a time: @N, or a date that starts
// with a digit, such as 2024-01-15.
func timestamp(inv *applet.Invocation, s string, loc *time.Location) (time.Time, error) {
	if s == "" || s[0] != '@' && (s[0] < '0' || s[0] > '9') {
		return time.Time{}, dt.ErrInvalid
	}
	return dt.Parse(s, inv.Now(), loc, func(string) *time.Location { return loc })
}

// monthByName returns the month of a name, full or of three letters, in
// any case.
func monthByName(s string) (int, bool) {
	for i, n := range monthNames {
		if strings.EqualFold(s, n) || strings.EqualFold(s, n[:3]) {
			return i + 1, true
		}
	}
	return 0, false
}

// ym is a month of a year.
type ym struct {
	year, month int
}

// ymd is a day of a month of a year.
type ymd struct {
	year, month, day int
}

// calendar prints months.
type calendar struct {
	reform                         int
	monday, julian, week, vertical bool
	// dayColor and weekColor are the escape sequences of the marked day
	// and the marked week, or "" without colors.
	dayColor, weekColor string
	// headColor, workColor and endColor are the escape sequences of the
	// titles, of the days from Monday to Friday and of the days of the
	// weekend. Only a scheme of terminal-colors.d gives them.
	headColor, workColor, endColor string
	// headLost says that the first title has no color, but a reset.
	headLost bool
	// mark is the day to mark, and markWeek the week, or 0.
	mark     ymd
	markWeek int
}

// paint returns s in the color color, or s when color is "".
func paint(s, color string) string {
	if color == "" {
		return s
	}
	return color + s + "\x1b[0m"
}

// gregorian reports whether the day is in the Gregorian calendar.
func (c *calendar) gregorian(y, m, d int) bool {
	switch c.reform {
	case reformGregorian:
		return true
	case reformJulian:
		return false
	}
	return y > 1752 || y == 1752 && (m > 9 || m == 9 && d >= 14)
}

// leap reports whether the year y has 29 days in February.
func (c *calendar) leap(y int) bool {
	if c.gregorian(y, 12, 31) {
		return y%4 == 0 && (y%100 != 0 || y%400 == 0)
	}
	return y%4 == 0
}

// monthLen returns the number of the last day of the month m of y.
func (c *calendar) monthLen(y, m int) int {
	switch m {
	case 2:
		if c.leap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// days returns the days of the month m of y. September 1752 lacks the 3rd
// to the 13th in the reform of 1752.
func (c *calendar) days(y, m int) []int {
	var ds []int
	for d := 1; d <= c.monthLen(y, m); d++ {
		if c.reform == reform1752 && y == 1752 && m == 9 && d > 2 && d < 14 {
			continue
		}
		ds = append(ds, d)
	}
	return ds
}

// weekday returns the day of the week, 0 for Sunday.
func (c *calendar) weekday(y, m, d int) int {
	a := (14 - m) / 12
	yy := y + 4800 - a
	mm := m + 12*a - 3
	jdn := d + (153*mm+2)/5 + 365*yy + yy/4
	if c.gregorian(y, m, d) {
		jdn += -yy/100 + yy/400 - 32045
	} else {
		jdn -= 32083
	}
	return (jdn + 1) % 7
}

// yday returns the day of the year, from 1.
func (c *calendar) yday(y, m, d int) int {
	n := d
	for i := 1; i < m; i++ {
		n += c.monthLen(y, i)
	}
	return n
}

// weekNum returns the number of the week of a day: of ISO 8601 when the
// week starts on Monday, and of the US otherwise.
func (c *calendar) weekNum(y, m, d int) int {
	if c.monday {
		_, w := time.Date(y, time.Month(m), d, 12, 0, 0, 0, time.UTC).ISOWeek()
		return w
	}
	return (c.yday(y, m, d)-1+c.weekday(y, 1, 1))/7 + 1
}

// weekMonth returns the month in which the week w of the year y starts.
// A week that starts before the year gives January. A US week that starts
// after the year also gives January. An ISO week that starts after the year
// gives January only when it is the last week of the year before: it is
// then the week that holds the first days of y. ok is false for any other
// ISO week.
func (c *calendar) weekMonth(y, w int) (m int, ok bool) {
	var yday int
	if c.monday {
		d := c.column(c.weekday(y, 1, 1))
		yday = (w-1)*7 + 1 - d
		if d > 3 {
			yday += 7
		}
	} else {
		yday = (w-1)*7 + 1 - c.weekday(y, 1, 1)
	}
	if yday < 1 {
		return 1, true
	}
	for m = 1; m <= 12; m++ {
		n := c.monthLen(y, m)
		if yday <= n {
			return m, true
		}
		yday -= n
	}
	if c.monday && w != c.weekNum(y-1, 12, 31) && w != c.weekNum(y-1, 12, 28) {
		return 0, false
	}
	return 1, true
}

// column returns the column of a day of the week.
func (c *calendar) column(wday int) int {
	if c.monday {
		return (wday + 6) % 7
	}
	return wday
}

// grid returns the six weeks of a month, each of seven days or 0.
func (c *calendar) grid(y, m int) [6][7]int {
	var g [6][7]int
	row := 0
	for i, d := range c.days(y, m) {
		col := c.column(c.weekday(y, m, d))
		if i > 0 && col == 0 {
			row++
		}
		g[row][col] = d
	}
	return g
}

// cell returns the text of a day: its number, or its day of the year with
// -j.
func (c *calendar) cell(y, m, d int) string {
	w := 2
	v := d
	if c.julian {
		w, v = 3, c.yday(y, m, d)
	}
	if d == 0 {
		return strings.Repeat(" ", w)
	}
	s := strconv.Itoa(v)
	s = strings.Repeat(" ", max(w-len(s), 0)) + s
	if (ymd{y, m, d}) == c.mark {
		return paint(s, c.dayColor)
	}
	return s
}

// head returns s, a title, in the color of the titles.
func (c *calendar) head(s string) string {
	if c.headLost {
		c.headLost = false
		return s + "\x1b[0m"
	}
	return paint(s, c.headColor)
}

// colDay returns the day of the week of the column col, 0 for Sunday.
func (c *calendar) colDay(col int) int {
	if c.monday {
		return (col + 1) % 7
	}
	return col
}

// dayCell returns the text of the day d with the separator sep before it,
// in the color of a workday or of the weekend, as wd, the day of the week,
// says. An empty cell has no color.
func (c *calendar) dayCell(y, m, d, wd int, sep string) string {
	s := sep + c.cell(y, m, d)
	if d == 0 {
		return s
	}
	if wd == 0 || wd == 6 {
		return paint(s, c.endColor)
	}
	return paint(s, c.workColor)
}

// weekCell returns the number wn of a week in w columns, in color when it
// is the marked week.
func (c *calendar) weekCell(wn, w int) string {
	s := strconv.Itoa(wn)
	s = strings.Repeat(" ", max(w-len(s), 0)) + s
	if wn == c.markWeek {
		return paint(s, c.weekColor)
	}
	return s
}

// dayHeader returns the names of the days of the week, in their columns.
func (c *calendar) dayHeader() []string {
	var names []string
	for i := 0; i < 7; i++ {
		wd := i
		if c.monday {
			wd = (i + 1) % 7
		}
		n := 2
		if c.julian {
			n = 3
		}
		names = append(names, dayNames[wd][:n])
	}
	return names
}

// center returns s centered in w columns, as cal centers a title.
func center(s string, w int) string {
	left := max((w-len(s)+1)/2, 0)
	right := max(w-len(s)-left, 0)
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

// block returns the lines of one month in the horizontal layout. The two
// lines of titles come without their color, which lines adds.
func (c *calendar) block(y, m int, withYear bool) []string {
	cells := 20
	if c.julian {
		cells = 27
	}
	w := cells
	prefix := ""
	if c.week {
		w += 3
		prefix = "   "
	}
	title := monthNames[m-1]
	if withYear {
		title += " " + strconv.Itoa(y)
	}
	lines := []string{center(title, w), prefix + strings.Join(c.dayHeader(), " ")}
	for _, row := range c.grid(y, m) {
		first := 0
		for _, d := range row {
			if d != 0 {
				first = d
				break
			}
		}
		if first == 0 {
			lines = append(lines, strings.Repeat(" ", w))
			continue
		}
		var b strings.Builder
		if c.week {
			b.WriteString(c.weekCell(c.weekNum(y, m, first), 2))
		}
		for i, d := range row {
			// A day takes the space before it into its color, but the
			// first day of a line without weeks has no space before it.
			sep := " "
			if i == 0 && !c.week {
				sep = ""
			}
			b.WriteString(c.dayCell(y, m, d, c.colDay(i), sep))
		}
		lines = append(lines, b.String())
	}
	return lines
}

// lines returns the lines of the months in the horizontal layout, perRow
// months on a line, with gap spaces between them. A whole year has its
// number above the months.
func (c *calendar) lines(months []ym, perRow, gap int, wholeYear bool, year int) []string {
	var out []string
	if len(months) == 1 {
		b := c.block(months[0].year, months[0].month, true)
		b[0] = c.head(b[0])
		b[1] = c.head(b[1])
		return b
	}
	for i := 0; i < len(months); i += perRow {
		row := months[i:min(i+perRow, len(months))]
		var blocks [][]string
		for _, mo := range row {
			blocks = append(blocks, c.block(mo.year, mo.month, !wholeYear))
		}
		if i == 0 && wholeYear {
			width := len(blocks[0][0])*len(blocks) + gap*(len(blocks)-1)
			out = append(out, center(strconv.Itoa(year), width), "")
		}
		for l := range blocks[0] {
			var parts []string
			for _, b := range blocks {
				parts = append(parts, b[l])
			}
			line := strings.Join(parts, strings.Repeat(" ", gap))
			if l < 2 {
				// The titles of the months on a line take one color.
				line = c.head(line)
			}
			out = append(out, line)
		}
	}
	return out
}

// verticalLines returns the lines of the months in the vertical layout: a
// line for each day of the week, and a column for each week.
func (c *calendar) verticalLines(months []ym, perRow int, wholeYear bool, year int) []string {
	cw := 3
	label := 2
	if c.julian {
		cw, label = 4, 3
	}
	cells := 6 * cw
	var out []string
	for i := 0; i < len(months); i += perRow {
		row := months[i:min(i+perRow, len(months))]
		// The cells of the month k start at label + k*(cells+1).
		start := func(k int) int { return label + k*(cells+1) }
		width := start(len(row)-1) + 2 + cells + 1
		head := []byte(strings.Repeat(" ", width))
		for k, mo := range row {
			title := monthNames[mo.month-1]
			if !wholeYear {
				title += " " + strconv.Itoa(mo.year)
			}
			copy(head[start(k)+2:], title)
		}
		if i == 0 && wholeYear {
			// util-linux centers the year over months of 20 columns,
			// or 27 with -j, and a space between them.
			w := 20
			if c.julian {
				w = 27
			}
			out = append(out, center(strconv.Itoa(year), len(row)*(w+1)-1), "")
		}
		if i > 0 {
			// A blank line between the rows of months.
			out = append(out, "")
		}
		// The space before the first title takes a color of its own.
		first := c.head(string(head[:start(0)+2]))
		out = append(out, first+c.head(string(head[start(0)+2:])))
		names := c.dayHeader()
		for wd := 0; wd < 7; wd++ {
			var b strings.Builder
			n := names[wd]
			b.WriteString(c.head(n) + strings.Repeat(" ", label-len(n)))
			for k, mo := range row {
				if k > 0 {
					b.WriteByte(' ')
				}
				g := c.grid(mo.year, mo.month)
				for _, week := range g {
					b.WriteString(c.dayCell(mo.year, mo.month, week[wd], c.colDay(wd), " "))
				}
			}
			out = append(out, b.String())
		}
		if c.week {
			var b strings.Builder
			b.WriteString(strings.Repeat(" ", label))
			for k, mo := range row {
				if k > 0 {
					b.WriteByte(' ')
				}
				for _, week := range c.grid(mo.year, mo.month) {
					first := 0
					for _, d := range week {
						if d != 0 {
							first = d
							break
						}
					}
					b.WriteByte(' ')
					if first == 0 {
						b.WriteString(strings.Repeat(" ", cw-1))
						continue
					}
					b.WriteString(c.weekCell(c.weekNum(mo.year, mo.month, first), cw-1))
				}
			}
			out = append(out, b.String())
		}
	}
	return out
}
