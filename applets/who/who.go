// Package who is the applets who, users and pinky, which follow GNU
// coreutils (D47, D51). They read the utmp file of the system through the
// file system of the invocation, with the package utmp. On Linux it is
// /var/run/utmp, as glibc reads it. GNU coreutils 9.13, built without
// systemd as Arch Linux builds it, reads only that file, and not the
// sessions of systemd-logind. A system without the file gives no users.
package who

import (
	"bufio"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Who is the applet who.
var Who = &applet.Command{Name: "who", Run: runWho}

// whoOptions holds what the flags of who ask for.
type whoOptions struct {
	shortList   bool
	shortOutput bool
	idle        bool
	heading     bool
	mesg        bool
	exit        bool
	boot        bool
	dead        bool
	login       bool
	initSpawn   bool
	clock       bool
	runLevel    bool
	users       bool
	myLine      bool
	assumptions bool
}

// runWho runs who.
func runWho(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := whoOptions{assumptions: true}
	set := func(f func()) func(*ox.Context) { return func(*ox.Context) { f() } }
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "write who is logged in",
		Operands: "[ FILE | ARG1 ARG2 ]",
		Flags: ox.Flags().
			Hook("all", "the same as -b -d --login -p -r -t -T -u", set(func() {
				o.boot, o.dead, o.login, o.initSpawn, o.runLevel, o.clock, o.users = true, true, true, true, true, true, true
				o.mesg, o.idle, o.exit, o.assumptions = true, true, true, false
			}), ox.Short("a")).
			Hook("boot", "write the time of the last boot", set(func() { o.boot, o.assumptions = true, false }), ox.Short("b")).
			Hook("dead", "write the dead processes", set(func() { o.dead, o.idle, o.exit, o.assumptions = true, true, true, false }), ox.Short("d")).
			Hook("heading", "write a line of headings", set(func() { o.heading = true }), ox.Short("H")).
			Hook("login", "write the processes that wait for a login", set(func() { o.login, o.idle, o.assumptions = true, true, false }), ox.Short("l")).
			Hook("lookup", "look up the canonical name of each host", set(func() {})).
			Hook("m", "write only the terminal of the standard input", set(func() { o.myLine = true }), ox.Short("m"), ox.ShortOnly()).
			Hook("process", "write the processes that init started", set(func() { o.initSpawn, o.assumptions = true, false }), ox.Short("p")).
			Hook("count", "write the names and the number of the users", set(func() { o.shortList = true }), ox.Short("q")).
			Hook("runlevel", "write the run level", set(func() { o.runLevel, o.idle, o.assumptions = true, true, false }), ox.Short("r")).
			Hook("short", "write only the name, the line and the time", set(func() { o.shortOutput = true }), ox.Short("s")).
			Hook("time", "write the last change of the clock", set(func() { o.clock, o.assumptions = true, false }), ox.Short("t")).
			Hook("mesg", "write whether each user takes messages", set(func() { o.mesg = true }), ox.Short("T"), ox.Aliases("message", "writable", "w")).
			Hook("users", "write the users who are logged in", set(func() { o.users, o.idle, o.assumptions = true, true, false }), ox.Short("u")),
		LongOptions: []string{"all", "boot", "count", "dead", "heading", "login", "lookup", "message", "mesg", "process", "runlevel", "short", "time", "users", "writable", "help", "version"},
	})
	if !ok {
		return res
	}
	if o.assumptions {
		o.users, o.shortOutput = true, true
	}
	if o.exit {
		o.shortOutput = false
	}
	switch len(operands) {
	case 0, 1:
	case 2:
		o.myLine = true
	default:
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[2]))
	}
	opts := 0
	if o.shortList {
		opts = utmp.UserOnly
	}
	recs, err := readUtmp(ctx, inv, operands, opts)
	if err != nil {
		return applet.Canceled(ctx)
	}
	out := bufio.NewWriter(inv.Stdout)
	w := &whoer{inv: inv, out: out, o: &o, format: newTimeFormat(inv)}
	if o.shortList {
		w.list(recs)
	} else {
		w.scan(recs)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// readUtmp reads the file that operands names when it holds one, and
// otherwise the files of the system without the users whose process does not
// exist.
func readUtmp(ctx context.Context, inv *applet.Invocation, operands []string, opts int) ([]utmp.Record, error) {
	if len(operands) == 1 {
		return utmp.Read(ctx, inv, operands[0], opts)
	}
	return utmp.ReadSystem(ctx, inv, opts|utmp.CheckPIDs)
}

// whoer writes the report of who.
type whoer struct {
	inv    *applet.Invocation
	out    *bufio.Writer
	o      *whoOptions
	format timeFormat
	now    time.Time
}

// list writes the names of the users and their number, for -q.
func (w *whoer) list(recs []utmp.Record) {
	n := 0
	for i := range recs {
		if !recs[i].IsUser() {
			continue
		}
		if n > 0 {
			w.out.WriteByte(' ')
		}
		w.out.WriteString(strings.TrimRight(recs[i].User, " "))
		n++
	}
	fmt.Fprintf(w.out, "\n# users=%d\n", n)
}

// scan writes a line for each record that the flags ask for.
func (w *whoer) scan(recs []utmp.Record) {
	o := w.o
	if o.heading {
		w.line("NAME", ' ', "LINE", "TIME", "IDLE", "PID", "COMMENT", "EXIT")
	}
	var tty string
	if o.myLine {
		name, err := w.inv.TTYName(0)
		if err != nil {
			return
		}
		tty = strings.TrimPrefix(name, "/dev/")
	}
	boot := int64(minTime)
	for i := range recs {
		r := &recs[i]
		if !o.myLine || strings.HasSuffix(r.Line, tty) {
			switch {
			case o.users && r.IsUser():
				w.user(r, boot)
			case o.runLevel && r.Type == utmp.RunLevel:
				w.runLevel(r)
			case o.boot && r.Type == utmp.BootTime:
				w.line("", ' ', "system boot", w.format.of(w.inv, r.Sec), "", "", "", "")
			case o.clock && r.Type == utmp.NewTime:
				w.line("", ' ', "clock change", w.format.of(w.inv, r.Sec), "", "", "", "")
			case o.initSpawn && r.Type == utmp.InitProcess:
				w.line("", ' ', r.Line, w.format.of(w.inv, r.Sec), "", strconv.Itoa(r.PID), "id="+r.ID, "")
			case o.login && r.Type == utmp.LoginProcess:
				w.line("LOGIN", ' ', r.Line, w.format.of(w.inv, r.Sec), "", strconv.Itoa(r.PID), "id="+r.ID, "")
			case o.dead && r.Type == utmp.DeadProcess:
				exit := fmt.Sprintf("term=%d exit=%d", r.Termination, r.Exit)
				w.line("", ' ', r.Line, w.format.of(w.inv, r.Sec), "", strconv.Itoa(r.PID), "id="+r.ID, exit)
			}
		}
		if r.Type == utmp.BootTime {
			boot = r.Sec
		}
	}
}

// minTime is the smallest time_t, which who takes as the time of the boot
// until it reads a record of the boot.
const minTime = -1 << 63

// user writes the line of a user who is logged in. boot is the time of the
// last boot before the record.
func (w *whoer) user(r *utmp.Record, boot int64) {
	t := statLine(w.inv, r.Line)
	mesg, idle := byte('?'), "  ?"
	if t.ok {
		mesg = '-'
		if t.writable {
			mesg = '+'
		}
		if t.atime != 0 {
			idle = w.idle(t.atime, boot)
		}
	}
	host := ""
	if r.Host != "" {
		h, display, found := strings.Cut(r.Host, ":")
		if found {
			host = "(" + h + ":" + display + ")"
		} else {
			host = "(" + h + ")"
		}
	}
	w.line(r.User, mesg, r.Line, w.format.of(w.inv, r.Sec), idle, strconv.Itoa(r.PID), host, "")
}

// idle returns the time since when, as who writes it: "  .  " under a
// minute, hours and minutes under a day, and " old " otherwise or when
// when is not after the boot.
func (w *whoer) idle(when, boot int64) string {
	if w.now.IsZero() {
		w.now = w.inv.Now()
	}
	now := w.now.Unix()
	if boot < when && when <= now && now-when < 24*60*60 {
		secs := now - when
		if secs < 60 {
			return "  .  "
		}
		return fmt.Sprintf("%02d:%02d", secs/3600, secs%3600/60)
	}
	return " old "
}

// runLevel writes the line of a record of RUN_LVL.
func (w *whoer) runLevel(r *utmp.Record) {
	last, curr := byte(r.PID/256), byte(r.PID%256)
	if last == 'N' {
		last = 'S'
	}
	comment := ""
	if last >= ' ' && last < 0x7f {
		comment = "last=" + string(last)
	}
	// sprintf with %c ends the string at a level of NUL.
	level := "run-level "
	if curr != 0 {
		level += string(curr)
	}
	w.line("", ' ', level, w.format.of(w.inv, r.Sec), "", "", comment, "")
}

// line writes one line, as print_line of who: the fields in columns, with
// the spaces at the end removed.
func (w *whoer) line(user string, state byte, line, when, idle, pid, comment, exit string) {
	o := w.o
	var b strings.Builder
	fmt.Fprintf(&b, "%-8s", user)
	if o.mesg {
		b.WriteByte(' ')
		b.WriteByte(state)
	}
	fmt.Fprintf(&b, " %-12s %-*s", line, w.format.width, when)
	if o.idle && !o.shortOutput && len(idle) < 7 {
		fmt.Fprintf(&b, " %-6s", idle)
	}
	if !o.shortOutput && len(pid) < 12 {
		fmt.Fprintf(&b, " %10s", pid)
	}
	fmt.Fprintf(&b, " %-8s", comment)
	if o.exit {
		fmt.Fprintf(&b, " %-12s", exit)
	}
	w.out.WriteString(strings.TrimRight(b.String(), " "))
	w.out.WriteByte('\n')
}

// timeFormat is the format of a time of login, by the locale of LC_TIME.
type timeFormat struct {
	layout string
	width  int
}

// newTimeFormat returns the format of the times of inv: the ISO date in a
// UTF-8 locale, and the month and the day in the C locale, as GNU picks
// them by hard_locale.
func newTimeFormat(inv *applet.Invocation) timeFormat {
	if inv.LocaleUTF8(applet.LCTime) {
		return timeFormat{"2006-01-02 15:04", 16}
	}
	return timeFormat{"Jan _2 15:04", 12}
}

// of writes the time sec in the zone of inv.
func (f timeFormat) of(inv *applet.Invocation, sec int64) string {
	return time.Unix(sec, 0).In(inv.Zone()).Format(f.layout)
}

// lineStat is what the terminal of a record says.
type lineStat struct {
	ok       bool
	writable bool
	atime    int64
}

// statLine returns the state of the terminal of the line line: whether its
// group can write it, and the time of its last access. A line with a space
// names its device after the space. A line that is not absolute is under
// /dev.
func statLine(inv *applet.Invocation, line string) lineStat {
	if _, after, ok := strings.Cut(line, " "); ok {
		line = after
	}
	if !strings.HasPrefix(line, "/") {
		line = "/dev/" + line
	}
	fi, err := inv.Stat(line)
	if err != nil {
		return lineStat{}
	}
	s := lineStat{ok: true, writable: fi.Mode().Perm()&0o020 != 0}
	if st, ok := vfs.StatOf(fi); ok {
		s.atime = st.Atime.Unix()
	} else {
		s.atime = fi.ModTime().Unix()
	}
	return s
}
