package uptime

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// W is the applet w.
var W = &applet.Command{Name: "w", Run: runW}

// The widths of the command of w.
const (
	maxCmdWidth = 512
	minCmdWidth = 7
)

// wOptions holds what the flags of w ask for.
type wOptions struct {
	container  bool
	header     bool
	ignoreUser bool
	long       bool
	terminals  bool
	from       bool
	oldStyle   bool
	ip         bool
	pids       bool
}

// wProc is a process, with the fields that w reads.
type wProc struct {
	p     *proc.Proc
	pid   int
	ppid  int
	start int64
	tty   int64
	pgrp  int64
	tpgid int64
	ticks int64
}

// cmdline returns the command line of the process, as procps-ng gives it
// to w: the arguments with spaces between them, or the name of the
// command in brackets when it has none.
func (w *wProc) cmdline() string {
	a := w.p.Cmdline()
	for len(a) > 0 && a[len(a)-1] == "" {
		a = a[:len(a)-1]
	}
	if len(a) == 0 {
		s := "[" + w.p.Comm + "]"
		if w.p.State() == 'Z' {
			s += " <defunct>"
		}
		return s
	}
	s := []byte(strings.Join(a, " "))
	for i, c := range s {
		switch {
		case c == '\n':
			s[i] = ' '
		case c < ' ' || c == 0x7f:
			s[i] = '?'
		}
	}
	if len(s) > maxCmdWidth {
		s = s[:maxCmdWidth]
	}
	return string(s)
}

// ids returns the real and the effective user IDs of the process.
func (w *wProc) ids() (int, int) {
	ids := w.p.IDs("Uid")
	return ids[0], ids[1]
}

// lister writes the report of w.
type lister struct {
	ctx     context.Context
	inv     *applet.Invocation
	out     *bufio.Writer
	o       *wOptions
	procs   []*wProc
	maxCmd  int
	userLen int
	fromLen int
	now     time.Time
	loc     *time.Location
	btime   int64
}

