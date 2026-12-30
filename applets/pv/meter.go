package pv

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
)

// averageWindow is the time of the average rate.
const averageWindow = 30 * time.Second

// sample is a point of the copy.
type sample struct {
	at   time.Time
	done uint64
}

// meter counts what pv copied, and writes the updates.
type meter struct {
	o     *options
	now   func() time.Time
	w     io.Writer
	width func() int
	// size is the size of the whole, when known is true.
	size  uint64
	known bool
	// hidden is true when pv writes no update.
	hidden bool

	mu sync.Mutex
	// started is false until the time counts, and shown is true after the
	// first update.
	started, shown bool
	begin          time.Time
	done           uint64
	// samples holds the points of the last updates, the oldest first.
	samples []sample
	// at is the place of the bar without a size, from 0 to 199. It moves
	// with each update that has new data.
	at int
	// etaWidth is the width of the last time until the end.
	etaWidth int
}

// start starts the meter, and its time when now is true. Without that, the time
// starts with the first data.
func (m *meter) start(now bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.etaWidth = len("ETA 0:00:00")
	m.begin = m.now()
	m.started = now
	m.samples = []sample{{m.begin, 0}}
}

// add counts n more bytes or lines.
func (m *meter) add(n uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started {
		m.started = true
		m.begin = m.now()
		m.samples = []sample{{m.begin, 0}}
	}
	m.done += n
}

// count returns what is done.
func (m *meter) count() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.done
}

// message runs write between two updates, on a line of its own.
func (m *meter) message(write func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shown && !m.o.numeric {
		_, _ = io.WriteString(m.w, "\n")
	}
	write()
}

// finish writes the last update and the end of the line.
func (m *meter) finish() {
	m.update(true)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shown && !m.o.numeric {
		_, _ = io.WriteString(m.w, "\n")
	}
}

// update writes an update. final is true for the last one, whose rates are
// those of the whole time.
func (m *meter) update(final bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	elapsed := now.Sub(m.begin)
	if m.hidden || !m.started || elapsed < m.o.delay {
		return
	}
	last := m.samples[len(m.samples)-1]
	if m.done > last.done {
		m.at = (m.at + 2) % 200
	}
	rate := perSecond(m.done-last.done, now.Sub(last.at))
	average := perSecond(m.done-m.samples[0].done, now.Sub(m.samples[0].at))
	if final {
		rate = perSecond(m.done, elapsed)
	}
	m.samples = append(m.samples, sample{now, m.done})
	for len(m.samples) > 2 && now.Sub(m.samples[0].at) > averageWindow {
		m.samples = m.samples[1:]
	}
	eta := average
	if final {
		average = rate
	}
	m.shown = true
	var line string
	if m.o.numeric {
		line = m.numbers(elapsed, rate) + "\n"
	} else {
		line = m.line(elapsed, rate, average, eta, final) + "\r"
	}
	_, _ = io.WriteString(m.w, line)
}

// perSecond returns the rate of n in the time d.
func perSecond(n uint64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) / d.Seconds()
}

// percent returns how much of the size is done, in percent and at most 100000.
func (m *meter) percent() float64 {
	return min(float64(m.done)*100/float64(m.size), 100000)
}

