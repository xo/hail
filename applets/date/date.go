// Package date is the applet date, which follows date of GNU coreutils
// (D47, D51). The reader of -d, the formats and the time zones are in
// applets/internal/date, which touch shares.
//
// date never sets the clock of the system (D49). -s and an operand of the
// form MMDDhhmm[[CC]YY][.ss] fail as they fail in GNU date for a user who
// may not set the clock, and then print the date.
package date

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	dt "github.com/xo/hail/applets/internal/date"
	"github.com/xo/ox"
)

// Date is the applet date.
var Date = &applet.Command{Name: "date", Run: run}

// The formats of the flags -I, --rfc-3339 and -R.
var (
	isoFormats = []choice{
		{"hours", "%Y-%m-%dT%H%:z"},
		{"minutes", "%Y-%m-%dT%H:%M%:z"},
		{"date", "%Y-%m-%d"},
		{"seconds", "%Y-%m-%dT%H:%M:%S%:z"},
		{"ns", "%Y-%m-%dT%H:%M:%S,%N%:z"},
	}
	rfc3339Formats = []choice{
		{"date", "%Y-%m-%d"},
		{"seconds", "%Y-%m-%d %H:%M:%S%:z"},
		{"ns", "%Y-%m-%d %H:%M:%S.%N%:z"},
	}
)

// The formats that date writes when it has no other.
const (
	defaultFormat    = "%a %b %e %H:%M:%S %Z %Y"
	rfcEmailFormat   = "%a, %d %b %Y %H:%M:%S %z"
	resolutionFormat = "%s.%N"
)

// choice is one value of a flag that takes a word, and its format.
type choice struct {
	word, format string
}

// options holds the flags of date.
type options struct {
	date, file, reference, set string
	dateSet, fileSet, refSet   bool
	setSet, resolution, utc    bool
	debug                      bool
	format                     string
	formatSet                  bool
}

