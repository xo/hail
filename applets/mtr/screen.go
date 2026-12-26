package mtr

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

const (
	// frameWait is the shortest time between two frames, so that many
	// answers make one frame.
	frameWait = 50 * time.Millisecond
	// modes is the number of the views of the screen: the statistics, and
	// three charts.
	modes = 4
	// maxInput is the most characters of a value that the user types.
	maxInput = 32
	// chartName is the width of the names beside a chart, and chartLeft
	// the column where the chart starts.
	chartName, chartLeft = 24, 30
	// scrollStep is how many routers the keys + and - move the list.
	scrollStep = 5
)

// The sequences that change the look of the text.
const (
	bold  = "\x1b[1m"
	plain = "\x1b[m"
)

// screen shows a run on the terminal, and reads its keys.
type screen struct {
	quietView
	t    *tracer
	sess *applet.Session
	keys *keyboard

	rows, cols int
	// mode is the view, compact hides the head, and jitter shows the
	// fields of jitterOrder.
	mode            int
	compact, jitter bool
	// top is the first router of the list, from 0.
	top int
	// help is true while the screen shows the keys.
	help bool
	// ask is the question at the top of the screen, or nil, and input what
	// the user typed.
	ask   *question
	input string
	// quit is true when the user ended mtr.
	quit bool
	// drawn is the time of the last frame, and dirty says that the frame is
	// old.
	drawn time.Time
	dirty bool
	// open is true while the screen of mtr shows, and stopped while the job
	// of mtr is stopped.
	open, stopped bool
}

// question asks for a value on the screen.
type question struct {
	label, hint string
	// value gives the value that is in force, and set takes a new one. A
	// value that is wrong changes nothing.
	value func(o *options) string
	set   func(ctx context.Context, s *screen, v string) error
}

// newScreen opens the terminal and draws the first frame.
func newScreen(ctx context.Context, t *tracer) (*screen, error) {
	s := &screen{t: t, mode: t.o.mode, rows: 24, cols: 80, dirty: true}
	sess, err := t.inv.OpenSession(t.inv.Stdin, t.inv.Stdout)
	if err != nil {
		return nil, err
	}
	s.sess = sess
	if err := sess.SetMode(applet.Mode{Suspend: true, Newline: true}); err != nil {
		_ = sess.Close()
		return nil, err
	}
	if ws, err := sess.Size(); err == nil {
		s.resize(ws)
	}
	s.enter()
	s.keys = newKeyboard(ctx, sess, t.wake)
	return s, nil
}

// resize takes the size ws of the window.
func (s *screen) resize(ws applet.WinSize) {
	if ws.Rows > 0 && ws.Cols > 0 {
		s.rows, s.cols = int(ws.Rows), int(ws.Cols)
	}
	s.dirty = true
}

// enter goes to the screen of full-screen programs.
func (s *screen) enter() {
	s.open, s.dirty = true, true
	s.t.printf("\x1b[?1049h\x1b[?25l")
}

// leave goes back to the screen of the shell.
func (s *screen) leave() {
	if s.open {
		s.open = false
		s.t.printf("\x1b[?25h\x1b[?1049l")
	}
	_ = s.t.out.Flush()
}

// close gives the terminal back. It is safe to call more than once.
func (s *screen) close() {
	s.leave()
	s.keys.close()
	_ = s.sess.Close()
}

// answered makes the frame old.
func (s *screen) answered(int, uint16, bool) { s.dirty = true }

// sent makes the frame old.
func (s *screen) sent(int, uint16) { s.dirty = true }

// finish does nothing: the screen goes away at the end.
func (s *screen) finish() {}

// update draws a frame, when the last one is old.
func (s *screen) update() {
	now := s.t.inv.Now()
	if !s.dirty || now.Sub(s.drawn) < frameWait && !s.drawn.IsZero() {
		return
	}
	s.drawn, s.dirty = now, false
	s.draw()
}