// numbers returns the update of -n.
func (m *meter) numbers(elapsed time.Duration, rate float64) string {
	var parts []string
	if m.o.timer {
		parts = append(parts, strconv.FormatFloat(elapsed.Seconds(), 'f', 4, 64))
	}
	scale := 1.0
	if m.o.bits && !m.o.lines {
		scale = 8
	}
	if m.o.bytes {
		parts = append(parts, strconv.FormatUint(m.done*uint64(scale), 10))
	}
	if m.o.rate {
		parts = append(parts, strconv.FormatFloat(rate*scale, 'f', 4, 64))
	}
	if !m.o.bytes && !m.o.rate {
		n := m.at
		if n > 100 {
			n = 200 - n
		}
		p := strconv.Itoa(n)
		if m.known {
			p = strconv.FormatFloat(m.percent(), 'f', 0, 64)
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

// line returns the update for a terminal, without its end.
func (m *meter) line(elapsed time.Duration, rate, average, etaRate float64, final bool) string {
	var before, after []string
	if m.o.name != "" {
		before = append(before, fmt.Sprintf("%9s:", clean(m.o.name)))
	}
	if m.o.bytes {
		before = append(before, m.amount(float64(m.done), true))
	}
	if m.o.timer {
		before = append(before, clock(elapsed))
	}
	if m.o.rate {
		before = append(before, "["+m.amount(rate, false)+"/s]")
	}
	if m.o.average {
		before = append(before, "("+m.amount(average, false)+"/s)")
	}
	if m.o.eta && m.known {
		text := strings.Repeat(" ", m.etaWidth)
		if !final {
			var left time.Duration
			if etaRate > 0 && m.done < m.size {
				left = time.Duration(min(float64(m.size-m.done)/etaRate, 1e9) * float64(time.Second))
			}
			text = "ETA " + clock(left)
			m.etaWidth = len(text)
		}
		after = append(after, text)
	}
	if !m.o.progress {
		return strings.Join(append(before, after...), " ")
	}
	width := m.width() - 1
	for _, s := range append(before, after...) {
		width -= len(s) + 1
	}
	all := append(before, m.bar(width+1))
	return strings.Join(append(all, after...), " ")
}

// minBar is the width of the smallest bar.
const minBar = 7

// bar returns the bar in width columns, or "" when there are too few.
func (m *meter) bar(width int) string {
	if width < minBar {
		return ""
	}
	if !m.known {
		inner := width - len("[]")
		at := m.at
		if at > 100 {
			at = 200 - at
		}
		left := (inner - 3) * at / 100
		return "[" + strings.Repeat(" ", left) + "<=>" + strings.Repeat(" ", inner-3-left) + "]"
	}
	percent := m.percent()
	end := fmt.Sprintf("] %3d%%", uint64(percent))
	inner := max(width-1-len(end), 0)
	if m.done > m.size {
		return "[" + strings.Repeat("=", inner) + end
	}
	if inner == 0 {
		return "[" + end
	}
	// The error of the product is far below this.
	full := min(max(int(float64(inner)*percent/100+1e-9)-1, 0), inner-1)
	return "[" + strings.Repeat("=", full) + ">" + strings.Repeat(" ", inner-full-1) + end
}

// clock returns the time d as H:MM:SS, with the days before it when there are
// some.
func clock(d time.Duration) string {
	s := int64(d / time.Second)
	if days := s / 86400; days > 0 {
		return fmt.Sprintf("%d:%02d:%02d:%02d", days, s/3600%24, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

// amount returns n with four characters for the number, and its unit. total is
// true for an amount that is not a rate.
func (m *meter) amount(n float64, total bool) string {
	base, units, unit := 1024.0, []string{"  ", "Ki", "Mi", "Gi", "Ti", "Pi", "Ei"}, "B"
	if m.o.bits {
		n, unit = n*8, "b"
	}
	if m.o.si {
		base, units = 1000, []string{" ", "k", "M", "G", "T", "P", "E"}
	}
	if m.o.lines {
		if m.o.bits {
			n /= 8
		}
		base, units, unit = 1000, []string{" ", "k", "M", "G", "T", "P", "E"}, ""
	}
	i := 0
	for n >= base && i+1 < len(units) {
		n /= base
		i++
	}
	var s string
	switch {
	case n < 10:
		s = strconv.FormatFloat(n, 'f', 2, 64)[:4]
	case n < 99.95:
		s = strconv.FormatFloat(n, 'f', 1, 64)[:4]
	default:
		s = fmt.Sprintf("%4d", uint64(n))
	}
	return s + units[i] + unit
}

// clean returns the name s with each control character as "?", because the name
// goes to a terminal (D82).
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r >= 0x7f && r < 0xa0 {
			return '?'
		}
		return r
	}, s)
}
