// Package top is the applet top, which follows top of procps-ng (D47,
// D51). It reads the processes in /proc through the part Procs of the
// host. With -b, or on an output that is not a terminal, it writes each
// frame after the last, so that a test can drive it with a fake clock and
// a /proc in memory. On a terminal it draws the frames on the screen, and
// q and Enter end it. It reads the settings that its frames show from the
// file toprc of procps, and its key W writes the file as top of procps
// writes it.
package top

import (
	"bufio"
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Top is the applet top.
var Top = &applet.Command{Name: "top", Run: run}

// options holds the options of top.
type options struct {
	batch, cmdline, idle bool
	delay                float64
	iterations           int
	pids                 []int
	user                 string
	anyUser              bool
	width                int
	// widthEnv says that -w came without a width: the width comes from
	// COLUMNS and the rows from LINES.
	widthEnv  bool
	sort      string
	ascending bool
	unit      int
	// taskUnit is the unit of the memory of each process, from the file
	// of configuration. The key e changes it.
	taskUnit int
	// cumulative adds the time of the children that ended to the time of
	// each process: -S, and the key S.
	cumulative bool
	// maxTasks and irix come from the file of configuration.
	maxTasks int
	irix     bool
}

// fields holds the columns of the listing, in order.
var fields = []string{"PID", "USER", "PR", "NI", "VIRT", "RES", "SHR", "S", "%CPU", "%MEM", "TIME+", "COMMAND"}

// units holds the names of the units of the summary of memory.
var units = []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}

// The sequences that start and end reverse video on a terminal.
const (
	reverseVideo = "\x1b[7m"
	plainVideo   = "\x1b[m"
)

// taskUnits counts the units of the memory of each process: k, m, g, t and
// p. The key e goes through them, as the key E goes through units.
const taskUnits = 5