// runW runs w.
func runW(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := wOptions{header: true, long: true}
	set := func(f func()) func(*ox.Context) { return func(*ox.Context) { f() } }
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write who is logged in and what they do",
		Operands:     "[USER]",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("container", "write the time that the container is up", ox.Short("c"), ox.Bind(&o.container)).
			Hook("no-header", "write no header", set(func() { o.header = false }), ox.Short("h")).
			Bool("no-current", "do not match the user of the processes", ox.Short("u"), ox.Bind(&o.ignoreUser)).
			Hook("short", "write the short format", set(func() { o.long = false }), ox.Short("s")).
			Bool("terminal", "write a line for each terminal", ox.Short("t"), ox.Bind(&o.terminals)).
			Hook("from", "turn the field of the remote host on or off", set(func() { o.from = !o.from }), ox.Short("f")).
			Bool("old-style", "write the old format of times", ox.Short("o"), ox.Bind(&o.oldStyle)).
			Hook("ip-addr", "write the IP address in place of the host name", set(func() { o.ip, o.from = true, true }), ox.Short("i")).
			Bool("pids", "write the IDs of the processes before the command", ox.Short("p"), ox.Bind(&o.pids)),
	})
	if !ok {
		return res
	}
	if _, set := inv.Env.Lookup("PROCPS_CONTAINER"); set {
		o.container = true
	}
	var match string
	matching := len(operands) > 0
	if matching {
		match = operands[0]
	}
	l := &lister{ctx: ctx, inv: inv, o: &o, userLen: 8, fromLen: 16, loc: inv.Zone()}
	if v, set := inv.Env.Lookup("PROCPS_USERLEN"); set {
		l.userLen = atoi(v)
		if l.userLen < 8 || l.userLen > utmp.NameSize {
			inv.Errorf("User length environment PROCPS_USERLEN must be between 8 and %d, ignoring.\n", utmp.NameSize)
			l.userLen = 8
		}
	}
	if v, set := inv.Env.Lookup("PROCPS_FROMLEN"); set {
		l.fromLen = atoi(v)
		if l.fromLen < 8 || l.fromLen > utmp.HostSize {
			inv.Errorf("from length environment PROCPS_FROMLEN must be between 8 and %d, ignoring\n", utmp.HostSize)
			l.fromLen = 16
		}
	}
	if ws, err := inv.TerminalSize(1); err == nil && ws.Cols > 0 {
		l.maxCmd = int(ws.Cols)
	} else if v, set := inv.Env.Lookup("COLUMNS"); set {
		l.maxCmd = atoi(v)
	} else {
		l.maxCmd = maxCmdWidth
	}
	l.maxCmd = clampCmd(l.maxCmd)
	l.maxCmd -= 21 + l.userLen
	if o.from {
		l.maxCmd -= l.fromLen
	}
	if o.long {
		l.maxCmd -= 20
	}
	l.maxCmd = clampCmd(l.maxCmd)
	if err := l.readProcs(); err != nil {
		inv.Errorf("Unable to load process information")
		return applet.Exit(1)
	}
	l.out = bufio.NewWriter(inv.Stdout)
	if o.header {
		up, err := upSeconds(inv, o.container)
		if err != nil {
			return failUp(inv, o.container, err)
		}
		l.now = inv.Now()
		writeLine(l.out, Line(ctx, inv, up, false))
		fmt.Fprintf(l.out, "%-*s TTY      ", l.userLen, "USER")
		if o.from {
			fmt.Fprintf(l.out, "%-*s", l.fromLen, "FROM")
		}
		if o.long {
			l.out.WriteString(" LOGIN@   IDLE   JCPU   PCPU  WHAT\n")
		} else {
			l.out.WriteString("   IDLE WHAT\n")
		}
	}
	if l.now.IsZero() {
		l.now = inv.Now()
	}
	var res2 applet.Result
	switch {
	case o.terminals:
		l.terminals()
	default:
		res2 = l.sessions(match, matching)
	}
	if err := l.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	return res2
}

// clampCmd bounds the width of the command.
func clampCmd(n int) int {
	return min(max(n, minCmdWidth), maxCmdWidth)
}

// atoi reads the number at the start of s, as atoi of C: after white
// space, with a sign, and 0 when there is none.
func atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	var n int64
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int64(s[i]-'0')
		if n > math.MaxInt32 {
			n = math.MaxInt32
			break
		}
	}
	if neg {
		return -int(n)
	}
	return int(n)
}

// readProcs reads every process, in the order of their start, as w sorts
// them.
func (l *lister) readProcs() error {
	procs, err := proc.Procs(l.inv)
	if err != nil {
		return err
	}
	all, err := proc.All(procs)
	if err != nil {
		return err
	}
	for _, p := range all {
		l.procs = append(l.procs, &wProc{
			p:     p,
			pid:   p.PID,
			ppid:  int(p.Field(proc.FieldPPID)),
			start: p.Field(proc.FieldStart),
			tty:   p.Field(proc.FieldTTY),
			pgrp:  p.Field(proc.FieldPGRP),
			tpgid: p.Field(proc.FieldTPGID),
			ticks: p.Field(proc.FieldUtime) + p.Field(proc.FieldStime),
		})
	}
	slices.SortStableFunc(l.procs, func(a, b *wProc) int {
		return int(min(max(a.start-b.start, -1), 1))
	})
	if buf, err := procs.ReadFile(0, "stat"); err == nil {
		for _, line := range strings.Split(string(buf), "\n") {
			if v, ok := strings.CutPrefix(line, "btime "); ok {
				l.btime, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			}
		}
	}
	return nil
}

