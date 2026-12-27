// Package touch is the applet touch, which follows touch of GNU coreutils
// (D47, D51).
package touch

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	dt "github.com/xo/hail/applets/internal/date"
	"github.com/xo/hail/applets/internal/oldopt"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Touch is the applet touch.
var Touch = &applet.Command{Name: "touch", Run: run}

// Which times touch changes.
const (
	changeAtime = 1 << iota
	changeMtime
)

// toucher holds the options of one run of touch.
type toucher struct {
	inv      *applet.Invocation
	noCreate bool
	noDeref  bool
	// atime and mtime are the new times. A zero time stays as it is.
	atime, mtime time.Time
}

// run runs touch.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	t := &toucher{inv: inv}
	var which int
	var dateText, stamp, ref string
	var dateSet, stampSet bool
	words := []string{"atime", "access", "use", "mtime", "modify"}
	values := []int{changeAtime, changeAtime, changeAtime, changeMtime, changeMtime}
	setTime := func(_ *ox.Context, s string) error {
		i := argmatch.Match(s, words, values)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--time", s, i, words, values)
		}
		which |= values[i]
		return nil
	}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "set the times of each FILE to now, and create a FILE that is missing",
		Operands: "FILE...",
		Flags: ox.Flags().
			Hook("a", "change only the time of the last access", func(*ox.Context) { which |= changeAtime }, ox.Short("a"), ox.ShortOnly()).
			Bool("no-create", "create no file", ox.Short("c"), ox.Bind(&t.noCreate)).
			String("date", "use the time that STRING describes, in place of now", ox.Short("d"), ox.Spec("STRING"), ox.BindSet(&dateText, &dateSet)).
			Hook("f", "do nothing", func(*ox.Context) {}, ox.Short("f"), ox.ShortOnly()).
			Bool("no-dereference", "change a symbolic link itself, and not the file that it names", ox.Short("h"), ox.Bind(&t.noDeref)).
			Hook("m", "change only the time of the last change of the data", func(*ox.Context) { which |= changeMtime }, ox.Short("m"), ox.ShortOnly()).
			String("reference", "use the times of FILE, in place of now", ox.Short("r"), ox.Spec("FILE"), ox.Bind(&ref)).
			String("t", "use the time STAMP, as [[CC]YY]MMDDhhmm[.ss]", ox.Short("t"), ox.ShortOnly(), ox.Spec("STAMP"), ox.BindSet(&stamp, &stampSet)).
			Var("time", "change the time WORD: atime, access or use is -a, and mtime or modify is -m", ox.HookT, ox.Default(setTime), ox.Spec("WORD")),
	})
	if !ok {
		return res
	}
	if stampSet && (dateSet || ref != "") {
		return inv.Usage(1, "cannot specify times from more than one source")
	}
	if which == 0 {
		which = changeAtime | changeMtime
	}
	loc := inv.Zone()
	zone := func(tz string) *time.Location {
		return inv.LoadZone(tz, true)
	}
	now := inv.Now()
	atime, mtime := inv.FileNow(), inv.FileNow()
	// Under a release of POSIX before 2001, a first operand MMDDhhmm[YY]
	// of two or more is the time, as -t gives it.
	if !stampSet && !dateSet && ref == "" && len(files) >= 2 && oldopt.Posix2Version(inv) < oldopt.Posix2001 {
		if d, ok := obsoleteStamp(files[0], now, loc); ok {
			inv.Errorf("warning: %s is obsolete; use %s", inv.QuoteAlways("touch "+files[0]), inv.QuoteAlways("touch -t "+d.Format("200601021504.05")))
			files, atime, mtime = files[1:], d, d
		}
	}
	switch {
	case ref != "":
		info, err := inv.Stat(ref)
		if t.noDeref {
			info, err = inv.Lstat(ref)
		}
		if err != nil {
			inv.Errorf("failed to get attributes of %s: %s", inv.QuoteAlways(ref), applet.ErrorText(err))
			return applet.Exit(1)
		}
		mtime = info.ModTime()
		atime = mtime
		if st, ok := vfs.StatOf(info); ok {
			atime = st.Atime
		}
		if dateSet {
			a, aerr := dt.Parse(dateText, atime, loc, zone)
			m, merr := dt.Parse(dateText, mtime, loc, zone)
			if aerr != nil || merr != nil {
				inv.Errorf("invalid date format %s", inv.Quote(dateText))
				return applet.Exit(1)
			}
			atime, mtime = a, m
		}
	case dateSet:
		d, err := dt.Parse(dateText, now, loc, zone)
		if err != nil {
			inv.Errorf("invalid date format %s", inv.Quote(dateText))
			return applet.Exit(1)
		}
		// GNU asks the system for now when the text describes no other
		// time, as "now" and "0 days" do, and -a or -m does not leave one of
		// the times as it is. Such a text follows any clock.
		other := now.Add(time.Hour)
		o, err := dt.Parse(dateText, other, loc, zone)
		if which != changeAtime|changeMtime || err != nil || !d.Equal(now) || !o.Equal(other) {
			atime, mtime = d, d
		}
	case stampSet:
		d, ok := Stamp(stamp, now, loc)
		if !ok {
			inv.Errorf("invalid date format %s", inv.Quote(stamp))
			return applet.Exit(1)
		}
		atime, mtime = d, d
	}
	if which&changeAtime != 0 {
		t.atime = atime
	}
	if which&changeMtime != 0 {
		t.mtime = mtime
	}
	if len(files) == 0 {
		return inv.Usage(1, "missing file operand")
	}
	status := 0
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		if !t.touch(p) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// obsoleteStamp reads the old time operand s, MMDDhhmm[YY], in the time
// zone loc. GNU takes a year YY from 69 to 99, in the 1900s, and no other.
func obsoleteStamp(s string, now time.Time, loc *time.Location) (time.Time, bool) {
	switch {
	case !allDigits(s):
		return time.Time{}, false
	case len(s) == 8:
		return Stamp(s, now, loc)
	case len(s) == 10 && s[8:] >= "69":
		return Stamp("19"+s[8:]+s[:8], now, loc)
	}
	return time.Time{}, false
}