// until returns the end of the next wait, which is end or the time of the
// next frame.
func (s *screen) until(now, end time.Time) time.Time {
	if f := s.drawn.Add(frameWait); s.dirty && f.Before(end) {
		if f.Before(now) {
			return now
		}
		return f
	}
	return end
}

// events acts on what the terminal gave. It returns false when mtr must end.
func (s *screen) events(ctx context.Context) bool {
	for !s.quit {
		ev, ok := s.keys.next(ctx, s.stopped)
		if !ok {
			// The names come from tasks, so a wake can bring one.
			name, info := s.t.names.changed(), s.t.info.changed()
			s.dirty = name || info || s.dirty
			return true
		}
		switch ev.Kind {
		case applet.EventInput:
			for _, b := range ev.Input {
				s.key(ctx, b)
			}
		case applet.EventResize:
			s.resize(ev.Size)
		case applet.EventStop:
			// The session stops at the next wait of the keyboard, so mtr
			// waits for the next event before it does anything else.
			s.leave()
			s.stopped = true
		case applet.EventResume:
			s.stopped = false
			s.enter()
			if ws, err := s.sess.Size(); err == nil {
				s.resize(ws)
			}
		case applet.EventHangup:
			s.quit = true
		}
		s.keys.done()
	}
	return false
}

// key acts on the key b.
func (s *screen) key(ctx context.Context, b byte) {
	s.dirty, s.drawn = true, time.Time{}
	t := s.t
	switch {
	case b == 3:
		// Ctrl-C ends mtr in each view.
		s.quit = true
		return
	case s.ask != nil:
		s.typed(ctx, b)
		return
	case s.help:
		s.help = false
		return
	}
	if q, ok := questions[b]; ok {
		s.ask, s.input = &q, ""
		return
	}
	switch b {
	case 'q':
		s.quit = true
	case '?', 'h':
		s.help = true
	case 'p':
		t.paused = true
	case ' ':
		if t.paused {
			t.paused, t.next = false, t.inv.Now()
		}
	case 'd':
		s.mode = (s.mode + 1) % modes
	case 'c':
		s.compact = !s.compact
	case 'n':
		if t.o.numeric = !t.o.numeric; !t.o.numeric {
			for i := range t.hops {
				for _, a := range t.hops[i].addrs {
					t.names.ask(ctx, a)
				}
			}
		}
	case 'a':
		t.o.both = !t.o.both
	case 'y':
		// The key goes through the fields, and then shows none.
		n := t.o.info + 1
		if n == len(infos) {
			n = noInfo
		}
		t.showInfo(ctx, n)
	case 'z':
		n := networkInfo
		if t.o.info == networkInfo {
			n = noInfo
		}
		t.showInfo(ctx, n)
	case 'r':
		t.reset()
	case 'j':
		s.jitter = !s.jitter
	case '+':
		if s.top+scrollStep < t.count()-t.o.first+1 {
			s.top += scrollStep
		}
	case '-':
		s.top = max(s.top-scrollStep, 0)
	}
}

// typed takes the key b for the question.
func (s *screen) typed(ctx context.Context, b byte) {
	switch {
	case b == '\r' || b == '\n':
		if s.input != "" {
			// A wrong value changes nothing.
			_ = s.ask.set(ctx, s, s.input)
		}
		s.ask = nil
	case b == 0x1b:
		s.ask = nil
	case b == 0x7f || b == '\b':
		s.input = s.input[:max(len(s.input)-1, 0)]
	case b >= ' ' && b < 0x7f && len(s.input) < maxInput:
		s.input += string(rune(b))
	}
}

// whole returns the number of the value v from lo to hi.
func whole(v string, lo, hi int) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err == nil && (n < lo || n > hi) {
		err = strconv.ErrRange
	}
	return n, err
}

