package jq

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/itchyny/gojq"
	"github.com/itchyny/timefmt-go"
)

// clockModule defines the functions of gojq that read the clock or the time
// zone of the process, over the functions of gojq. A definition of a
// module of the start hides a function of gojq of the same name, and each
// one calls a function of the applet that reads the clock and the zone of
// the invocation (D49, D62). strptime reads the zone only for %Z.
const clockModule = `
def now: _hail_now;
def localtime: _hail_localtime;
def strflocaltime($f): _hail_strflocaltime($f);
def strptime($f): _hail_strptime($f);
def keys_unsorted: keys;
`

// clock holds the functions of the clock and of the time zone of one run.
type clock struct {
	now  func() time.Time
	zone func() *time.Location
	// loc is the zone, read once.
	loc *time.Location
}

// location returns the zone of the invocation.
func (c *clock) location() *time.Location {
	if c.loc == nil {
		c.loc = c.zone()
	}
	return c.loc
}

// options returns the options of gojq that add the functions of c.
func (c *clock) options() []gojq.CompilerOption {
	return []gojq.CompilerOption{
		gojq.WithFunction("_hail_now", 0, 0, func(any, []any) any {
			return epoch(c.now())
		}),
		gojq.WithFunction("_hail_localtime", 0, 0, func(v any, _ []any) any {
			f, ok := gojq.ToFloat64(v)
			if !ok {
				return typeError("localtime", v)
			}
			t, err := epochTime(f, c.location())
			if err != nil {
				return fmt.Errorf("localtime cannot be applied to %s: %w", gojq.Preview(v), err)
			}
			return timeArray(t)
		}),
		gojq.WithFunction("_hail_strflocaltime", 1, 1, func(v any, args []any) any {
			format, ok := args[0].(string)
			if !ok {
				return typeError1("strflocaltime", v, args[0])
			}
			var t time.Time
			var err error
			if f, ok := gojq.ToFloat64(v); ok {
				t, err = epochTime(f, c.location())
			} else if a, ok := v.([]any); ok {
				t, err = arrayTime(a, c.location())
			} else {
				return typeError1("strflocaltime", v, args[0])
			}
			if err != nil {
				return fmt.Errorf("strflocaltime(%s) cannot be applied to %s: %w", gojq.Preview(args[0]), gojq.Preview(v), err)
			}
			return timefmt.Format(t, format)
		}),
		gojq.WithFunction("_hail_strptime", 1, 1, func(v any, args []any) any {
			s, ok := v.(string)
			if !ok {
				return typeError1("strptime", v, args[0])
			}
			format, ok := args[0].(string)
			if !ok {
				return typeError1("strptime", v, args[0])
			}
			// The zone of the invocation names a zone of %Z. Without %Z,
			// a time without a zone is in UTC.
			loc := time.UTC
			if zoneName(format) {
				loc = c.location()
			}
			t, err := timefmt.ParseInLocation(s, format, loc)
			if err != nil {
				return fmt.Errorf("strptime(%s) cannot be applied to %s: %w", gojq.Preview(args[0]), gojq.Preview(v), err)
			}
			return timeArray(t.UTC())
		}),
	}
}

// zoneName reports whether the format of strptime format reads the name
// of a zone with %Z.
func zoneName(format string) bool {
	for i := 0; i+1 < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if format[i] == 'Z' {
			return true
		}
	}
	return false
}

// typeError is the error of the function name of no argument on the value
// v of the wrong type, in the words of gojq.
func typeError(name string, v any) error {
	return fmt.Errorf("%s cannot be applied to: %s", name, typePreview(v))
}

// typeError1 is the error of the function name of the argument w on the
// value v of the wrong type, in the words of gojq.
func typeError1(name string, v, w any) error {
	return fmt.Errorf("%s(%s) cannot be applied to: %s", name, gojq.Preview(w), typePreview(v))
}

// typePreview names the type of the value v and shows its start, as gojq
// does in an error.
func typePreview(v any) string {
	if v == nil {
		return "null"
	}
	return gojq.TypeOf(v) + " (" + gojq.Preview(v) + ")"
}

// epoch returns the time t as the seconds since the epoch, as now gives it.
func epoch(t time.Time) float64 {
	return float64(t.Unix()) + float64(t.Nanosecond())/1e9
}

// errEpoch is the error of a number of seconds that no time holds.
var errEpoch = errors.New("number of seconds is out of range")

// epochTime returns the time of the seconds f since the epoch, in the zone
// loc, as gojq computes it.
func epochTime(f float64, loc *time.Location) (time.Time, error) {
	i, frac := math.Floor(f), f-math.Floor(f)
	if !(math.MinInt64 <= i && i < math.MaxInt64) {
		return time.Time{}, errEpoch
	}
	t := time.Unix(int64(i), int64(math.Round(frac*1e9))).In(loc)
	if i < 0 && t.Year() > 1970 {
		return time.Time{}, errEpoch
	}
	return t, nil
}

// timeArray returns the time t as the array of jq: the year, the month from
// 0, the day, the hour, the minute, the seconds, the day of the week and the
// day of the year from 0.
func timeArray(t time.Time) []any {
	return []any{
		t.Year(), int(t.Month()) - 1, t.Day(), t.Hour(), t.Minute(),
		float64(t.Second()) + float64(t.Nanosecond())/1e9,
		int(t.Weekday()), t.YearDay() - 1,
	}
}

// arrayTime returns the time of the array a of jq in the zone loc, as gojq
// reads it.
func arrayTime(a []any, loc *time.Location) (time.Time, error) {
	var parts [8]int
	nsec := 0
	for i := range min(len(a), len(parts)) {
		f, ok := gojq.ToFloat64(a[i])
		if !ok {
			return time.Time{}, fmt.Errorf("expected an array of 8 numbers")
		}
		if !(math.MinInt <= f && f < math.MaxInt) {
			return time.Time{}, fmt.Errorf("number is out of range")
		}
		if i == 5 {
			parts[i] = int(math.Floor(f))
			nsec = int(math.Round((f - math.Floor(f)) * 1e9))
			continue
		}
		parts[i], _ = gojq.ToInt(a[i])
	}
	return time.Date(parts[0], time.Month(parts[1]+1), parts[2], parts[3], parts[4], parts[5], nsec, loc), nil
}
