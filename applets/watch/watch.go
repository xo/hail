// Package watch is the applet watch, which follows watch of procps-ng
// (D47, D51). It runs a command again and again through inv.Runner, and
// shows its output. On a terminal it draws the screen. On another output it
// writes each run after the last, as -f does, so that a test can drive it
// with a fake clock and a fake runner.
package watch

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Watch is the applet watch.
var Watch = &applet.Command{Name: "watch", Run: run}

// The statuses of watch.
const (
	statusFailure = 1
	statusExec    = 4
)

// options holds the options of watch.
type options struct {
	interval           float64
	beep, errexit, chg bool
	follow, noTitle    bool
	noWrap, exec       bool
	precise, color     bool
	diff, permanent    bool
	equal              int
}

// parseInterval reads the seconds s, as watch reads -n and WATCH_INTERVAL.
// Blanks alone are 0. An empty s fails without a cause, and another bad s
// fails with EINVAL. An interval below 0.1 seconds is 0.1.
func parseInterval(s string) (float64, error) {
	if s == "" {
		return 0, errEmpty
	}
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" {
		return 0.1, nil
	}
	// The number has digits with a point or a comma, and no exponent.
	if !regexp.MustCompile(`^[+-]?([0-9]+([.,][0-9]*)?|[.,][0-9]+)$`).MatchString(t) {
		return 0, syscall.EINVAL
	}
	v, _ := strconv.ParseFloat(strings.Replace(t, ",", ".", 1), 64)
	return max(v, 0.1), nil
}

// errEmpty is the error of an empty number, which watch writes without a
// cause.
var errEmpty = errors.New("empty number")

// intervalError writes the error err of the interval s after the text
// what, as watch does.
func intervalError(inv *applet.Invocation, what, s string, err error) {
	if errors.Is(err, errEmpty) {
		inv.Errorf("%s: '%s'", what, s)
		return
	}
	inv.Errorf("%s: '%s': %s", what, s, applet.ErrorText(err))
}

// run runs watch.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{interval: 2}
	// watch reads WATCH_INTERVAL before its options, and refuses a bad
	// one even before --help.
	if s, ok := inv.Env.Lookup("WATCH_INTERVAL"); ok {
		v, err := parseInterval(s)
		if err != nil {
			intervalError(inv, "Could not parse interval from WATCH_INTERVAL", s, err)
			return applet.Exit(statusFailure)
		}
		o.interval = v
	}
	interval := func(_ *ox.Context, s string) error {
		v, err := parseInterval(s)
		if err != nil {
			intervalError(inv, "failed to parse argument", s, err)
			return &applet.Stop{Status: statusFailure}
		}
		o.interval = v
		return nil
	}
	equal := func(_ *ox.Context, s string) error {
		n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 32)
		if err != nil {
			inv.Errorf("failed to parse argument: '%s'", s)
			return &applet.Stop{Status: statusFailure}
		}
		// watch of procps-ng 4.0.7 ended after one repeat for a count
		// of 0 or below, as for 1.
		o.equal = int(max(n, 1))
		return nil
	}
	diff := func(_ *ox.Context, s string) error {
		o.diff = true
		o.permanent = o.permanent || s != "" && s != "true"
		return nil
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a command again and again, and show its output",
		Operands:      "COMMAND",
		Status:        statusFailure,
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "v",
		Flags: ox.Flags().
			Bool("beep", "beep when the command exits with a status other than 0", ox.Short("b"), ox.Bind(&o.beep)).
			Bool("color", "pass the colors of the command through", ox.Short("c"), ox.Bind(&o.color)).
			Hook("no-color", "show the colors of the command as text", func(*ox.Context) { o.color = false }, ox.Short("C")).
			Var("differences", "show what changed since the last run, or since the first with permanent", ox.HookT, ox.Default(diff), ox.OptionalValue(""), ox.Short("d"), ox.Spec("[permanent]")).
			Bool("errexit", "exit when the command exits with a status other than 0", ox.Short("e"), ox.Bind(&o.errexit)).
			Bool("follow", "write each run after the last, and do not clear the screen", ox.Short("f"), ox.Bind(&o.follow)).
			Bool("chgexit", "exit when the output of the command changes", ox.Short("g"), ox.Bind(&o.chg)).
			Var("equexit", "exit when the output does not change for CYCLES runs", ox.HookT, ox.Default(equal), ox.Short("q"), ox.Spec("CYCLES")).
			Var("interval", "wait SECS seconds between runs", ox.HookT, ox.Default(interval), ox.Short("n"), ox.Spec("SECS")).
			Bool("precise", "count the time of the command in the interval", ox.Short("p"), ox.Bind(&o.precise)).
			Bool("no-rerun", "do not run the command again when the window changes", ox.Short("r")).
			String("shotsdir", "the folder for pictures of the screen", ox.Short("s"), ox.Spec("DIR")).
			Bool("no-title", "show no header", ox.Short("t"), ox.Bind(&o.noTitle)).
			Bool("no-wrap", "cut long lines in place of wrapping them", ox.Short("w"), ox.Bind(&o.noWrap)).
			Bool("exec", "run the command itself, in place of sh -c", ox.Short("x"), ox.Bind(&o.exec)),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(statusFailure, "")
	}
	argv := []string{"sh", "-c", strings.Join(operands, " ")}
	if o.exec {
		argv = operands
	}
	w := &watcher{inv: inv, o: o, argv: argv, title: strings.Join(operands, " "), out: bufio.NewWriter(inv.Stdout), numbers: inv.Numbers()}
	return w.loop(ctx)
}