// questions holds the question of each key that asks for a value.
var questions = map[byte]question{
	'i': {
		label: "Seconds between two requests to a router",
		value: func(o *options) string { return strconv.FormatFloat(o.interval.Seconds(), 'g', -1, 64) },
		set: func(_ context.Context, s *screen, v string) error {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || !(f > 0 && f <= 86400) || f < 1 && !isRoot(s.t.inv) {
				return strconv.ErrRange
			}
			s.t.o.interval = max(time.Duration(f*float64(time.Second)), time.Millisecond)
			s.t.step = s.t.o.interval / time.Duration(max(s.t.count(), 1))
			return nil
		},
	},
	'f': {
		label: "First time to live",
		value: func(o *options) string { return strconv.Itoa(o.first) },
		set: func(_ context.Context, s *screen, v string) error {
			n, err := whole(v, 1, s.t.o.last)
			if err == nil {
				s.t.o.first = n
				s.t.at, s.top = max(s.t.at, n-1), 0
			}
			return err
		},
	},
	'm': {
		label: "Last time to live",
		value: func(o *options) string { return strconv.Itoa(o.last) },
		set: func(_ context.Context, s *screen, v string) error {
			n, err := whole(v, s.t.o.first, maxHops)
			if err == nil {
				s.t.o.last = n
				if s.t.at >= n {
					s.t.at = s.t.o.first - 1
				}
			}
			return err
		},
	},
	's': {
		label: "Size of a packet",
		hint:  fmt.Sprintf("From %d to %d bytes. A negative size is the limit of a random one.", minSize, maxSize),
		value: func(o *options) string { return strconv.Itoa(o.size) },
		set: func(_ context.Context, s *screen, v string) error {
			n, err := whole(v, -maxSize, maxSize)
			if err == nil && validSize(n) {
				s.t.o.size = n
			}
			return err
		},
	},
	'b': {
		label: "Byte that fills a packet",
		hint:  "From 0 to 255. A negative number gives random bytes.",
		value: func(o *options) string { return strconv.Itoa(o.pattern) },
		set: func(_ context.Context, s *screen, v string) error {
			n, err := whole(v, -255, 255)
			if err == nil {
				s.t.o.pattern = n
			}
			return err
		},
	},
	'Q': {
		label: "Type of service",
		hint:  "From 0 to 255.",
		value: func(o *options) string { return strconv.Itoa(o.tos) },
		set: func(ctx context.Context, s *screen, v string) error {
			n, err := whole(v, 0, 255)
			if err != nil {
				return err
			}
			old, sock := s.t.o.tos, s.t.sock
			s.t.o.tos = n
			// The type of service belongs to the socket.
			if err := s.t.open(ctx); err != nil {
				s.t.o.tos = old
				return err
			}
			clear(s.t.probes)
			return sock.Close()
		},
	},
	'o': {
		label: "Fields",
		value: func(o *options) string { return o.order },
		set: func(_ context.Context, s *screen, v string) error {
			if text := checkOrder(v); text != "" {
				return strconv.ErrSyntax
			}
			s.t.o.order, s.jitter = v, false
			return nil
		},
	},
}

// helpText is the text of the key h.
var helpText = []string{
	"The keys of mtr:",
	"",
	"  h ?    show this text",
	"  q      end mtr",
	"  p      stop to send, until the space bar",
	"  r      forget all numbers and start again",
	"  d      go to the next view: the numbers, and three charts",
	"  j      change between the times and the jitter",
	"  o      choose the fields",
	"  n      show names, or addresses only",
	"  a      show the names with their addresses",
	"  y      show the next field of the owner of each address, or none",
	"  z      show or hide the number of the network of each address",
	"  c      hide or show the head of the screen",
	"  + -    move the list down or up",
	"  i      set the seconds between two requests",
	"  f m    set the first or the last time to live",
	"  s b Q  set the size, the byte or the type of service of a packet",
	"",
}

// frame collects the lines of a frame.
type frame struct {
	b          strings.Builder
	rows, cols int
	line       int
}