// run runs top.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	// top reads its file of configuration first, and refuses a bad one
	// before it reads the options.
	r, err := readRC(inv)
	if err != nil {
		inv.Errorf("%s", err.Error())
		return applet.Exit(1)
	}
	o := options{delay: r.delay, iterations: -1, unit: r.unit, taskUnit: r.taskUnit, sort: r.sort, ascending: !r.descending, maxTasks: r.maxTasks, irix: r.irix}
	if o.sort == "" {
		o.sort = "%CPU"
	}
	bad := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	delay := func(_ *ox.Context, s string) error {
		v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
		switch {
		case err != nil:
			return bad("bad delay interval '%s'", s)
		case v < 0:
			return bad("-d requires positive argument")
		}
		o.delay = v
		return nil
	}
	iterations := func(_ *ox.Context, s string) error {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 {
			return bad("bad iterations argument '%s'", s)
		}
		o.iterations = n
		return nil
	}
	pids := func(_ *ox.Context, s string) error {
		for _, f := range strings.Split(s, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(f))
			if err != nil || n < 0 {
				return bad("bad pid '%s'", f)
			}
			if n == 0 {
				n = inv.PID()
			}
			if !slices.Contains(o.pids, n) {
				o.pids = append(o.pids, n)
			}
		}
		return nil
	}
	user := func(any bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			o.user, o.anyUser = s, any
			return nil
		}
	}
	width := func(_ *ox.Context, s string) error {
		if s == "" {
			o.widthEnv = true
			return nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return bad("bad width arg '%s'", s)
		}
		o.width = min(n, 512)
		return nil
	}
	sortField := func(_ *ox.Context, s string) error {
		name := s
		switch {
		case strings.HasPrefix(name, "+"):
			name, o.ascending = name[1:], false
		case strings.HasPrefix(name, "-"):
			name, o.ascending = name[1:], true
		}
		if !slices.Contains(fields, strings.ToUpper(name)) {
			return bad("unrecognized field name '%s'", name)
		}
		o.sort = strings.ToUpper(name)
		return nil
	}
	unit := func(_ *ox.Context, s string) error {
		i := strings.Index("kmgtpe", strings.ToLower(s))
		if len(s) != 1 || i < 0 {
			return bad("bad memory scaling arg '%s'", s)
		}
		o.unit = i
		return nil
	}
	// -w takes the next argument as its width when it is a number, as top
	// of procps does, though the width is optional.
	sub := *inv
	sub.Args = nil
	for i := 0; i < len(inv.Args); i++ {
		a := inv.Args[i]
		if (a == "-w" || a == "--width") && i+1 < len(inv.Args) && !strings.HasPrefix(inv.Args[i+1], "-") {
			if a == "-w" {
				a += inv.Args[i+1]
			} else {
				a += "=" + inv.Args[i+1]
			}
			i++
		}
		sub.Args = append(sub.Args, a)
	}
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:        "show the processes that use the system most",
		Status:       1,
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("batch", "write each frame after the last, for another program", ox.Short("b"), ox.Bind(&o.batch)).
			Bool("cmdline", "show the command line of each process", ox.Short("c"), ox.Bind(&o.cmdline)).
			Var("delay", "wait SECS seconds between frames", ox.HookT, ox.Default(delay), ox.Short("d"), ox.Spec("SECS")).
			Var("scale-summary-mem", "show the summary of memory in the unit k, m, g, t, p or e", ox.HookT, ox.Default(unit), ox.Short("E"), ox.Spec("UNIT")).
			Bool("idle-toggle", "leave out the processes that used no time", ox.Short("i"), ox.Bind(&o.idle)).
			Var("iterations", "end after N frames", ox.HookT, ox.Default(iterations), ox.Short("n"), ox.Spec("N")).
			Var("sort-override", "sort by FIELD, high to low, or low to high after -", ox.HookT, ox.Default(sortField), ox.Short("o"), ox.Spec("FIELD")).
			Var("pid", "show only the processes of LIST", ox.HookT, ox.Default(pids), ox.Short("p"), ox.Spec("LIST")).
			Var("filter-only-euser", "show only the processes of the effective user USER", ox.HookT, ox.Default(user(false)), ox.Short("u"), ox.Spec("USER")).
			Var("filter-any-user", "show only the processes of USER, by any of its IDs", ox.HookT, ox.Default(user(true)), ox.Short("U"), ox.Spec("USER")).
			Var("width", "set the width of the output to N, or to 512 without N", ox.HookT, ox.Default(width), ox.OptionalValue(""), ox.Short("w"), ox.Spec("[N]")).
			Bool("secure-mode", "take no command", ox.Short("s")).
			Bool("accum-time-toggle", "count the time of the children that ended", ox.Short("S"), ox.Bind(&o.cumulative)).
			Bool("threads-show", "show threads", ox.Short("H")),
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		inv.Errorf("unknown option '%s'", operands[0])
		return applet.Exit(1)
	}
	// -c, -i and -S turn around what the file of configuration says.
	o.cmdline = o.cmdline != r.cmdline
	o.idle = o.idle != !r.idle
	o.cumulative = o.cumulative != r.cumulative
	t := &topper{inv: inv, o: o, numbers: inv.Numbers(), out: bufio.NewWriter(inv.Stdout), uid: -1, rc: r}
	if o.user != "" {
		if !t.lookupUser(o.user) {
			inv.Errorf("Invalid user")
			return applet.Exit(1)
		}
	}
	return t.loop(ctx)
}

// topper holds a run of top.
type topper struct {
	inv *applet.Invocation
	// numbers gives the decimal sign of the output, except in the times.
	numbers numeric.Locale
	o       options
	out     *bufio.Writer
	loc     *time.Location
	uid     int
	// users caches the names of users.
	users map[int]string
	// screen says that the frames go to a terminal of rows rows.
	screen bool
	rows   int
	width  int
	// rc holds the file of configuration, which the key W writes.
	rc rc
	// msg is the message that the next frame shows, as after W.
	msg string
	// sess is the session of the terminal of a screen, or nil. keys holds
	// the keys of its last read that top did not take yet.
	sess *applet.Session
	keys []byte
}

// sample is what top reads at one time: the processes and the counters of
// the processors.
type sample struct {
	at    time.Time
	procs []*proc.Proc
	cpu   []int64
	// ncpu counts the processors, the lines cpuN of /proc/stat.
	ncpu int
}

// lookupUser finds the user s, by name or by number.
func (t *topper) lookupUser(s string) bool {
	if users := t.inv.Host.Users; users != nil {
		if u, err := users.LookupUser(s, 0, false); err == nil {
			t.uid = u.UID
			return true
		}
		if n, err := strconv.Atoi(s); err == nil {
			if u, err := users.LookupUser("", n, true); err == nil {
				t.uid = u.UID
				return true
			}
		}
	}
	return false
}