// run runs date.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	pick := func(name string, list []choice) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			f, ok := argmatch(inv, name, v, list)
			if !ok {
				return &applet.Stop{Status: 1, Usage: true}
			}
			o.format, o.formatSet = f, true
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "print or set the date and time",
		Operands: "[+FORMAT]",
		LongOptions: []string{"date", "debug", "file", "iso-8601", "reference", "resolution",
			"rfc-email", "rfc-822", "rfc-2822", "rfc-3339", "set", "uct", "utc", "universal",
			"help", "version"},
		Flags: ox.Flags().
			String("date", "print the time that STRING describes, not now", ox.Short("d"), ox.Spec("STRING"), ox.BindSet(&o.date, &o.dateSet)).
			Bool("debug", "accepted, and ignored", ox.Bind(&o.debug)).
			String("file", "like --date, once for each line of DATEFILE, or of the standard input for -", ox.Short("f"), ox.Spec("DATEFILE"), ox.BindSet(&o.file, &o.fileSet)).
			Var("iso-8601", "print in the format of ISO 8601, to the precision FMT: date, hours, minutes, seconds or ns", ox.HookT, ox.Default(pick("--iso-8601", isoFormats)), ox.Short("I"), ox.NoArg(true, "date"), ox.OptionalValue("FMT")).
			Hook("resolution", "print the resolution of the time stamps", func(*ox.Context) { o.resolution = true }).
			Hook("rfc-email", "print in the format of RFC 5322", func(*ox.Context) { o.format, o.formatSet = rfcEmailFormat, true }, ox.Short("R"), ox.HiddenAliases("rfc-822", "rfc-2822")).
			Var("rfc-3339", "print in the format of RFC 3339, to the precision FMT: date, seconds or ns", ox.HookT, ox.Default(pick("--rfc-3339", rfc3339Formats)), ox.Spec("FMT")).
			String("reference", "print the time of the last change of FILE", ox.Short("r"), ox.Spec("FILE"), ox.BindSet(&o.reference, &o.refSet)).
			String("set", "set the time that STRING describes", ox.Short("s"), ox.Spec("STRING"), ox.BindSet(&o.set, &o.setSet)).
			Bool("utc", "print or set the time in UTC", ox.Short("u"), ox.Bind(&o.utc), ox.HiddenAliases("universal", "uct")),
	})
	if !ok {
		return res
	}
	given := 0
	for _, b := range []bool{o.dateSet, o.fileSet, o.refSet, o.resolution} {
		if b {
			given++
		}
	}
	if given > 1 {
		return inv.Usage(1, "the options to specify dates for printing are mutually exclusive")
	}
	if o.setSet && given > 0 {
		return inv.Usage(1, "the options to print and set the time may not be used together")
	}
	setOperand := ""
	if len(operands) > 1 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[1]))
	}
	if len(operands) == 1 {
		arg := operands[0]
		switch {
		case strings.HasPrefix(arg, "+"):
			if o.formatSet {
				inv.Errorf("multiple output formats specified")
				return applet.Exit(1)
			}
			o.format, o.formatSet = arg[1:], true
		case o.setSet || given > 0:
			inv.Errorf("the argument %s lacks a leading '+';\n"+
				"when using an option to specify date(s), any non-option\n"+
				"argument must be a format string beginning with '+'", inv.Quote(arg))
			return inv.Usage(1, "")
		default:
			setOperand = arg
		}
	}
	if !o.formatSet {
		o.format = defaultFormat
		if o.resolution {
			o.format = resolutionFormat
		}
	}
	d := &dater{ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout), format: o.format}
	tz, tzSet := inv.Env.Lookup("TZ")
	if o.utc {
		tz, tzSet = "UTC0", true
	}
	d.loc = d.zone(tz, tzSet)
	status := 0
	switch {
	case o.fileSet:
		status = d.batch(o.file)
	default:
		var t time.Time
		switch {
		case o.resolution:
			t = time.Unix(0, 1)
		case setOperand != "":
			var ok bool
			if t, ok = posixTime(setOperand, inv.Now(), d.loc); !ok {
				inv.Errorf("invalid date %s", inv.Quote(setOperand))
				return applet.Exit(1)
			}
		case o.dateSet || o.setSet:
			s := o.date
			if o.setSet {
				s = o.set
			}
			var err error
			if t, err = d.parse(s); err != nil {
				inv.Errorf("invalid date %s", inv.Quote(s))
				return applet.Exit(1)
			}
		case o.refSet:
			fi, err := inv.Stat(o.reference)
			if err != nil {
				inv.Error(err)
				return applet.Exit(1)
			}
			t = fi.ModTime()
		default:
			t = inv.Now()
		}
		if o.setSet || setOperand != "" {
			// An applet never sets the clock of the system.
			inv.Errorf("cannot set date: %s", applet.ErrorText(syscall.EPERM))
			status = 1
		}
		if !d.show(t) {
			status = 1
		}
	}
	if d.err != nil {
		if errors.Is(d.err, dt.ErrFormat) {
			d.out.Flush()
			inv.Errorf("%s: %s", dt.ErrFormat, applet.ErrorText(syscall.ERANGE))
			return applet.Exit(1)
		}
		return inv.WriteError(d.err)
	}
	if err := d.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// argmatch returns the format of the word v, or of the one word in list
// that starts with v, for the flag name. It writes the error of argmatch of
// gnulib, without the line that points to --help, and returns false for
// another word.
func argmatch(inv *applet.Invocation, name, v string, list []choice) (string, bool) {
	var found []choice
	for _, c := range list {
		if c.word == v {
			return c.format, true
		}
		if strings.HasPrefix(c.word, v) {
			found = append(found, c)
		}
	}
	if len(found) == 1 {
		return found[0].format, true
	}
	kind := "invalid"
	if len(found) > 1 {
		kind = "ambiguous"
	}
	inv.Errorf("%s argument %s for %s", kind, inv.Quote(v), inv.Quote(name))
	var b strings.Builder
	b.WriteString("Valid arguments are:")
	for _, c := range list {
		fmt.Fprintf(&b, "\n  - %s", inv.Quote(c.word))
	}
	fmt.Fprintln(inv.Stderr, b.String())
	return "", false
}