// text writes the line s, whose first characters look as look says. It cuts
// the line at the edge of the window, and drops a line below it.
func (f *frame) text(look, s string) {
	f.parts(part{look, s})
}

// part is a text with one look.
type part struct{ look, text string }

// parts writes a line of the parts ps. Each character of the text takes one
// column.
func (f *frame) parts(ps ...part) {
	if f.line >= f.rows {
		return
	}
	if f.line > 0 {
		f.b.WriteString("\n")
	}
	f.line++
	left := f.cols
	for _, p := range ps {
		r := []rune(p.text)
		r = r[:min(len(r), left)]
		left -= len(r)
		if p.look != "" && len(r) > 0 {
			f.b.WriteString(p.look + string(r) + plain)
			continue
		}
		f.b.WriteString(string(r))
	}
	if left > 0 {
		f.b.WriteString("\x1b[K")
	}
}

// draw draws a frame.
func (s *screen) draw() {
	if !s.open {
		return
	}
	f := &frame{rows: s.rows, cols: s.cols}
	switch {
	case s.help:
		f.text(bold, s.title())
		for _, l := range helpText {
			f.text("", l)
		}
		f.text("", "y and z send the addresses to the DNS service "+s.t.provider()+".")
		f.text("", "Press a key to go back.")
	default:
		s.head(f)
		if s.ask != nil && s.ask.label == "Fields" {
			f.text("", "")
			for _, fd := range fields {
				f.text("", fmt.Sprintf("  %c  %s", fd.key, fd.about))
			}
			break
		}
		if s.mode == 0 {
			s.numbers(f)
		} else {
			s.chart(f)
		}
	}
	s.t.printf("\x1b[H%s\x1b[J", f.b.String())
}

// title returns the first line.
func (s *screen) title() string {
	title := "My traceroute  [v" + version + "]"
	return strings.Repeat(" ", max((s.cols-len(title)+1)/2, 0)) + title
}

// head writes the lines above the list.
func (s *screen) head(f *frame) {
	if !s.compact || s.ask != nil {
		f.text(bold, s.title())
		t := s.t
		at := t.clockText(t.inv.Now())
		way := fmt.Sprintf("%s (%s) -> %s (%s)", t.local, t.sock.Local, applet.SafeName(t.host), t.dst)
		width := max(s.cols-len(at)-1, 0)
		f.text("", fmt.Sprintf("%-*.*s%s", width, width, way, at))
	}
	switch {
	case s.ask != nil:
		v := s.input
		if v == "" {
			v = s.ask.value(&s.t.o)
		}
		f.parts(part{bold, s.ask.label + ": "}, part{"", v})
		f.text("", s.ask.hint)
	case s.compact:
	case s.t.paused:
		f.parts(part{bold, "Paused. "}, part{"", "Press the space bar to go on."})
	default:
		f.parts(part{"", "Keys:  "}, part{bold, "H"}, part{"", "elp   "}, part{bold, "D"}, part{"", "isplay mode   "},
			part{bold, "R"}, part{"", "estart statistics   "}, part{bold, "O"}, part{"", "rder of fields   "}, part{bold, "q"}, part{"", "uit"})
	}
}

// order returns the fields that the screen shows.
func (s *screen) order() []field {
	if s.jitter {
		return orderOf(jitterOrder)
	}
	return orderOf(s.t.o.order)
}

// shown returns the numbers of the first router and of the one after the
// last one of the list.
func (s *screen) shown() (first, end int) {
	first, end = s.t.o.first-1, s.t.count()
	return min(first+s.top, max(end-1, first)), end
}

// waiting is the text of a router that gave no answer yet.
const waiting = "(waiting for reply)"

