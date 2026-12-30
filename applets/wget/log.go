package wget

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
)

// logger writes the log of wget at a level: the whole log, the lines of
// -nv, or nothing with -q.
type logger struct {
	w     io.Writer
	level int
	utf8  bool
	inv   *applet.Invocation
	// numbers gives the decimal sign of the sizes, the speeds and the times.
	numbers numeric.Locale
}

// verbosef writes a line of the whole log.
func (l *logger) verbosef(format string, args ...any) {
	if l.level >= levelVerbose {
		_, _ = fmt.Fprintf(l.w, format, args...)
	}
}

// nvf writes a line that the whole log and -nv both hold.
func (l *logger) nvf(format string, args ...any) {
	if l.level >= levelNV {
		_, _ = fmt.Fprintf(l.w, format, args...)
	}
}

// onlyNVf writes a line that only -nv holds.
func (l *logger) onlyNVf(format string, args ...any) {
	if l.level == levelNV {
		_, _ = fmt.Fprintf(l.w, format, args...)
	}
}

// errorf writes an error, which -q leaves out.
func (l *logger) errorf(format string, args ...any) {
	l.nvf(format, args...)
}

// quote quotes the name s, as quote of gnulib does: with ‘ and ’ in a
// locale of UTF-8, and with ' and ' in another.
func (l *logger) quote(s string) string {
	return applet.Quote(s, l.utf8)
}

// humanSize returns n as wget writes a size: the bytes, or a number of K,
// M, G or T with one decimal below 10.
func (l *logger) humanSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d", n)
	}
	v := float64(n) / 1024
	for _, unit := range "KMGTPE" {
		if v < 1024 || unit == 'E' {
			if v < 10 {
				return l.numbers.Swap(fmt.Sprintf("%.1f%c", v, unit))
			}
			return fmt.Sprintf("%.0f%c", v, unit)
		}
		v /= 1024
	}
	return ""
}

// rate returns the speed of n bytes in d, as wget writes it: "4.85 MB/s",
// or "4.85M" when short is true, for the meter.
func (l *logger) rate(n int64, d time.Duration, short bool) string {
	secs := d.Seconds()
	if secs <= 0 {
		secs = 1e-6
	}
	v := float64(n) / secs
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	shorts := []string{"", "K", "M", "G"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	prec := 2
	switch {
	case v >= 99.95:
		prec = 0
	case v >= 9.995:
		prec = 1
	}
	if short {
		return l.numbers.Swap(fmt.Sprintf("%4.*f%s", prec, v, shorts[i]))
	}
	return l.numbers.Swap(fmt.Sprintf("%.*f %s", prec, v, units[i]))
}

// wallTime returns the time d, as wget writes a time of the clock: in
// seconds below a minute, and in minutes and seconds above.
func (l *logger) wallTime(d time.Duration) string {
	s := d.Seconds()
	switch {
	case s < 0.05:
		return "0s"
	case s < 60:
		return l.numbers.Fixed(s, 1) + "s"
	case s < 3600:
		return fmt.Sprintf("%dm %ds", int(s)/60, int(s)%60)
	}
	return fmt.Sprintf("%dh %dm %ds", int(s)/3600, int(s)%3600/60, int(s)%60)
}

// meter is the meter of progress of the whole log: a dot for each
// kilobyte, 50 dots on a line, as the style dot of wget draws it.
type meter struct {
	l     *logger
	total int64 // the length, or -1
	start int64 // the bytes that were there before, with -c
	done  int64 // the bytes of this run
	t0    time.Time
	dots  int64
}

func newMeter(l *logger, start, total int64, now time.Time) *meter {
	m := &meter{l: l, total: total, start: start, t0: now}
	if l.level >= levelVerbose {
		m.line(start / 1024 / 50 * 50)
		for i := int64(0); i < start/1024%50; i++ {
			m.dot(i, true)
		}
		m.dots = start / 1024 % 50
	}
	return m
}

// line starts a line of the meter at k kilobytes.
func (m *meter) line(k int64) {
	_, _ = fmt.Fprintf(m.l.w, "\n%6dK", k)
}

// dot writes the dot i of a line, with a space before each group of ten.
// A dot of the bytes that were there before is a comma.
func (m *meter) dot(i int64, old bool) {
	if i%10 == 0 {
		_, _ = io.WriteString(m.l.w, " ")
	}
	if old {
		_, _ = io.WriteString(m.l.w, ",")
	} else {
		_, _ = io.WriteString(m.l.w, ".")
	}
}

// add counts n more bytes, at the time now.
func (m *meter) add(n int64, now time.Time) {
	m.done += n
	if m.l.level < levelVerbose {
		return
	}
	for (m.start+m.done)/1024 > m.start/1024+m.dots {
		m.dot(m.dots%50, false)
		m.dots++
		if (m.start/1024+m.dots)%50 == 0 {
			at := (m.start/1024 + m.dots) * 1024
			d := now.Sub(m.t0)
			if m.total > 0 {
				_, _ = fmt.Fprintf(m.l.w, "%3d%% %s %s", at*100/m.total, m.l.rate(m.done, d, true), eta(m.total-at, m.done, d))
			} else {
				_, _ = fmt.Fprintf(m.l.w, " %s", m.l.rate(m.done, d, true))
			}
			m.line(m.start/1024 + m.dots)
		}
	}
}

// finish ends the meter at the time now.
func (m *meter) finish(now time.Time) {
	if m.l.level < levelVerbose {
		return
	}
	pad := 50 - (m.start/1024+m.dots)%50
	if (m.start/1024+m.dots)%50 == 0 && m.dots > 0 {
		pad = 50
	}
	var b strings.Builder
	for i := int64(0); i < pad; i++ {
		if (50-pad+i)%10 == 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(' ')
	}
	pct := "    "
	if m.total > 0 {
		pct = "100%"
	}
	d := now.Sub(m.t0)
	_, _ = fmt.Fprintf(m.l.w, "%s%s %s=%s\n", b.String(), pct, m.l.rate(m.done, d, true), m.l.shortSecs(d))
}

// eta returns the time that left bytes take at the speed of done bytes in
// d, as the meter writes it.
func eta(left, done int64, d time.Duration) string {
	if done <= 0 || left <= 0 {
		return "0s"
	}
	secs := int64(float64(left) / (float64(done) / d.Seconds()))
	switch {
	case secs < 100:
		return fmt.Sprintf("%ds", secs)
	case secs < 100*60:
		return fmt.Sprintf("%dm %ds", secs/60, secs%60)
	case secs < 48*3600:
		return fmt.Sprintf("%dh %dm", secs/3600, secs%3600/60)
	}
	return fmt.Sprintf("%dd %dh", secs/86400, secs%86400/3600)
}

// shortSecs returns d as the meter writes the time that a fetch took.
func (l *logger) shortSecs(d time.Duration) string {
	s := d.Seconds()
	if s < 0.1 {
		return "0s"
	}
	return l.numbers.Fixed(s, 1) + "s"
}