// loop writes the frames.
func (t *topper) loop(ctx context.Context) applet.Result {
	inv := t.inv
	procs, err := proc.Procs(inv)
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	t.setup()
	if t.screen {
		t.enterScreen()
		defer t.leaveScreen()
		// A session of the terminal gives the keys, the resizes and the
		// stops in the wait between frames (W128). top turns off the echo
		// and the lines of the terminal, as top of procps-ng does, when
		// its keys come from the terminal.
		if sess, err := inv.OpenSession(inv.Stdin, inv.Stdout); err == nil {
			t.sess = sess
			defer sess.Close()
			if inv.IsTerminal(0) {
				_ = sess.SetMode(applet.Mode{Signals: true, Newline: true, Flow: true})
			}
		}
	}
	var prev *sample
	for n := 0; t.o.iterations < 0 || n < t.o.iterations; n++ {
		if n > 0 {
			key, ok, err := t.wait(ctx)
			switch {
			case ctx.Err() != nil || err != nil:
				return applet.Canceled(ctx)
			case ok && !t.key(key):
				return applet.Exit(0)
			}
		}
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		cur, err := t.read(procs)
		if err != nil {
			inv.Errorf("%s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		t.frame(ctx, procs, prev, cur)
		if err := t.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		prev = cur
	}
	return applet.Exit(0)
}

// enterScreen goes to the screen of full-screen programs.
func (t *topper) enterScreen() {
	t.out.WriteString("\x1b[?1049h")
}

// leaveScreen goes back to the screen of the shell, and writes the output.
func (t *topper) leaveScreen() {
	t.out.WriteString("\x1b[?1049l")
	_ = t.out.Flush()
}

// wait waits for the delay between frames. A key ends the wait early, and
// wait returns it with ok true. ok is also true at the end of the keys,
// with the key 0. A resize and a resume end the wait as its time does, so
// that top draws the next frame at once. A stop leaves the screen of
// full-screen programs until top goes on. Without a session, wait only
// sleeps.
func (t *topper) wait(ctx context.Context) (key byte, ok bool, err error) {
	if len(t.keys) > 0 {
		key, t.keys = t.keys[0], t.keys[1:]
		return key, true, nil
	}
	d := time.Duration(t.o.delay * float64(time.Second))
	if t.sess == nil {
		return 0, false, t.inv.Sleep(ctx, d)
	}
	// The bound holds even when the session gives events without end.
	for range 1 << 20 {
		ev, err := t.sess.Next(ctx, d)
		if err != nil {
			return 0, false, err
		}
		switch ev.Kind {
		case applet.EventTimeout:
			return 0, false, nil
		case applet.EventInput:
			if len(ev.Input) == 0 {
				continue
			}
			t.keys = append(t.keys[:0], ev.Input[1:]...)
			return ev.Input[0], true, nil
		case applet.EventHangup:
			return 0, true, nil
		case applet.EventResize:
			t.resize(ev.Size)
			return 0, false, nil
		case applet.EventStop:
			t.leaveScreen()
		case applet.EventResume:
			t.enterScreen()
			return 0, false, nil
		}
	}
	return 0, true, nil
}

// resize takes the size ws of the window for the next frame, as top does
// on SIGWINCH. -w keeps the width and the rows that it set.
func (t *topper) resize(ws applet.WinSize) {
	if t.o.widthEnv || ws.Cols == 0 || ws.Rows == 0 {
		return
	}
	t.width, t.rows = int(ws.Cols), int(ws.Rows)
}

// key acts on the key b, which a frame on a terminal read. It returns
// false when top must end: on q, and at the end of the keys, which is 0.
// e goes through the units of the memory of each process, E through the
// units of the summary of memory, and S counts the time of the children
// that ended, or stops. W writes the file of configuration. Another key
// only draws the next frame at once.
func (t *topper) key(b byte) bool {
	switch b {
	case 0, 'q':
		return false
	case 'e':
		t.o.taskUnit = (t.o.taskUnit + 1) % taskUnits
	case 'E':
		t.o.unit = (t.o.unit + 1) % len(units)
	case 'S':
		t.o.cumulative = !t.o.cumulative
	case 'W':
		t.msg = t.writeRC()
	}
	return true
}

// setup reads the time zone and the width of the output.
func (t *topper) setup() {
	inv := t.inv
	t.loc = inv.Zone()
	// On a terminal the size of the terminal wins over COLUMNS. -b lists
	// every process, and only the screen of a terminal has rows.
	t.width = 80
	columns := envNumber(inv, "COLUMNS")
	if ws, err := inv.TerminalSize(1); err == nil && ws.Cols > 0 && ws.Rows > 0 {
		t.width = int(ws.Cols)
		if !t.o.batch {
			t.screen, t.rows = true, int(ws.Rows)
		}
	} else if columns > 0 {
		t.width = min(columns, 512)
	}
	switch {
	case t.o.widthEnv:
		// -w without a width takes COLUMNS and LINES, even on a
		// terminal, or else the widest output.
		t.width = 512
		if columns > 0 {
			t.width = min(columns, 512)
		}
		if lines := envNumber(inv, "LINES"); lines > 0 {
			t.rows = lines
		}
	case t.o.width > 0 && !t.screen:
		t.width = t.o.width
	}
}

// envNumber returns the variable name as a number, or 0 when it is not a
// number.
func envNumber(inv *applet.Invocation, name string) int {
	n, err := strconv.Atoi(inv.Env.Get(name))
	if err != nil {
		return 0
	}
	return n
}

// summaryLines returns how many lines of the summary fit in the rows of
// the output with the header after them: all five, or the first three, or
// only the first. Without rows, all five fit.
func (t *topper) summaryLines() int {
	switch {
	case t.rows <= 0 || t.rows >= 7:
		return 5
	case t.rows >= 5:
		return 3
	}
	return 1
}

// read reads the processes and the counters of the processors.
func (t *topper) read(procs applet.Procs) (*sample, error) {
	all, err := proc.All(procs)
	if err != nil {
		return nil, err
	}
	s := &sample{at: t.inv.Now(), procs: all}
	buf, _ := procs.ReadFile(0, "stat")
	for _, l := range strings.Split(string(buf), "\n") {
		f := strings.Fields(l)
		switch {
		case len(f) > 1 && f[0] == "cpu":
			for _, v := range f[1:] {
				n, _ := strconv.ParseInt(v, 10, 64)
				s.cpu = append(s.cpu, n)
			}
		case len(f) > 1 && strings.HasPrefix(f[0], "cpu"):
			s.ncpu++
		}
	}
	return s, nil
}

// readFile returns the file name of /proc.
func readFile(procs applet.Procs, name string) string {
	buf, _ := procs.ReadFile(0, name)
	return string(buf)
}

// meminfo returns the lines of /proc/meminfo, in kilobytes.
func meminfo(procs applet.Procs) map[string]float64 {
	m := make(map[string]float64)
	for _, l := range strings.Split(readFile(procs, "meminfo"), "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok {
			n, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 64)
			m[k] = n
		}
	}
	return m
}