// numbers writes the list with the statistics.
func (s *screen) numbers(f *frame) {
	fs := s.order()
	titles := header(fs)
	left := max(s.cols-len(titles)-1, 5)
	if s.ask == nil && !s.compact {
		line := strings.Repeat(" ", left)
		if len(titles) >= 33 {
			line += fmt.Sprintf("   %-22s%s", "Packets", "Pings")
		}
		f.text(bold, line)
	}
	f.text(bold, fmt.Sprintf("%-*.*s%s", left, left, " Host", titles))
	first, end := s.shown()
	for i := first; i < end; i++ {
		h := &s.t.hops[i]
		number := part{"", fmt.Sprintf("%2d. ", i+1)}
		switch {
		case !h.addr.IsValid():
			f.parts(number, part{bold, waiting})
			continue
		case h.failure != "":
			f.parts(number, part{bold, "(" + h.failure + ")"})
			continue
		}
		width := max(left-4, 0)
		name := part{"", fmt.Sprintf("%-*.*s", width, width, s.t.infoCell(h.addrs[0])+s.t.name(h.addrs[0]))}
		if n := h.done() - (h.sent - len(h.times)); n > 0 && h.times[n-1] == noAnswer {
			// The router stopped to answer.
			name.look = bold
		}
		f.parts(number, name, part{"", h.row(fs)})
		for _, a := range h.addrs[1:] {
			f.text("", "    "+s.t.infoCell(a)+s.t.name(a))
		}
	}
}

// chartMarks holds the marks of the times in a chart, from the shortest to
// the longest, and chartLooks their colors.
const chartMarks = ".123abc>"

var chartLooks = [len(chartMarks)]string{
	"", "\x1b[32m", "\x1b[1;32m", "\x1b[1;33m", "\x1b[1;35m", "\x1b[35m", "\x1b[31m", "\x1b[1;31m",
}

// scale returns the limits of the marks: the squares of eighths between the
// shortest and the longest time of the routers from first to end.
func (s *screen) scale(first, end int) (limits [len(chartMarks) - 1]int64) {
	low, high := int64(-1), int64(0)
	for i := first; i < end; i++ {
		for _, v := range s.t.hops[i].times {
			if v == noAnswer {
				continue
			}
			if low < 0 || v < low {
				low = v
			}
			high = max(high, v)
		}
	}
	low = max(low, 0)
	for i := range limits {
		n := int64(i + 1)
		limits[i] = low + (high-low)*n*n/64
	}
	return limits
}

// level returns the number of the mark of the time v.
func level(v int64, limits [len(chartMarks) - 1]int64) int {
	for i, l := range limits {
		if v <= l {
			return i
		}
	}
	return len(limits)
}

// chart writes the list with the last times of each router: with the marks
// . and > in the mode 1, with a mark for each time in the mode 2, and with
// two times in each character of braille in the mode 3.
func (s *screen) chart(f *frame) {
	first, end := s.shown()
	limits := s.scale(first, end)
	name, left := chartName, chartLeft
	if n := s.t.o.info; n != noInfo {
		name += infos[n].width
		left += infos[n].width
	}
	width := max(s.cols-left, 1)
	if s.ask == nil && !s.compact {
		f.text("", "")
	}
	f.text(bold, fmt.Sprintf("%*sLast %3d pings", left-1, "", width))
	for i := first; i < end; i++ {
		h := &s.t.hops[i]
		number, label := part{"", fmt.Sprintf("%2d. ", i+1)}, part{"", s.t.infoCell(h.addr) + s.t.name(h.addr)}
		if !h.addr.IsValid() {
			label = part{bold, waiting}
		} else if h.failure != "" {
			label = part{bold, "(" + h.failure + ")"}
		}
		label.text = fmt.Sprintf("%-*.*s", name, name, label.text)
		marks := s.marks(h, limits, width)
		ps := []part{number, label, {"", strings.Repeat(" ", max(left-4-name+width-len(marks), 0))}}
		f.parts(append(ps, marks...)...)
	}
	f.text("", "")
	ps := []part{{bold, "Scale:"}, {"", "  "}}
	for i, l := range limits {
		mark := part{chartLooks[i], chartMarks[i : i+1]}
		if s.mode == modes-1 {
			mark.text = string(braille(i/2+1, i/2+1))
		}
		ps = append(ps, mark, part{"", fmt.Sprintf(":%d ms  ", l/1000)})
	}
	last := len(limits)
	f.parts(append(ps, part{chartLooks[last], chartMarks[last : last+1]})...)
}

