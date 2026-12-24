package sftp

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// Limiter slows a copy down to a rate, as bandwidth_limit of OpenSSH does.
// A nil Limiter does nothing.
type Limiter struct {
	// Rate is the rate in bits for each second.
	Rate uint64
	// Now gives the time, and Sleep waits.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error

	buf, thresh, sent uint64
	begin             time.Time
}

// start sets the size of a read or a write.
func (l *Limiter) start(buf uint32) {
	if l != nil {
		l.Start(int(buf))
	}
}

// Start sets the size of a read or a write, which says how often the
// limiter looks at the time.
func (l *Limiter) Start(buf int) {
	l.buf, l.thresh, l.sent, l.begin = uint64(buf), uint64(buf), 0, time.Time{}
}

// wait counts n bytes, and waits as long as they came too early.
func (l *Limiter) wait(ctx context.Context, n int) {
	if l != nil && l.buf > 0 {
		l.Wait(ctx, n)
	}
}

// Wait counts n bytes, and waits as long as they came too early.
func (l *Limiter) Wait(ctx context.Context, n int) {
	l.sent += uint64(n)
	if l.begin.IsZero() {
		l.begin = l.Now()
		return
	}
	if l.sent < l.thresh {
		return
	}
	took := l.Now().Sub(l.begin)
	if took <= 0 {
		return
	}
	want := time.Duration(float64(l.sent) * 8 / float64(l.Rate) * float64(time.Second))
	if d := want - took; d > 0 {
		switch {
		case d >= time.Second:
			l.thresh = max(l.thresh/2, l.buf/4)
		case d < 10*time.Millisecond:
			l.thresh = min(l.thresh*2, l.buf*8)
		}
		_ = l.Sleep(ctx, d)
	}
	l.sent = 0
	l.begin = l.Now()
}

// Meter shows the progress of a copy on a line of a terminal, as the
// progress meter of OpenSSH does. A nil Meter shows nothing.
type Meter struct {
	// W is the terminal.
	W io.Writer
	// UTF8 is true in a locale of UTF-8.
	UTF8 bool
	// Columns gives the width of the terminal.
	Columns func() int
	// Now gives the time.
	Now func() time.Time

	name             string
	from, size, last int64
	at               int64
	begin, update    time.Time
	speed            float64
	stalled          time.Duration
	active           bool
}

// Start starts the line for the file name, of size bytes, of which at are
// already there.
func (m *Meter) Start(name string, size, at int64) {
	if m == nil {
		return
	}
	now := m.Now()
	m.name, m.size, m.from, m.at, m.last = name, size, at, at, 0
	m.begin, m.update, m.speed, m.stalled, m.active = now, now, 0, 0, true
	m.draw()
}

// Add counts n more bytes. It draws the line at most once each second.
func (m *Meter) Add(n int) {
	if m == nil || !m.active {
		return
	}
	m.at += int64(n)
	if m.Now().Sub(m.update) >= time.Second {
		m.draw()
	}
}

// Stop ends the line.
func (m *Meter) Stop() {
	if m == nil || !m.active {
		return
	}
	if m.last != m.size {
		m.draw()
	}
	m.active = false
	_, _ = io.WriteString(m.W, "\n")
}

// draw draws the line.
func (m *Meter) draw() {
	start := m.last
	if start == 0 {
		start = m.from
	}
	moved := m.at - start
	m.last = m.at
	now := m.Now()
	left := m.size - m.at
	elapsed := now.Sub(m.update)
	if left <= 0 {
		elapsed = now.Sub(m.begin)
		moved = m.size - m.from
		m.speed = 0
	}
	cur := float64(moved)
	if elapsed > 0 {
		cur = float64(moved) / elapsed.Seconds()
	}
	if m.speed != 0 {
		cur = m.speed*0.9 + cur*0.1
	}
	m.speed = cur
	m.update = now
	cols := min(m.Columns(), 512)
	if cols <= 0 {
		cols = 80
	}
	p := &Printer{UTF8: m.UTF8}
	line := " "
	if n := cols + 1 - 36; n > 0 {
		name, w := p.fit(m.name, n)
		line += name + strings.Repeat(" ", n-w)
	}
	percent := 100
	if m.size != 0 && m.at != m.size {
		percent = int(float64(m.at) / float64(m.size) * 100)
	}
	line += fmt.Sprintf(" %3d%% %s %s/s ", percent, meterSize(m.at), meterRate(int64(m.speed)))
	if moved == 0 {
		m.stalled += elapsed
	} else {
		m.stalled = 0
	}
	switch {
	case m.stalled >= 5*time.Second:
		line += "- stalled -"
	case int64(m.speed) == 0 && left > 0:
		line += "  --:-- ETA"
	default:
		sec, end := int64(elapsed.Seconds()), "    "
		if left > 0 {
			sec, end = left/int64(m.speed), " ETA"
		}
		if h := sec / 3600; h != 0 {
			line += fmt.Sprintf("%d:%02d:%02d%s", h, sec/60%60, sec%60, end)
		} else {
			line += fmt.Sprintf("  %02d:%02d%s", sec/60, sec%60, end)
		}
	}
	line, _ = p.fit(line, cols)
	_, _ = io.WriteString(m.W, "\r"+line[min(1, len(line)):])
}

// meterUnits holds the units of the meter.
const meterUnits = " KMGT"

// meterSize returns the size n in six columns.
func meterSize(n int64) string {
	i := 0
	for ; n >= 10000 && i < len(meterUnits)-1; i++ {
		n = (n + 512) / 1024
	}
	end := " "
	if i > 0 {
		end = "B"
	}
	return fmt.Sprintf("%4d%c%s", n, meterUnits[i], end)
}

// meterRate returns the rate n, in bytes for each second, with one digit
// after the point.
func meterRate(n int64) string {
	n *= 100
	i := 0
	for ; n >= 100*1000 && i < len(meterUnits)-1; i++ {
		n = (n + 512) / 1024
	}
	if i == 0 {
		i++
		n = (n + 512) / 1024
	}
	return fmt.Sprintf("%3d.%1d%cB", (n+5)/100, (n+5)/10%10, meterUnits[i])
}