// line writes s cut at the width of the output.
func (t *topper) line(s string) {
	if len(s) > t.width {
		s = s[:t.width]
	}
	t.out.WriteString(s)
	t.out.WriteString(t.eol())
}

// eol returns the end of a line: with a return on a screen.
func (t *topper) eol() string {
	if t.screen {
		return "\r\n"
	}
	return "\n"
}

// frame writes one frame: the summary, the header and the processes.
func (t *topper) frame(ctx context.Context, procs applet.Procs, prev, cur *sample) {
	if t.screen {
		t.out.WriteString("\x1b[H\x1b[2J")
	}
	uptime, _ := strconv.ParseFloat(firstField(readFile(procs, "uptime")), 64)
	load := strings.Fields(readFile(procs, "loadavg"))
	for len(load) < 3 {
		load = append(load, "0.00")
	}
	users := utmp.CountUsers(ctx, t.inv)
	plural := "s"
	if users == 1 {
		plural = ""
	}
	t.line(fmt.Sprintf("top - %s up %s,  %d user%s,  load average: %s, %s, %s",
		cur.at.In(t.loc).Format("15:04:05"), upText(int64(uptime)), users, plural, t.numbers.Swap(load[0]), t.numbers.Swap(load[1]), t.numbers.Swap(load[2])))
	rows := t.select_(cur.procs)
	var counts [5]int
	for _, p := range rows {
		switch p.State() {
		case 'R':
			counts[0]++
		case 'D':
			counts[2]++
		case 'T', 't':
			counts[3]++
		case 'Z':
			counts[4]++
		default:
			counts[1]++
		}
	}
	summary := t.summaryLines()
	if summary >= 3 {
		t.line(fmt.Sprintf("Tasks: %d total, %d running, %d sleep, %d d-sleep, %d stopped, %d zombie",
			len(rows), counts[0], counts[1], counts[2], counts[3], counts[4]))
		t.line(t.cpuLine(prev, cur))
	}
	m := meminfo(procs)
	scale := float64(int64(1) << (10 * t.o.unit))
	unit := units[t.o.unit]
	total, avail := m["MemTotal"], m["MemAvailable"]
	if avail == 0 || avail > total {
		avail = m["MemFree"]
	}
	cache := m["Buffers"] + m["Cached"] + m["SReclaimable"]
	// Kilobytes show no fraction.
	prec := 1
	if t.o.unit == 0 {
		prec = 0
	}
	num := func(v float64) string { return t.numbers.Fixed(v, prec) }
	if summary >= 5 {
		t.line(fmt.Sprintf("%s Mem :%9s total,%9s free,%9s used,%9s buff/cache     ",
			unit, num(total/scale), num(m["MemFree"]/scale), num((total-avail)/scale), num(cache/scale)))
		t.line(fmt.Sprintf("%s Swap:%9s total,%9s free,%9s used.%9s avail Mem ",
			unit, num(m["SwapTotal"]/scale), num(m["SwapFree"]/scale), num((m["SwapTotal"]-m["SwapFree"])/scale), num(avail/scale)))
	}
	// The line of messages shows a message once, in reverse video.
	if t.msg != "" {
		msg := " " + t.msg + " "
		if len(msg) > t.width {
			msg = msg[:t.width]
		}
		t.out.WriteString(reverseVideo + msg + plainVideo)
		t.msg = ""
	}
	t.line("")
	t.processes(procs, prev, cur, rows, uptime, total)
}