// Stamp reads the time s of touch -t, [[CC]YY]MMDDhhmm[.ss], in the time
// zone loc. A year of two digits from 69 to 99 is in the 1900s, and one from
// 00 to 68 in the 2000s. Without a year, the year is that of now. A second
// of 60 is the first second of the next minute.
func Stamp(s string, now time.Time, loc *time.Location) (time.Time, bool) {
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
		year = n(digits[:2])
		if year < 69 {
			year += 2000
		} else {
			year += 1900
		}
		digits = digits[2:]
	case 12:
		year = n(digits[:4])
		digits = digits[4:]
	default:
		return time.Time{}, false
	}
	mon, day, hour, min := n(digits[0:2]), n(digits[2:4]), n(digits[4:6]), n(digits[6:8])
	sec := 0
	if hasSecs {
		sec = n(secs)
	}
	if sec > 60 {
		return time.Time{}, false
	}
	leap := sec == 60
	if leap {
		sec = 59
	}
	t := time.Date(year, time.Month(mon), day, hour, min, sec, 0, loc)
	if mon < 1 || mon > 12 || t.Day() != day || t.Hour() != hour || t.Minute() != min || t.Second() != sec {
		return time.Time{}, false
	}
	if leap {
		t = t.Add(time.Second)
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

// touch sets the times of the file p, and creates it when it is missing.
// It reports whether it passed.
func (t *toucher) touch(p string) bool {
	inv := t.inv
	if p == "-" {
		// GNU touch sets the times of the standard output. An applet has
		// no descriptor for it, so touch leaves it as it is.
		return true
	}
	// To open a pipe can end the input of a program that reads it, so touch
	// opens only a file that does not exist, to create it.
	err := t.set(p)
	var openErr error
	if !t.noCreate && !t.noDeref && errors.Is(applet.Unwrap(err), syscall.ENOENT) {
		if strings.HasSuffix(p, "/") {
			// Linux refuses to create a file whose name ends in a slash,
			// with EISDIR.
			openErr = syscall.EISDIR
		} else if f, cerr := inv.OpenFile(p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_NONBLOCK, 0o666); cerr != nil {
			openErr = applet.Unwrap(cerr)
		} else {
			f.Close()
			err = t.set(p)
		}
	}
	if err == nil {
		return true
	}
	err = applet.Unwrap(err)
	switch {
	case t.noCreate && errors.Is(err, syscall.ENOENT):
		return true
	case openErr != nil && !errors.Is(openErr, syscall.EISDIR):
		inv.Errorf("cannot touch %s: %s", inv.QuoteAlways(p), applet.ErrorText(openErr))
	default:
		inv.Errorf("setting times of %s: %s", inv.QuoteAlways(p), applet.ErrorText(err))
	}
	return false
}

// set sets the times of the file p.
func (t *toucher) set(p string) error {
	fsys, name, err := t.inv.Resolve(p)
	if err != nil {
		return err
	}
	if strings.HasSuffix(p, "/") {
		info, err := t.inv.Stat(p)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return syscall.ENOTDIR
		}
	}
	return vfs.Chtimes(fsys, name, t.atime, t.mtime, !t.noDeref)
}