// dater prints dates.
type dater struct {
	ctx    context.Context
	inv    *applet.Invocation
	out    *bufio.Writer
	format string
	loc    *time.Location
	// err is the first error of a write, or ErrFormat.
	err error
}

// zone returns the time zone of the value tz of TZ.
func (d *dater) zone(tz string, set bool) *time.Location {
	return d.inv.LoadZone(tz, set)
}

// parse reads a date in words.
func (d *dater) parse(s string) (time.Time, error) {
	return dt.Parse(s, d.inv.Now(), d.loc, func(tz string) *time.Location {
		return d.zone(tz, true)
	})
}

// show prints the time t in the format of d. It returns false when t is
// out of the range of years of GNU date, or the format cannot be written.
func (d *dater) show(t time.Time) bool {
	if d.err != nil {
		return false
	}
	lt := t.In(d.loc)
	if !dt.InRange(lt) {
		d.out.Flush()
		d.inv.Errorf("time %s is out of range", d.inv.Quote(strconv.FormatInt(t.Unix(), 10)))
		d.out.WriteByte('\n')
		return false
	}
	if err := dt.Format(d.ctx, d.out, lt, d.format); err != nil {
		if errors.Is(err, dt.ErrFormat) {
			d.out.WriteByte('\n')
		}
		d.err = err
		return false
	}
	if err := d.out.WriteByte('\n'); err != nil {
		d.err = err
		return false
	}
	return true
}

// batch prints the date of each line of the file name, or of the standard
// input for "-". It returns the status.
func (d *dater) batch(name string) int {
	var r io.Reader = d.inv.Stdin
	if name != "-" {
		f, err := d.inv.Open(name)
		if err != nil {
			d.inv.Error(err)
			return 1
		}
		defer f.Close()
		r = f
	}
	br := bufio.NewReader(r)
	status := 0
	for d.err == nil {
		if err := d.ctx.Err(); err != nil {
			return 1
		}
		line, err := br.ReadString('\n')
		if line == "" && err != nil {
			if err != io.EOF {
				d.inv.Error(fmt.Errorf("%s: %w", name, err))
				return 1
			}
			break
		}
		line = strings.TrimSuffix(line, "\n")
		t, perr := d.parse(line)
		if perr != nil {
			d.out.Flush()
			d.inv.Errorf("invalid date %s", d.inv.Quote(line))
			status = 1
			continue
		}
		if !d.show(t) {
			status = 1
		}
	}
	return status
}

// posixTime reads the operand MMDDhhmm[[CC]YY][.ss] of date, in the zone
// loc. A missing year is the year of now.
func posixTime(s string, now time.Time, loc *time.Location) (time.Time, bool) {
	digits, secs, hasSecs := strings.Cut(s, ".")
	if hasSecs && (len(secs) != 2 || !allDigits(secs)) || !allDigits(digits) {
		return time.Time{}, false
	}
	n := func(s string) int {
		v, _ := strconv.Atoi(s)
		return v
	}
	year := now.In(loc).Year()
	switch len(digits) {
	case 8:
	case 10:
		year = n(digits[8:])
		if year < 69 {
			year += 2000
		} else {
			year += 1900
		}
	case 12:
		year = n(digits[8:])
	default:
		return time.Time{}, false
	}
	mon, day, hour, min := n(digits[0:2]), n(digits[2:4]), n(digits[4:6]), n(digits[6:8])
	sec := 0
	if hasSecs {
		sec = n(secs)
	}
	t := time.Date(year, time.Month(mon), day, hour, min, sec, 0, loc)
	if mon < 1 || mon > 12 || t.Day() != day || t.Hour() != hour || t.Minute() != min || t.Second() != sec {
		return time.Time{}, false
	}
	return t, true
}

// allDigits reports whether s holds only decimal digits.
func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