// marks returns the last times of h as marks, one for each column. A request
// that still waits for its answer has no mark.
func (s *screen) marks(h *hop, limits [len(chartMarks) - 1]int64, width int) []part {
	per := 1
	if s.mode == modes-1 {
		per = 2
	}
	times := h.times
	if h.waiting && len(times) > 0 {
		times = times[:len(times)-1]
	}
	if n := width * per; len(times) > n {
		// An even number of times stays in its column.
		cut := len(times) - n
		times = times[cut+cut%per:]
	}
	var ps []part
	for len(times) > 0 {
		n := min(per, len(times))
		ps = append(ps, s.mark(times[:n], limits))
		times = times[n:]
	}
	return ps
}

// mark returns the mark of the times vs, which share one column.
func (s *screen) mark(vs []int64, limits [len(chartMarks) - 1]int64) part {
	most := 0
	for _, v := range vs {
		if v == noAnswer {
			return part{chartLooks[len(limits)], "?"}
		}
		most = max(most, level(v, limits))
	}
	look := chartLooks[most]
	switch {
	case s.mode == 1 && most == len(limits):
		return part{look, ">"}
	case s.mode == 1:
		return part{"", "."}
	case s.mode == 2:
		return part{look, chartMarks[most : most+1]}
	}
	dots := [2]int{}
	for i, v := range vs {
		dots[i] = level(v, limits)/2 + 1
	}
	return part{look, string(braille(dots[0], dots[1]))}
}

// braille returns the character of braille with left dots in its left
// column and right dots in its right one, from the bottom.
func braille(left, right int) rune {
	r := rune(0x2800)
	for i, bit := range []rune{0x40, 0x04, 0x02, 0x01} {
		if i < left {
			r |= bit
		}
	}
	for i, bit := range []rune{0x80, 0x20, 0x10, 0x08} {
		if i < right {
			r |= bit
		}
	}
	return r
}

// keyboard reads the events of a session in a task, and ends the wait of the
// network for each one.
type keyboard struct {
	wake   *waker
	task   *applet.Task
	cancel context.CancelFunc
	events chan applet.Event
	// turn lets the task wait for the next event.
	turn chan struct{}
}

// newKeyboard starts the task.
func newKeyboard(ctx context.Context, sess *applet.Session, w *waker) *keyboard {
	ctx, cancel := context.WithCancel(ctx)
	k := &keyboard{wake: w, cancel: cancel, events: make(chan applet.Event, 1), turn: make(chan struct{}, 1)}
	k.task = applet.Go(func() {
		for {
			ev, err := sess.Next(ctx, -1)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				// A terminal that fails is gone.
				ev = applet.Event{Kind: applet.EventHangup}
			}
			k.events <- ev
			w.wake()
			select {
			case <-k.turn:
			case <-ctx.Done():
				return
			}
			if ev.Kind == applet.EventHangup {
				return
			}
		}
	})
	return k
}

// next returns the next event, when there is one, and waits for it when wait
// is true. The caller calls done after it.
func (k *keyboard) next(ctx context.Context, wait bool) (applet.Event, bool) {
	if wait {
		select {
		case ev := <-k.events:
			return ev, true
		case <-ctx.Done():
			return applet.Event{}, false
		}
	}
	select {
	case ev := <-k.events:
		return ev, true
	default:
		return applet.Event{}, false
	}
}

// done lets the task go on after an event of next.
func (k *keyboard) done() {
	select {
	case k.turn <- struct{}{}:
	default:
	}
}

// close ends the task.
func (k *keyboard) close() {
	k.cancel()
	_ = k.task.Wait()
}
