package interp

// This file follows src/timing.rs of brush-core, and the part of
// src/interp.rs that reports the time of a pipeline. The report follows
// TIMEFORMAT, as time_command and print_formatted_time of bash do. brush
// has a fixed format.

import (
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/internal/numeric"
)

// The formats of the report of bash: time -p, the default, and the default
// for time alone in POSIX mode.
const (
	posixTimeFormat = "real %2R\nuser %2U\nsys %2S"
	bashTimeFormat  = "\nreal\t%3lR\nuser\t%3lU\nsys\t%3lS"
	nullTimeFormat  = "user\t%2lU\nsys\t%2lS"
)

// stopwatch holds the times when a pipeline started.
type stopwatch struct {
	wall      time.Time
	user, sys time.Duration
}

// startStopwatch starts timing a pipeline.
func startStopwatch() stopwatch {
	user, sys := cpuTimes()
	return stopwatch{wall: time.Now(), user: user, sys: sys}
}

// report prints the times since the start of w on the standard error of s,
// as bash prints them for time, in the format of TIMEFORMAT, or for time -p
// when posix is true. null is true for time with no pipeline. An empty
// TIMEFORMAT prints nothing. The times of the processor count hail and its
// children.
func (w stopwatch) report(s *Shell, posix, null bool) {
	user, sys := cpuTimes()
	wall, user, sys := time.Since(w.wall), user-w.user, sys-w.sys
	format, ok := s.vars.get("TIMEFORMAT")
	switch {
	case posix:
		format = posixTimeFormat
	case !ok && s.opts.on("posix") && null:
		format = nullTimeFormat
	case !ok:
		format = bashTimeFormat
	}
	if format == "" {
		return
	}
	text, bad := formatTimes(format, wall, user, sys, s.numberLocale())
	if bad != 0 {
		s.errorf("TIMEFORMAT: `%c': invalid format character", bad)
		return
	}
	_, _ = io.WriteString(s.files.writer(2), text+"\n")
}

// formatTimes expands the escapes of a format of TIMEFORMAT: %% is "%",
// %P is the share of the processor, and %R, %U and %S are the times, each
// with an optional precision of 0 to 6 digits, 3 by default, and an
// optional l for minutes. It returns the character after a % that is no
// escape, and then the text is not complete. Each time has the decimal sign of
// the locale l.
func formatTimes(format string, wall, user, sys time.Duration, l numeric.Locale) (string, byte) {
	var b strings.Builder
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' || i+1 == len(format) {
			b.WriteByte(c)
			continue
		}
		i++
		switch format[i] {
		case '%':
			b.WriteByte('%')
			continue
		case 'P':
			cpu := int64(0)
			if wall > 0 {
				cpu = int64(user+sys) * 10000 / int64(wall)
			}
			b.WriteString(l.Swap(timeText(cpu/100, (cpu%100)*10000, 2, false)))
			continue
		}
		prec, long := 3, false
		if format[i] >= '0' && format[i] <= '9' {
			prec = min(int(format[i]-'0'), 6)
			i++
		}
		if i < len(format) && format[i] == 'l' {
			long = true
			i++
		}
		if i == len(format) {
			return "", 0
		}
		var d time.Duration
		switch format[i] {
		case 'R', 'E':
			d = wall
		case 'U':
			d = user
		case 'S':
			d = sys
		default:
			return "", format[i]
		}
		us := d.Microseconds()
		b.WriteString(l.Swap(timeText(us/1000000, us%1000000, prec, long)))
	}
	return b.String(), 0
}

// timeText formats sec seconds and frac microseconds with prec digits
// after the point, rounded, and with long as minutes and seconds with an
// "s" after them, such as 0m1.250s, as mkfmt of bash does.
func timeText(sec, frac int64, prec int, long bool) string {
	scale := int64(1)
	for range 6 - prec {
		scale *= 10
	}
	frac = (frac + scale/2) / scale
	if limit := int64(1000000) / scale; frac >= limit {
		sec, frac = sec+1, frac-limit
	}
	var b strings.Builder
	if long {
		b.WriteString(strconv.FormatInt(sec/60, 10) + "m")
		sec %= 60
	}
	b.WriteString(strconv.FormatInt(sec, 10))
	if prec > 0 {
		digits := strconv.FormatInt(frac, 10)
		b.WriteString("." + strings.Repeat("0", prec-len(digits)) + digits)
	}
	if long {
		b.WriteByte('s')
	}
	return b.String()
}