// firstField returns the first field of s.
func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// upText returns the time the system is up, as uptime gives it.
func upText(s int64) string {
	days, hours, mins := s/86400, s/3600%24, s/60%60
	var b strings.Builder
	switch {
	case days == 1:
		b.WriteString("1 day, ")
	case days > 1:
		fmt.Fprintf(&b, "%d days, ", days)
	}
	if hours > 0 {
		fmt.Fprintf(&b, "%2d:%02d", hours, mins)
	} else {
		fmt.Fprintf(&b, "%d min", mins)
	}
	return b.String()
}

// cpuLine returns the line of the processors: the share of each kind of
// time since prev, or since the boot in the first frame.
func (t *topper) cpuLine(prev, cur *sample) string {
	c := slices.Clone(cur.cpu)
	for len(c) < 10 {
		c = append(c, 0)
	}
	if prev != nil {
		for i := range min(len(prev.cpu), 10) {
			c[i] -= prev.cpu[i]
		}
	}
	// The time of guests is in the time of users already.
	user, nice := max(c[0]-c[8], 0), max(c[1]-c[9], 0)
	parts := []int64{user, c[2], nice, c[3], c[4], c[5], c[6], c[7]}
	var total int64
	for _, v := range parts {
		total += v
	}
	pct := func(v int64) string {
		if total == 0 {
			return t.numbers.Fixed(0, 1)
		}
		return t.numbers.Fixed(float64(v)*100/float64(total), 1)
	}
	return fmt.Sprintf("%%Cpu(s):%5s us,%5s sy,%5s ni,%5s id,%5s wa,%5s hi,%5s si,%5s st ",
		pct(user), pct(c[2]), pct(nice), pct(c[3]), pct(c[4]), pct(c[5]), pct(c[6]), pct(c[7]))
}

// select_ returns the processes that the options -p, -u and -U choose.
func (t *topper) select_(all []*proc.Proc) []*proc.Proc {
	var rows []*proc.Proc
	for _, p := range all {
		if len(t.o.pids) > 0 && !slices.Contains(t.o.pids, p.PID) {
			continue
		}
		if t.uid >= 0 {
			ids := p.IDs("Uid")
			if t.o.anyUser && !slices.Contains(ids[:], t.uid) || !t.o.anyUser && ids[1] != t.uid {
				continue
			}
		}
		rows = append(rows, p)
	}
	return rows
}