// sessions writes a line for each session of systemd-logind whose class
// is a user, or, when it has none, for each user in the files of the system.
func (l *lister) sessions(match string, matching bool) applet.Result {
	if ids := utmp.SessionIDs(l.inv); len(ids) > 0 {
		for _, id := range ids {
			if l.ctx.Err() != nil {
				return applet.Canceled(l.ctx)
			}
			s, err := utmp.ReadSession(l.inv, id)
			class, ok := "", false
			if err == nil {
				class, ok = s.Get("CLASS")
			}
			if !ok {
				return l.fail("session get class failed", err)
			}
			if !utmp.IsUserClass(class) {
				continue
			}
			name, ok := s.Get("USER")
			if !ok {
				return l.fail("get user name failed", nil)
			}
			if !matching || name == match {
				l.show(s, name, nil)
			}
		}
		return applet.Exit(0)
	}
	recs, err := utmp.ReadSystem(l.ctx, l.inv, utmp.UserOnly)
	if err != nil {
		return applet.Canceled(l.ctx)
	}
	for i := range recs {
		r := &recs[i]
		if !matching || sameName(r.User, match) {
			l.show(nil, r.User, r)
		}
	}
	return applet.Exit(0)
}

// fail writes the error of a session, as error of glibc writes it, and
// returns the status 1. A missing variable of a session fails with ENXIO.
func (l *lister) fail(what string, err error) applet.Result {
	if err == nil {
		err = syscall.ENXIO
	}
	if ferr := l.out.Flush(); ferr != nil {
		return l.inv.WriteError(ferr)
	}
	l.inv.Errorf("%s: %s", what, applet.ErrorText(err))
	return applet.Exit(1)
}

// sameName reports whether the user user of a record matches name in its
// first utmp.NameSize bytes, as strncmp does.
func sameName(user, name string) bool {
	if len(name) > utmp.NameSize {
		name = name[:utmp.NameSize]
	}
	return user == name
}

// cleanTTY returns the name of a terminal up to its first byte that is not
// a letter, a digit or a slash, and at most utmp.LineSize bytes.
func cleanTTY(s string) string {
	for i := 0; i < len(s) && i < utmp.LineSize; i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/') {
			return s[:i]
		}
	}
	return s[:min(len(s), utmp.LineSize)]
}