// watcher holds a run of watch.
type watcher struct {
	inv   *applet.Invocation
	o     options
	argv  []string
	title string
	// numbers gives the decimal sign of the title.
	numbers numeric.Locale
	out     *bufio.Writer
	loc     *time.Location
	host    string
	// screen says that the output is a terminal of cols columns and
	// rows rows.
	screen     bool
	cols, rows int
	// first holds the first output, for -d permanent, and changed the
	// places that changed since.
	first   []string
	changed map[[2]int]bool
	// sess is the session of the terminal of the screen, or nil.
	sess *applet.Session
}

// loop runs the command until a condition of an option ends it, or until
// ctx ends.
func (w *watcher) loop(ctx context.Context) applet.Result {
	inv := w.inv
	if inv.Runner == nil {
		inv.Errorf("unable to execute '%s': %s", w.argv[0], applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(statusExec)
	}
	w.setup()
	if w.screen {
		w.enterScreen()
		defer w.leaveScreen()
		// A session of the terminal gives the resizes and the stops in
		// the wait between runs (W128). It reads no keys.
		if sess, err := inv.OpenSession(nil, inv.Stdout); err == nil {
			w.sess = sess
			defer func() {
				if w.sess != nil {
					_ = w.sess.Close()
				}
			}()
		}
	}
	var last []byte
	same := 0
	for n := 0; ; n++ {
		start := inv.Now()
		output, status, err := w.runOnce(ctx)
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if err != nil {
			inv.Errorf("unable to execute '%s': %s", w.argv[0], applet.ErrorText(err))
			return applet.Exit(statusExec)
		}
		took := inv.Now().Sub(start)
		w.draw(start, took, output, last, status, n)
		if err := w.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		switch {
		case w.o.errexit && status != 0:
			w.errExit(ctx)
			return applet.Exit(status)
		case w.o.chg && n > 0 && !bytes.Equal(output, last):
			return applet.Exit(0)
		}
		if n > 0 && bytes.Equal(output, last) {
			same++
		} else {
			same = 0
		}
		if w.o.equal > 0 && same >= w.o.equal {
			return applet.Exit(0)
		}
		last = output
		wait := time.Duration(w.o.interval * float64(time.Second))
		if w.o.precise {
			wait = max(wait-inv.Now().Sub(start), 0)
		}
		if err := w.sleep(ctx, wait); errors.Is(err, errHangup) {
			return applet.Killed(applet.SIGHUP)
		} else if err != nil {
			return applet.Canceled(ctx)
		}
	}
}

// errHangup says that the terminal hung up.
var errHangup = errors.New("the terminal hung up")

// enterScreen goes to the screen of full-screen programs, and hides the
// cursor.
func (w *watcher) enterScreen() {
	w.out.WriteString("\x1b[?1049h\x1b[?25l")
}

// leaveScreen shows the cursor, goes back to the screen of the shell, and
// writes the output.
func (w *watcher) leaveScreen() {
	w.out.WriteString("\x1b[?25h\x1b[?1049l")
	_ = w.out.Flush()
}

// sleep waits for the time d between runs. A resize takes the new size and
// ends the wait, as SIGWINCH ends the sleep of watch of procps-ng, so that
// the next run comes at once. A stop leaves the screen until watch goes on,
// and the resume ends the wait. sleep returns errHangup when the terminal
// hangs up.
func (w *watcher) sleep(ctx context.Context, d time.Duration) error {
	if w.sess == nil {
		return w.inv.Sleep(ctx, d)
	}
	// The bound holds even when the session gives events without end.
	for range 1 << 20 {
		ev, err := w.sess.Next(ctx, d)
		if err != nil {
			return err
		}
		switch ev.Kind {
		case applet.EventTimeout:
			return nil
		case applet.EventResize:
			if ev.Size.Cols > 0 && ev.Size.Rows > 0 {
				w.cols, w.rows = int(ev.Size.Cols), int(ev.Size.Rows)
			}
			return nil
		case applet.EventStop:
			w.leaveScreen()
		case applet.EventResume:
			w.enterScreen()
			return nil
		case applet.EventHangup:
			return errHangup
		}
	}
	return nil
}

// setup reads the size of the terminal, the name of the host and the time
// zone.
func (w *watcher) setup() {
	inv := w.inv
	if ws, err := inv.TerminalSize(1); err == nil && ws.Cols > 0 && ws.Rows > 0 {
		w.screen, w.cols, w.rows = true, int(ws.Cols), int(ws.Rows)
	}
	if sys := inv.Host.System; sys != nil {
		if u, err := sys.Uname(); err == nil {
			w.host = u.Nodename
		}
	}
	w.loc = inv.Zone()
}

// runOnce runs the command, with its standard output and its standard
// error in one buffer, and returns the buffer and the status.
func (w *watcher) runOnce(ctx context.Context) ([]byte, int, error) {
	buf := new(lockedBuffer)
	sub := *w.inv
	sub.Stdin, sub.Stdout, sub.Stderr = strings.NewReader(""), buf, buf
	res, err := w.inv.Runner.Run(ctx, &sub, w.argv)
	buf.mu.Lock()
	defer buf.mu.Unlock()
	return bytes.Clone(buf.buf.Bytes()), res.Status, err
}

// lockedBuffer is a buffer for both outputs of the command. The runner of
// a process gives the child one pipe for both, as watch of procps does, so
// that the buffer gets the writes in their order. Another runner can write
// from two tasks.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// header returns the line of the title: the interval and the command on
// the left, and the host and the time on the right, in width columns, or
// apart by two spaces when width is 0.
func (w *watcher) header(now time.Time, width int) string {
	left := "Every " + w.numbers.Fixed(w.o.interval, 1) + "s: " + w.title
	right := now.In(w.loc).Format("Mon Jan _2 15:04:05 2006")
	if w.host != "" {
		right = w.host + ": " + right
	}
	if width == 0 {
		return left + "  " + right
	}
	room := width - len(right) - 1
	switch {
	case room < 4:
		return truncate(left, width)
	case len(left) > room:
		left = left[:room-1] + "…"
	}
	return left + strings.Repeat(" ", max(width-len([]rune(left))-len(right), 1)) + right
}

// truncate cuts s at n bytes.
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// draw shows one run: its title, unless -t, and its output.
func (w *watcher) draw(now time.Time, took time.Duration, output, last []byte, status, n int) {
	if w.o.beep && status != 0 {
		w.out.WriteString("\a")
	}
	if !w.screen {
		if !w.o.noTitle {
			w.out.WriteString(w.header(now, 0))
			w.out.WriteString("\n\n")
		}
		w.out.Write(output)
		return
	}
	lines := w.layout(output)
	if w.o.follow && n > 0 {
		for _, l := range lines {
			w.out.WriteString("\r\n")
			w.out.WriteString(l)
		}
		return
	}
	w.out.WriteString("\x1b[H\x1b[2J")
	top := 0
	if !w.o.noTitle {
		w.out.WriteString(truncate(w.header(now, w.cols), w.cols*4))
		w.out.WriteString("\r\n")
		run := fmt.Sprintf("in %ss (%d)", w.numbers.Fixed(took.Seconds(), 3), status)
		if took < time.Millisecond {
			run = fmt.Sprintf("in <0%s001s (%d)", w.numbers.Decimal(), status)
		}
		w.out.WriteString(strings.Repeat(" ", max(w.cols-len(run), 0)) + truncate(run, w.cols))
		w.out.WriteString("\r\n")
		top = 2
	}
	var old []string
	if w.o.diff {
		old = w.layout(last)
		if w.o.permanent {
			if w.first == nil {
				w.first, w.changed = lines, make(map[[2]int]bool)
			}
			old = w.first
		}
	}
	for i, l := range lines {
		if top+i >= w.rows {
			break
		}
		if i > 0 {
			w.out.WriteString("\r\n")
		}
		if !w.o.diff || n == 0 {
			w.out.WriteString(l)
			continue
		}
		w.writeDiff(i, l, old)
	}
}

// writeDiff writes the line i of the output, l, with each character that
// differs from old in reverse video.
func (w *watcher) writeDiff(i int, l string, old []string) {
	var prev []rune
	if i < len(old) {
		prev = []rune(old[i])
	}
	for j, r := range []rune(l) {
		differs := j >= len(prev) || prev[j] != r
		if w.o.permanent {
			if differs {
				w.changed[[2]int{i, j}] = true
			}
			differs = w.changed[[2]int{i, j}]
		}
		if differs {
			w.out.WriteString("\x1b[7m" + string(r) + "\x1b[m")
		} else {
			w.out.WriteRune(r)
		}
	}
}

// layout splits the output into the lines of the screen: wrapped at the
// width of the terminal, or cut with -w. A tab goes to the next multiple
// of 8. Another control character shows as nothing. With -c, a sequence
// of the colors, ESC [ ... m, goes to the terminal and takes no column.
func (w *watcher) layout(output []byte) []string {
	var lines []string
	text := strings.TrimSuffix(string(output), "\n")
	if text == "" {
		return nil
	}
	for _, l := range strings.Split(text, "\n") {
		var b strings.Builder
		col := 0
		put := func(s string, width int) {
			if col+width > w.cols {
				if w.o.noWrap {
					return
				}
				lines = append(lines, b.String())
				b.Reset()
				col = 0
			}
			b.WriteString(s)
			col += width
		}
		rs := []rune(l)
		for i := 0; i < len(rs); i++ {
			r := rs[i]
			switch {
			case r == '\t':
				put(" ", 1)
				for col%8 != 0 && col < w.cols {
					put(" ", 1)
				}
			case r == 0x1b && w.o.color && i+1 < len(rs) && rs[i+1] == '[':
				j := i + 2
				for j < len(rs) && (rs[j] >= '0' && rs[j] <= '9' || rs[j] == ';' || rs[j] == ':') {
					j++
				}
				if j < len(rs) && rs[j] == 'm' {
					b.WriteString(string(rs[i : j+1]))
				}
				i = j
			case r < ' ' || r == 0x7f:
			default:
				put(string(r), 1)
			}
		}
		lines = append(lines, b.String())
	}
	return lines
}

// errExit tells that the command failed. On a terminal it waits for a key,
// which it reads through a session of the terminal of the standard input,
// one key at a time.
func (w *watcher) errExit(ctx context.Context) {
	if !w.screen {
		return
	}
	const msg = "\r\n\x1b[7mcommand exit with a non-zero status, press a key to exit\x1b[m"
	w.out.WriteString(msg)
	_ = w.out.Flush()
	if w.sess != nil {
		_ = w.sess.Close()
		w.sess = nil
	}
	sess, err := w.inv.OpenSession(w.inv.Stdin, w.inv.Stdout)
	if err != nil {
		return
	}
	defer sess.Close()
	if w.inv.IsTerminal(0) {
		_ = sess.SetMode(applet.Mode{Signals: true, Newline: true, Flow: true})
	}
	// The bound holds even when the session gives events without end.
	for range 1 << 20 {
		ev, err := sess.Next(ctx, -1)
		if err != nil {
			return
		}
		switch ev.Kind {
		case applet.EventInput, applet.EventHangup:
			return
		case applet.EventStop:
			w.leaveScreen()
		case applet.EventResume:
			w.enterScreen()
			w.out.WriteString(msg)
			_ = w.out.Flush()
		}
	}
}