// row holds the values of one process in one frame.
type row struct {
	p              *proc.Proc
	virt, res, shr int64
	pcpu, pmem     float64
	// ticks is the time of the process, which its share of the
	// processors counts. time is the time that TIME+ shows: with the
	// time of its children that ended, in the cumulative mode.
	ticks, time         int64
	user, command, prio string
}

// processes writes the header and the processes.
func (t *topper) processes(procs applet.Procs, prev, cur *sample, ps []*proc.Proc, uptime, total float64) {
	pidWidth := 5
	if n, err := strconv.ParseInt(strings.TrimSpace(readFile(procs, "sys/kernel/pid_max")), 10, 64); err == nil && n > 0 {
		pidWidth = max(len(strconv.FormatInt(n-1, 10)), 5)
	}
	before := make(map[int]int64)
	if prev != nil {
		for _, p := range prev.procs {
			before[p.PID] = p.Field(proc.FieldUtime) + p.Field(proc.FieldStime)
		}
	}
	var rows []*row
	for _, p := range ps {
		r := &row{p: p, ticks: p.Field(proc.FieldUtime) + p.Field(proc.FieldStime)}
		r.time = r.ticks
		if t.o.cumulative {
			r.time += p.Field(proc.FieldCutime) + p.Field(proc.FieldCstime)
		}
		r.virt = p.Field(proc.FieldVSize) / 1024
		r.res = statusKB(p, "VmRSS")
		r.shr = statusKB(p, "RssFile") + statusKB(p, "RssShmem")
		if total > 0 {
			r.pmem = float64(r.res) * 100 / total
		}
		if prev != nil {
			if secs := cur.at.Sub(prev.at).Seconds(); secs > 0 {
				r.pcpu = float64(r.ticks-before[p.PID]) * 100 / proc.Hz / secs
			}
		} else if secs := uptime - float64(p.Field(proc.FieldStart))/proc.Hz; secs > 0 {
			r.pcpu = float64(r.ticks) * 100 / proc.Hz / secs
		}
		if !t.o.irix && cur.ncpu > 1 {
			// Without the mode of Irix, a share is of all the
			// processors.
			r.pcpu /= float64(cur.ncpu)
		}
		if t.o.idle && r.pcpu == 0 {
			continue
		}
		r.user = t.userName(p.PID, p.IDs("Uid")[1])
		r.prio = strconv.FormatInt(p.Field(proc.FieldPriority), 10)
		if p.Field(proc.FieldPriority) < -99 {
			r.prio = "rt"
		}
		r.command = p.Comm
		if t.o.cmdline {
			if a := p.Cmdline(); len(a) > 0 {
				r.command = strings.Join(a, " ")
			} else {
				r.command = "[" + p.Comm + "]"
			}
		}
		rows = append(rows, r)
	}
	slices.SortStableFunc(rows, func(a, b *row) int {
		c := compare(t.o.sort, a, b)
		if !t.o.ascending {
			c = -c
		}
		return c
	})
	widths := []int{pidWidth, -8, 3, 3, 7, 6, 6, 1, 5, 5, 9}
	t.columns(widths, fields)
	limit := len(rows)
	if t.rows > 0 {
		limit = min(limit, max(t.rows-t.summaryLines()-2, 0))
	}
	if t.o.maxTasks > 0 {
		limit = min(limit, t.o.maxTasks)
	}
	mem := func(kib int64, width int) string { return t.numbers.Swap(scaleMem(kib, width, t.o.taskUnit)) }
	for _, r := range rows[:limit] {
		ni := strconv.FormatInt(r.p.Field(proc.FieldNice), 10)
		t.columns(widths, []string{
			strconv.Itoa(r.p.PID), userText(r.user), r.prio, ni,
			mem(r.virt, 7), mem(r.res, 6), mem(r.shr, 6), string(r.p.State()),
			t.numbers.Fixed(r.pcpu, 1), t.numbers.Fixed(r.pmem, 1), timeText(r.time), r.command,
		})
	}
	if !t.screen {
		t.out.WriteString("\n")
	}
}