// leader returns the leader of the session s, or -1.
func leader(s *utmp.Session) int {
	if v, ok := s.Get("LEADER"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return -1
}

// recordPID returns the process of the record r, or -1 when its form has none.
func recordPID(r *utmp.Record) int {
	if r.NoPID {
		return -1
	}
	return r.PID
}

// sessionTTY returns the terminal of a session or of a record, as
// get_session_tty of w finds it: from the session, then from the record,
// then from the children of the leader and their children.
func (l *lister) sessionTTY(s *utmp.Session, r *utmp.Record) string {
	lead := -1
	if s != nil {
		if t, ok := s.Get("TTY"); ok {
			return cleanTTY(t)
		}
		lead = leader(s)
	}
	if r != nil {
		if t := cleanTTY(r.Line); t != "" {
			return t
		}
		if lead == -1 {
			lead = recordPID(r)
		}
	}
	if lead == -1 {
		return ""
	}
	for i, p := range l.procs {
		if p.ppid != lead {
			continue
		}
		if p.tty != 0 {
			return ttyName(p)
		}
		for _, q := range l.procs[i:] {
			if q.ppid == p.pid && q.tty != 0 {
				return ttyName(q)
			}
		}
	}
	return ""
}

// ttyName returns the name of the terminal of the process p, at most
// utmp.NameSize bytes.
func ttyName(p *wProc) string {
	s := p.p.Terminal()
	return s[:min(len(s), utmp.NameSize)]
}

// device returns the number of the device of the terminal tty, as
// get_tty_device of w finds it, or -1.
func (l *lister) device(tty string) int64 {
	if strings.HasPrefix(tty, "/") {
		if fi, err := l.inv.Stat(tty); err == nil {
			if st, ok := vfs.StatOf(fi); ok {
				return int64(st.Rdev)
			}
		}
	}
	for _, p := range []string{"/dev/" + tty, "/dev/tty" + tty, "/dev/pts/" + tty} {
		if len(p) > 31 {
			p = p[:31]
		}
		if n, ok := utmp.Device(l.inv, p); ok {
			return n
		}
	}
	return -1
}

// best is what bestProc finds for a session.
type best struct {
	found  bool
	jcpu   int64
	pcpu   int64
	pid    int
	cmd    string
	setCmd bool
}

// bestProc sums the time of the processes on the terminal tty, and finds
// the process that the session runs now, as find_best_proc of w does.
func (l *lister) bestProc(s *utmp.Session, r *utmp.Record, tty string) best {
	b := best{pid: -1, cmd: "-"}
	uid := -1
	if !l.o.ignoreUser {
		if s != nil {
			v, ok := s.Get("UID")
			n, err := strconv.Atoi(v)
			if !ok || err != nil {
				return b
			}
			uid = n
		} else {
			u, err := lookupUser(l.inv, r.User)
			if err != nil {
				return b
			}
			uid = u.UID
		}
	}
	line := l.device(tty)
	utPID := -1
	if r != nil {
		utPID = recordPID(r)
		// Without a process, the terminal says that the login is there.
		b.found = r.NoPID && line != -1
	} else if s != nil {
		utPID = leader(s)
	}
	var bestTime, second int64
	for _, p := range l.procs {
		if p.pid == utPID {
			b.found = true
			if bestTime == 0 {
				bestTime = p.start
				b.cmd, b.pid, b.pcpu = p.cmdline(), p.pid, p.ticks
			}
		}
		if p.tty != line {
			continue
		}
		b.jcpu += p.ticks
		if !(second != 0 && p.start <= second) {
			second = p.start
			if b.cmd == "-" {
				b.cmd, b.pid, b.pcpu = p.cmdline(), p.pid, p.ticks
			}
		}
		if !l.o.ignoreUser {
			ruid, euid := p.ids()
			if uid != euid && uid != ruid {
				continue
			}
		}
		if p.pgrp != p.tpgid || p.start <= bestTime {
			continue
		}
		bestTime = p.start
		b.cmd, b.pid, b.pcpu = p.cmdline(), p.pid, p.ticks
	}
	return b
}

// lookupUser finds the user name in the database of users of inv.
func lookupUser(inv *applet.Invocation, name string) (applet.User, error) {
	if inv.Host.Users == nil {
		return applet.User{}, applet.ErrNotFound
	}
	return inv.Host.Users.LookupUser(name, 0, false)
}

// show writes the line of a session of systemd-logind, or of a record of
// the utmp file, as showinfo of w writes it. A session whose leader does
// not exist is left out.
func (l *lister) show(s *utmp.Session, name string, r *utmp.Record) {
	tty := l.sessionTTY(s, r)
	b := l.bestProc(s, r, tty)
	if !b.found {
		return
	}
	if len(name) > utmp.NameSize {
		name = name[:utmp.NameSize]
	}
	l.userTTY(name, tty)
	if l.o.from {
		l.writeFrom(s, r)
	}
	if l.o.long {
		var t int64
		if s != nil {
			t = realtime(s)
		} else {
			t = r.Sec
		}
		l.loginTime(t)
	}
	switch {
	case r != nil && strings.HasPrefix(r.Line, ":"):
		l.out.WriteString(" ?xdm? ")
	case tty != "":
		l.ival7(l.idle(tty), 0)
	default:
		l.out.WriteString("       ")
	}
	l.cpu(b.jcpu, b.pcpu)
	maxCmd := l.maxCmd
	if l.o.pids {
		utPID := -1
		if r != nil {
			utPID = recordPID(r)
		} else if s != nil {
			utPID = leader(s)
		}
		maxCmd = l.writePIDs(fmt.Sprintf(" %d/%d", utPID, b.pid), maxCmd)
	}
	l.command(b.cmd, maxCmd)
}

// realtime returns the second at which the session s started.
func realtime(s *utmp.Session) int64 {
	v, _ := s.Get("REALTIME")
	n, _ := strconv.ParseUint(v, 10, 64)
	return int64(n / 1000000)
}

// userTTY writes the columns of the user and the terminal.
func (l *lister) userTTY(name, tty string) {
	if len(name) > l.userLen {
		name = name[:l.userLen]
	}
	if len(tty) > 8 {
		tty = tty[:8]
	}
	fmt.Fprintf(l.out, "%-*s%-9s", l.userLen+1, name, tty)
}

// cpu writes the columns JCPU and PCPU in the long format.
func (l *lister) cpu(jcpu, pcpu int64) {
	if !l.o.long {
		return
	}
	l.ival7(jcpu/proc.Hz, int(jcpu%proc.Hz*100/proc.Hz))
	if pcpu > 0 {
		l.ival7(pcpu/proc.Hz, int(pcpu%proc.Hz*100/proc.Hz))
	} else {
		l.out.WriteString("   ?   ")
	}
}

// writePIDs writes the IDs of -p, and returns the width left for the
// command.
func (l *lister) writePIDs(s string, maxCmd int) int {
	l.out.WriteString(s)
	if len(s) > maxCmd {
		return 0
	}
	return maxCmd - len(s)
}

// command writes the command, cut to maxCmd bytes, and the end of the
// line.
func (l *lister) command(cmd string, maxCmd int) {
	if len(cmd) > maxCmd {
		cmd = cmd[:maxCmd]
	}
	l.out.WriteString(" " + cmd + "\n")
}

// idle returns the seconds since the last use of the terminal tty, or 0
// when it cannot be read.
func (l *lister) idle(tty string) int64 {
	fi, err := l.inv.Stat("/dev/" + tty)
	if err != nil {
		return 0
	}
	last := fi.ModTime()
	if st, ok := vfs.StatOf(fi); ok && st.Atime.After(st.Mtime) {
		last = st.Atime
	}
	return l.now.Unix() - last.Unix()
}

// ival7 writes a time of t seconds and centi hundredths in 7 columns, as
// print_time_ival7 of w writes it.
func (l *lister) ival7(t int64, centi int) {
	out := l.out
	switch {
	case t < 0:
		out.WriteString("   ?   ")
	case t >= 48*60*60:
		fmt.Fprintf(out, " %2ddays", t/(24*60*60))
	case l.o.oldStyle && t >= 60*60:
		fmt.Fprintf(out, " %2d:%02d ", t/(60*60), t/60%60)
	case l.o.oldStyle && t > 60:
		fmt.Fprintf(out, " %2d:%02dm", t/60, t%60)
	case l.o.oldStyle:
		out.WriteString("       ")
	case t >= 60*60:
		fmt.Fprintf(out, " %2d:%02dm", t/(60*60), t/60%60)
	case t > 60:
		fmt.Fprintf(out, " %2d:%02d ", t/60, t%60)
	default:
		fmt.Fprintf(out, " %2d.%02ds", t, centi)
	}
}

// loginTime writes the time of the login logt in 7 columns, as
// print_logintime of w writes it: the time of day for a login of today or
// of the last 12 hours, the day of the week and the hour for one of the
// last 6 days, and the date otherwise.
func (l *lister) loginTime(logt int64) {
	now := l.now.In(l.loc)
	cur := now.Unix()
	lt := time.Unix(logt, 0).In(l.loc)
	switch {
	case cur-logt > 12*60*60 && lt.YearDay() != now.YearDay() && cur-logt > 6*24*60*60:
		fmt.Fprintf(l.out, " %02d%3s%02d", lt.Day(), lt.Format("Jan"), lt.Year()%100)
	case cur-logt > 12*60*60 && lt.YearDay() != now.YearDay():
		fmt.Fprintf(l.out, " %3s%02d  ", lt.Format("Mon"), lt.Hour())
	default:
		fmt.Fprintf(l.out, " %02d:%02d  ", lt.Hour(), lt.Minute())
	}
}

// writeFrom writes the column of the remote host, as print_from of w
// writes it.
func (l *lister) writeFrom(s *utmp.Session, r *utmp.Record) {
	switch {
	case s != nil:
		h, _ := s.Get("REMOTE_HOST")
		l.host(h)
	case r == nil:
		l.host("")
	case l.o.ip:
		addr := ipText(r.Addr)
		if len(addr) > l.fromLen {
			addr = addr[:l.fromLen]
		}
		if addr == "" {
			l.host(r.Host)
			return
		}
		l.out.WriteString(addr)
		l.display(r.Host, l.fromLen-len(addr))
	default:
		l.host(r.Host)
	}
}

// ipText returns the address of a record as text, or "" when it has none.
func ipText(a [16]byte) string {
	var w [4][4]byte
	for i := range w {
		copy(w[i][:], a[i*4:])
	}
	zero := [4]byte{}
	// An IPv4 address mapped into IPv6 goes back to IPv4.
	if w[0] == zero && w[1] == zero && w[2] == [4]byte{0, 0, 0xff, 0xff} {
		w[0], w[1], w[2], w[3] = w[3], zero, zero, zero
	}
	if w[1] != zero || w[2] != zero || w[3] != zero {
		return netip.AddrFrom16(a16(w)).String()
	}
	if w[0] == zero {
		return ""
	}
	return netip.AddrFrom4(w[0]).String()
}

// a16 joins four words into 16 bytes.
func a16(w [4][4]byte) [16]byte {
	var a [16]byte
	for i := range w {
		copy(a[i*4:], w[i][:])
	}
	return a
}

// isPrint reports whether c prints in the C locale.
func isPrint(c byte) bool {
	return c >= ' ' && c < 0x7f
}

// host writes the host h in the column FROM, as print_host of w: up to
// the first byte that does not print or is a space, which becomes a "-",
// and a "-" when the host is empty.
func (l *lister) host(h string) {
	width := 0
	for i := 0; i < len(h) && i < l.fromLen; i++ {
		c := h[i]
		if c == 0 {
			break
		}
		if isPrint(c) && c != ' ' {
			l.out.WriteByte(c)
			width++
			continue
		}
		l.out.WriteByte('-')
		width++
		break
	}
	if width == 0 {
		l.out.WriteByte('-')
		width++
	}
	for ; width < l.fromLen; width++ {
		l.out.WriteByte(' ')
	}
}

// display writes the display of the host h after an address, or the
// interface of an IPv6 link address, in rest columns, as
// print_display_or_interface of w writes it.
func (l *lister) display(h string, rest int) {
	if rest <= 0 {
		return
	}
	n := len(h)
	scan := func(i int, stop byte) int {
		for i < n && h[i] != stop && isPrint(h[i]) {
			i++
		}
		return i
	}
	put := func(i int) {
		left := n - i
		if left > rest {
			left = rest
		}
		for left > 0 && i < n && isPrint(h[i]) && h[i] != ' ' {
			l.out.WriteByte(h[i])
			left--
			rest--
			i++
		}
		if left > 0 && i < n {
			l.out.WriteByte('-')
			rest--
		}
	}
	d := scan(0, ':')
	if d < n && h[d] == ':' {
		t := scan(d+1, ':')
		if t >= n || h[t] != ':' {
			put(d)
		} else if t = scan(t, '%'); t < n && h[t] == '%' {
			put(t)
		}
	}
	for ; rest > 0; rest-- {
		l.out.WriteByte(' ')
	}
}

// terminals writes a line for each terminal that has processes, for -t, as
// print_user_terminals of w does. A getty, whose parent is 0 or 1, is
// left out.
func (l *lister) terminals() {
	ps := slices.Clone(l.procs)
	slices.SortStableFunc(ps, func(a, b *wProc) int {
		return int(min(max(a.tty-b.tty, -1), 1))
	})
	var group []*wProc
	flush := func() {
		if len(group) == 0 {
			return
		}
		first, last := group[0], group[0]
		jcpu := first.ticks
		for _, p := range group[1:] {
			if last.start == 0 || last.start < p.start {
				last = p
			}
			jcpu += p.ticks
		}
		l.terminalUser(first, last, jcpu)
		group = group[:0]
	}
	for _, p := range ps {
		if p.tty == 0 || p.ppid == 0 || p.ppid == 1 {
			continue
		}
		if len(group) > 0 && group[0].tty != p.tty {
			flush()
		}
		group = append(group, p)
	}
	flush()
}

// terminalUser writes the line of one terminal for -t.
func (l *lister) terminalUser(first, last *wProc, jcpu int64) {
	tty := ttyName(first)
	uname := "?"
	var s *utmp.Session
	var r *utmp.Record
	if id := l.processSession(last.pid); id != "" {
		// A session whose file cannot be read still counts, with no
		// variables, as sd-login gives it.
		s, _ = utmp.ReadSession(l.inv, id)
		if s == nil {
			s = &utmp.Session{ID: id}
		}
		if v, ok := s.Get("USER"); ok {
			uname = v[:min(len(v), utmp.NameSize)]
		}
	}
	if s == nil {
		r = l.lineRecord(tty)
	}
	if uname == "?" {
		if fi, err := l.inv.Stat("/dev/" + tty); err == nil {
			if st, ok := vfs.StatOf(fi); ok {
				uname = strconv.Itoa(st.UID)
				if l.inv.Host.Users != nil {
					if u, err := l.inv.Host.Users.LookupUser("", st.UID, true); err == nil {
						uname = u.Name
					}
				}
			}
		}
	}
	l.userTTY(uname, tty)
	if l.o.from {
		l.writeFrom(s, r)
	}
	if l.o.long {
		if s != nil {
			l.loginTime(realtime(s))
		} else {
			l.loginTime(first.start/proc.Hz + l.btime)
		}
	}
	l.ival7(l.idle(tty), 0)
	l.cpu(jcpu, first.ticks)
	maxCmd := l.maxCmd
	if l.o.pids {
		utPID := -1
		if s != nil {
			utPID = leader(s)
		}
		if utPID == -1 && r != nil {
			utPID = recordPID(r)
		}
		maxCmd = l.writePIDs(fmt.Sprintf(" %6d/%6d", utPID, last.pid), maxCmd)
	}
	l.command(last.cmdline(), maxCmd)
}

// processSession returns the session of systemd-logind of the process pid,
// from the scope of its control group, such as session-4.scope, or "".
func (l *lister) processSession(pid int) string {
	procs, err := proc.Procs(l.inv)
	if err != nil {
		return ""
	}
	buf, err := procs.ReadFile(pid, "cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(buf), "\n") {
		p, ok := strings.CutPrefix(line, "0::")
		if !ok {
			continue
		}
		for _, part := range strings.Split(p, "/") {
			if strings.HasSuffix(part, ".slice") || part == "" {
				continue
			}
			id, ok := strings.CutPrefix(part, "session-")
			if !ok {
				return ""
			}
			id, ok = strings.CutSuffix(id, ".scope")
			if !ok || id == "" {
				return ""
			}
			return id
		}
	}
	return ""
}

// lineRecord returns the first record of a login or of a user on the
// terminal tty, as getutline of glibc finds it, or nil.
func (l *lister) lineRecord(tty string) *utmp.Record {
	recs, _ := utmp.ReadSystem(l.ctx, l.inv, 0)
	if len(tty) > utmp.NameSize-1 {
		tty = tty[:utmp.NameSize-1]
	}
	for i := range recs {
		r := &recs[i]
		if (r.Type == utmp.LoginProcess || r.Type == utmp.UserProcess) && r.Line == tty {
			return r
		}
	}
	return nil
}