// compare orders two rows by the field name.
func compare(name string, a, b *row) int {
	switch name {
	case "PID":
		return cmp.Compare(a.p.PID, b.p.PID)
	case "USER":
		return strings.Compare(a.user, b.user)
	case "PR":
		return cmp.Compare(a.p.Field(proc.FieldPriority), b.p.Field(proc.FieldPriority))
	case "NI":
		return cmp.Compare(a.p.Field(proc.FieldNice), b.p.Field(proc.FieldNice))
	case "VIRT":
		return cmp.Compare(a.virt, b.virt)
	case "RES":
		return cmp.Compare(a.res, b.res)
	case "SHR":
		return cmp.Compare(a.shr, b.shr)
	case "S":
		return cmp.Compare(a.p.State(), b.p.State())
	case "%MEM":
		return cmp.Compare(a.pmem, b.pmem)
	case "TIME+":
		return cmp.Compare(a.time, b.time)
	case "COMMAND":
		return strings.Compare(a.command, b.command)
	}
	return cmp.Compare(a.pcpu, b.pcpu)
}

// columns writes one line of the listing. A column that does not fit in
// the width is left out with the columns after it. The last column, the
// command, takes the rest of the width when its header fits, and ends
// with "+" when it is cut.
func (t *topper) columns(widths []int, vals []string) {
	// The listing keeps the last column of the width free.
	width := t.width - 1
	var b strings.Builder
	for i, v := range vals {
		sep := ""
		if i > 0 {
			sep = " "
		}
		if i == len(widths) {
			room := width - b.Len() - 1
			if room < len("COMMAND") {
				break
			}
			if len(v) > room {
				v = v[:room-1] + "+"
			}
			b.WriteString(sep + v)
			break
		}
		w := widths[i]
		var s string
		if w < 0 {
			s = fmt.Sprintf("%-*s", -w, v)
		} else {
			s = fmt.Sprintf("%*s", w, v)
		}
		if b.Len()+len(sep)+len(s) > width {
			break
		}
		b.WriteString(sep + s)
	}
	t.out.WriteString(b.String())
	t.out.WriteString(t.eol())
}

// statusKB returns the line name of status, in kilobytes.
func statusKB(p *proc.Proc, name string) int64 {
	v, _ := p.Status(name)
	n, _ := strconv.ParseInt(strings.TrimSuffix(v, " kB"), 10, 64)
	return n
}

// userName returns the name of the user uid of the process pid, or its
// number.
func (t *topper) userName(pid, uid int) string {
	if uid < 0 {
		// Not every user of Windows has a number.
		return proc.Account(t.inv.Host.Procs, pid)
	}
	if s, ok := t.users[uid]; ok {
		return s
	}
	if t.users == nil {
		t.users = make(map[int]string)
	}
	s := strconv.Itoa(uid)
	if users := t.inv.Host.Users; users != nil {
		if u, err := users.LookupUser("", uid, true); err == nil {
			s = u.Name
		}
	}
	t.users[uid] = s
	return s
}

// userText returns the name s cut to 8 characters, with a "+" when it is
// cut.
func userText(s string) string {
	if len(s) > 8 {
		return s[:7] + "+"
	}
	return s
}

// scaleMem returns kib kilobytes in width characters, in the unit unit
// of taskUnits or in the first larger unit that fits: in kilobytes without
// a unit, or with one decimal and the letter of the unit.
func scaleMem(kib int64, width, unit int) string {
	s := strconv.FormatInt(kib, 10)
	if unit == 0 && len(s) <= width {
		return s
	}
	v := float64(kib)
	for i, u := range "mgtpe" {
		v /= 1024
		if i+1 < unit {
			continue
		}
		if s := fmt.Sprintf("%.1f%c", v, u); len(s) <= width {
			return s
		}
	}
	return s
}

// timeText returns the clock ticks n as minutes, seconds and hundredths,
// or as minutes and seconds when that is too wide.
func timeText(n int64) string {
	cs := n * 100 / proc.Hz
	s := fmt.Sprintf("%d:%02d.%02d", cs/6000, cs/100%60, cs%100)
	if len(s) <= 9 {
		return s
	}
	s = fmt.Sprintf("%d:%02d", cs/6000, cs/100%60)
	if len(s) <= 9 {
		return s
	}
	return fmt.Sprintf("%d,%02d", cs/360000, cs/6000%60)
}
