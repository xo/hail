// Package last holds the applets last and lastb, which follow last and lastb
// of util-linux 2.42.4 (D47, D51). They read the log of logins of each
// system. See the package utmp for the forms of that log.
package last

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/utmp"
	"github.com/xo/hail/vfs"
)

// Last is the applet last.
var Last = &applet.Command{Name: "last", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, false)
}}

// Lastb is the applet lastb, which shows the logins that failed.
var Lastb = &applet.Command{Name: "lastb", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, true)
}}

// timeFormat is how the times show: the layout of a login, that of a logout,
// and the width of each.
type timeFormat struct {
	name              string
	login, logout     string
	inWidth, outWidth int
	// begins is the layout of the line at the end.
	begins string
	// joined is true when the words after a time are in the field of the
	// logout alone, as in "gone - no logout".
	joined bool
}

const (
	ctimeLayout = "Mon Jan _2 15:04:05 2006"
	isoLayout   = "2006-01-02T15:04:05-07:00"
)

// timeFormats are the formats of --time-format.
var timeFormats = []timeFormat{
	{name: "notime"},
	{name: "short", login: "Mon Jan _2 15:04", logout: "- 15:04", inWidth: 16, outWidth: 7, begins: ctimeLayout},
	{name: "full", login: ctimeLayout, logout: "- " + ctimeLayout, inWidth: 24, outWidth: 26, begins: ctimeLayout, joined: true},
	{name: "iso", login: isoLayout, logout: "- " + isoLayout, inWidth: 25, outWidth: 27, begins: isoLayout, joined: true},
}

// lister holds the options and the state of one run.
type lister struct {
	ctx context.Context
	inv *applet.Invocation
	out *bufio.Writer
	// failures is true for lastb.
	failures bool
	// tty is true when the output goes to a terminal, which gets no control
	// character of a name (D82).
	tty bool

	format                                    timeFormat
	hostLast, dns, ip, noHost, wide, extended bool
	tabs, hasSince, hasUntil, hasPresent      bool
	since, until, present                     int64
	limit                                     int
	operands                                  []string

	now, bootTime int64
	zone          *time.Location
	// shown is the number of rows so far, of every file.
	shown int
	names map[string]string
}

// run runs last, or lastb when failures is true.
func run(ctx context.Context, inv *applet.Invocation, failures bool) applet.Result {
	l := &lister{ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout), failures: failures, tty: inv.IsTerminal(1), format: timeFormats[1], zone: inv.Zone(), names: make(map[string]string)}
	now := inv.Now().In(l.zone)
	l.now = now.Unix()
	var files []string
	timeFlag := func(v *int64, set *bool) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			var ok bool
			if *v, ok = parseTime(s, now); !ok {
				inv.Errorf("invalid time value \"%s\"", applet.SafeText(s))
				return &applet.Stop{Status: 1}
			}
			// As in the reference, the time 0 is no limit.
			*set = *v != 0
			return nil
		})
	}
	// -F and --time-format exclude each other.
	formatFlag := ""
	exclude := func(name string) error {
		if formatFlag != "" && formatFlag != name {
			inv.Errorf("options --%s and --%s cannot be combined", formatFlag, name)
			return &applet.Stop{Status: 1}
		}
		formatFlag = name
		return nil
	}
	flags := ox.Flags().
		Var("limit", "show at most NUMBER lines, as -NUMBER does", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
			n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 32)
			if err != nil {
				if errors.Is(err, strconv.ErrRange) {
					err = syscall.ERANGE
				}
				ulopt.NumberError(inv, "failed to parse number", applet.SafeText(s), err)
				return &applet.Stop{Status: 1}
			}
			l.limit = int(n)
			return nil
		}), ox.Short("n"), ox.Spec("NUMBER")).
		Bool("hostlast", "show the host in the last column", ox.Bind(&l.hostLast), ox.Short("a")).
		Bool("dns", "look up the name of each address", ox.Bind(&l.dns), ox.Short("d")).
		Var("file", "read FILE and not the log of the system", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
			files = append(files, s)
			return nil
		}), ox.Short("f"), ox.Spec("FILE")).
		Hook("fulltimes", "show the date and the seconds of each time", func(*ox.Context) error {
			l.format = timeFormats[2]
			return exclude("fulltimes")
		}, ox.Short("F")).
		Bool("ip", "show the address of the host", ox.Bind(&l.ip), ox.Short("i")).
		Var("present", "show who was logged in at TIME", ox.HookT, timeFlag(&l.present, &l.hasPresent), ox.Short("p"), ox.Spec("TIME")).
		Bool("nohostname", "leave out the host", ox.Bind(&l.noHost), ox.Short("R")).
		Var("since", "show the logins since TIME", ox.HookT, timeFlag(&l.since, &l.hasSince), ox.Short("s"), ox.Spec("TIME")).
		Var("until", "show the logins until TIME", ox.HookT, timeFlag(&l.until, &l.hasUntil), ox.Short("t"), ox.Spec("TIME")).
		Bool("tab-separated", "put a tab between two columns", ox.Bind(&l.tabs), ox.Short("T")).
		Var("time-format", "show the times as notime, short, full or iso", ox.HookT, ox.Default(func(_ *ox.Context, s string) error {
			if err := exclude("time-format"); err != nil {
				return err
			}
			for _, f := range timeFormats {
				if f.name == s {
					l.format = f
					return nil
				}
			}
			inv.Errorf("unknown time format: %s", applet.SafeText(s))
			return &applet.Stop{Status: 1}
		}), ox.Spec("FORMAT")).
		Bool("fullnames", "show the whole names of the users and the hosts", ox.Bind(&l.wide), ox.Short("w")).
		Bool("system", "show the shutdowns and the changes of the run level too", ox.Bind(&l.extended), ox.Short("x"))
	for d := range 10 {
		flags = flags.Hook(strconv.Itoa(d), "a digit of -NUMBER", func(*ox.Context) {
			// The limit is a number of 32 bits.
			l.limit = min(l.limit*10+d, 1<<31-1)
		}, ox.Short(strconv.Itoa(d)), ox.ShortOnly(), ox.Hidden(true))
	}
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "show the last logins, or those that failed as lastb",
		Operands: "[USER|TTY]...",
		Flags:    flags,
		// The other names are in the order of the flags.
		LongOptions: []string{"help"},
	})
	if !ok {
		return res
	}
	l.operands = operands
	l.bootTime = l.boot()
	if len(files) == 0 {
		files = []string{""}
	}
	for _, name := range files {
		if err := l.file(name); err != nil {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			if we := (writeError{}); errors.As(err, &we) {
				return inv.WriteError(we.error)
			}
			_ = l.out.Flush()
			inv.Errorf("%v", err)
			return applet.Exit(1)
		}
	}
	if err := l.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// writeError is the error of a write to the standard output.
type writeError struct{ error }

// source gives the records of a log, the newest first.
type source interface {
	// Prev returns the next record. ok is false at the end.
	Prev() (r utmp.Record, ok bool, err error)
	// First returns the time of the oldest record.
	First() time.Time
	Close() error
}

// defaultLog returns the file of the logins of the system goos, or of the
// logins that failed. It is empty for a system that has none.
func defaultLog(inv *applet.Invocation, goos string, failures bool) string {
	switch {
	case failures && goos == "linux":
		return utmp.BtmpPath
	case failures:
		return ""
	}
	switch goos {
	case "linux", "openbsd":
		return utmp.WtmpPath
	case "freebsd", "dragonfly":
		return utmp.UtxPath
	case "netbsd":
		if _, err := inv.Stat(utmp.WtmpxPath); err != nil {
			if _, err := inv.Stat(utmp.WtmpPath); err == nil {
				return utmp.WtmpPath
			}
		}
		return utmp.WtmpxPath
	}
	return ""
}

// open opens the log at the path name, or the log of the system when name is
// empty. It returns the name that the end of the output shows.
func (l *lister) open(name string) (source, string, error) {
	if name == "" {
		name = defaultLog(l.inv, runtime.GOOS, l.failures)
	}
	if name != "" {
		// A terminal could act on a control character of the name.
		shown := applet.SafeText(name)
		log, err := utmp.OpenLog(l.inv, name, utmp.Native(runtime.GOOS))
		switch {
		case errors.Is(err, syscall.ESPIPE):
			return nil, "", fmt.Errorf("seek on %s failed: %s", shown, applet.ErrorText(applet.Unwrap(err)))
		case err != nil:
			return nil, "", fmt.Errorf("cannot open %s: %s", shown, applet.ErrorText(applet.Unwrap(err)))
		}
		return log, path.Base(name), nil
	}
	if l.failures {
		return nil, "", errors.New("this system keeps no log of the logins that failed: name a file with -f")
	}
	if l.inv.Host.Logins == nil {
		return nil, "", errNoLog
	}
	log, err := newEntries(l.inv.Host.Logins)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, "", errNoLog
	}
	return log, "wtmp", err
}

// errNoLog is the error of a system without a log of logins for hail, such as
// Windows.
var errNoLog = errors.New("this system has no log of logins that hail can read: name a file with -f")

// kind says how a session ended.
type kind int

const (
	// ended is a session with a time of its end.
	ended kind = iota
	// crashed and stopped are sessions that a crash and a shutdown ended.
	crashed
	stopped
	// loggedIn and gone are sessions with no end. The user of the second
	// one is not logged in.
	loggedIn
	gone
	// running is a boot or a run level with no end.
	running
	// moment is a change of the clock.
	moment
)

// errLimit stops a file after the number of rows of -n.
var errLimit = errors.New("limit")

// file shows the log at the path name.
func (l *lister) file(name string) error {
	log, shown, err := l.open(name)
	if err != nil {
		return err
	}
	defer log.Close()
	if err := l.records(log); err != nil && err != errLimit {
		return err
	}
	if l.format.begins == "" {
		return nil
	}
	_, err = fmt.Fprintf(l.out, "\n%s begins %s\n", l.clean(shown), log.First().In(l.zone).Format(l.format.begins))
	if err != nil {
		return writeError{err}
	}
	return nil
}

// records shows the records of log. It goes from the newest record to the
// oldest, so it sees the end of a session before its start.
func (l *lister) records(log source) error {
	// ends holds the time of the newest record so far of each terminal.
	ends := make(map[string]int64)
	// lastBoot and lastDown are the times of the boot and of the shutdown
	// that come next, and lastLevel that of the next run level. how says how
	// a session ended that was still there at that boot.
	var lastBoot, lastDown, lastLevel int64
	how := crashed
	for {
		if err := l.ctx.Err(); err != nil {
			return err
		}
		r, ok, err := log.Prev()
		if err != nil {
			return fmt.Errorf("cannot read the log: %s", applet.ErrorText(applet.Unwrap(err)))
		}
		if !ok {
			return nil
		}
		if l.hasSince && r.Sec < l.since || l.hasUntil && r.Sec > l.until {
			continue
		}
		if l.failures {
			if err := l.show(r, r.Sec, ended); err != nil {
				return err
			}
			continue
		}
		key := r.Key
		if key == "" {
			key = r.Line
		}
		down := false
		switch classify(&r); {
		case r.Type == shutdownType:
			if l.extended {
				r.Line = "system down"
				if err := l.show(r, lastBoot, ended); err != nil {
					return err
				}
			}
			lastDown, lastLevel, down = r.Sec, r.Sec, true
			how = stopped
		case r.Type == utmp.OldTime, r.Type == utmp.NewTime:
			if l.extended {
				r.Line = "old time"
				if r.Type == utmp.NewTime {
					r.Line = "new time"
				}
				if err := l.show(r, lastDown, moment); err != nil {
					return err
				}
			}
		case r.Type == utmp.BootTime:
			r.Line = "system boot"
			k := ended
			if lastDown == 0 {
				k = running
			}
			if err := l.show(r, lastDown, k); err != nil {
				return err
			}
			lastBoot, down = r.Sec, true
			how = crashed
		case r.Type == utmp.RunLevel:
			level := byte(r.PID)
			if l.extended {
				r.Line = "(to lvl " + string([]byte{level}) + ")"
				if level == 0 {
					// The NUL ends the text of the reference.
					r.Line = "(to lvl "
				}
				k := ended
				if lastLevel == 0 {
					k = running
				}
				if err := l.show(r, lastLevel, k); err != nil {
					return err
				}
			}
			if level == '0' || level == '6' {
				lastDown, down = r.Sec, true
				how = stopped
			}
			lastLevel = r.Sec
		case r.Type == utmp.UserProcess:
			end, k := ends[key], ended
			if _, ok := ends[key]; !ok {
				switch {
				case lastBoot == 0 && l.isGone(&r):
					end, k = l.now, gone
				case lastBoot == 0:
					end, k = l.now, loggedIn
				default:
					end, k = lastBoot, how
				}
			}
			if err := l.show(r, end, k); err != nil {
				return err
			}
			ends[key] = r.Sec
		case r.Type == utmp.DeadProcess:
			if r.Line != "" || r.Key != "" {
				ends[key] = r.Sec
			}
		}
		if down {
			lastBoot = r.Sec
			clear(ends)
		}
	}
}

// shutdownType is the type of a record of a shutdown, which utmp has no type
// for: it is a record of the user shutdown.
const shutdownType = 254

// classify corrects the type of r. Many programs write a boot, a shutdown and
// a change of the clock with a type that says something else.
func classify(r *utmp.Record) {
	switch {
	case r.Line == "~" && r.User == "shutdown":
		r.Type = shutdownType
	case r.Line == "~" && r.User == "reboot":
		r.Type = utmp.BootTime
	case r.Line == "~" && r.User == "runlevel":
		r.Type = utmp.RunLevel
	case r.Type != utmp.DeadProcess && r.User != "" && r.Line != "" && r.User != "LOGIN" && r.Line != "~":
		r.Type = utmp.UserProcess
	}
	switch {
	case r.User == "":
		r.Type = utmp.DeadProcess
	case r.User == "date" && r.Line == "|":
		r.Type = utmp.OldTime
	case r.User == "date" && r.Line == "{":
		r.Type = utmp.NewTime
	}
}

// boot returns the time of the boot of the system, or 0.
func (l *lister) boot() int64 {
	if l.inv.Host.Procs == nil {
		return 0
	}
	buf, err := l.inv.Host.Procs.ReadFile(0, "stat")
	if err != nil {
		return 0
	}
	for line := range strings.SplitSeq(string(buf), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n
		}
	}
	return 0
}

// isGone reports whether the user of the login r, which has no logout, is not
// logged in any more. The system can have lost the record of the logout. A
// login is still there when it is newer than the boot, and when the process
// of the record, or else the terminal, belongs to its user.
func (l *lister) isGone(r *utmp.Record) bool {
	host := &l.inv.Host
	if r.Sec < l.bootTime || host.Users == nil {
		return true
	}
	u, err := host.Users.LookupUser(r.User, 0, false)
	if err != nil {
		return true
	}
	if host.Procs != nil && r.PID > 0 {
		if buf, err := host.Procs.ReadFile(r.PID, "loginuid"); err == nil {
			uid, err := strconv.ParseUint(strings.TrimSpace(string(buf)), 10, 32)
			return err != nil || uint32(uid) != uint32(u.UID)
		}
	}
	if r.Line == "" || slices.Contains(strings.Split(r.Line, "/"), "..") {
		return true
	}
	fi, err := l.inv.Stat("/dev/" + r.Line)
	if err != nil {
		return true
	}
	st, ok := vfs.StatOf(fi)
	return !ok || st.UID != u.UID
}

// matches reports whether an operand names the user or the terminal of r. A
// terminal can lack its "tty".
func (l *lister) matches(r *utmp.Record) bool {
	return len(l.operands) == 0 || slices.ContainsFunc(l.operands, func(s string) bool {
		return r.User == s || r.Line == s || r.Line == "tty"+s
	})
}

// show writes the row of the record r, whose session ended at end as k says.
// It returns errLimit after the last row of -n.
func (l *lister) show(r utmp.Record, end int64, k kind) error {
	if !l.matches(&r) {
		return nil
	}
	if l.hasPresent && (r.Sec > l.present || k <= stopped && end != 0 && end < l.present) {
		return nil
	}
	out, length := l.end(r.Sec, end, k)
	sep := " "
	if l.tabs {
		sep = "\t"
	}
	fields := []string{l.name(r.User, 8), pad(r.Line[:min(len(r.Line), 12)], 12)}
	host := ""
	if !l.noHost {
		host = l.host(&r)
	}
	if !l.hostLast && !l.noHost {
		fields = append(fields, l.name(host, 16))
	}
	in := ""
	if l.format.login != "" {
		in = time.Unix(r.Sec, 0).In(l.zone).Format(l.format.login)
	}
	fields = append(fields, pad(in, l.format.inWidth), pad(out, l.format.outWidth))
	if l.hostLast {
		fields = append(fields, pad(length[:min(len(length), 12)], 12), host)
	} else {
		fields = append(fields, length)
	}
	for i, f := range fields {
		fields[i] = l.clean(f)
	}
	if _, err := io.WriteString(l.out, strings.TrimRight(strings.Join(fields, sep), " \t\n\v\f\r")+"\n"); err != nil {
		return writeError{err}
	}
	l.shown++
	if l.limit > 0 && l.shown >= l.limit {
		return errLimit
	}
	return nil
}

// end returns the fields of the end of a session from in to out, and of its
// length.
func (l *lister) end(in, out int64, k kind) (end, length string) {
	words := func(a, b string) (string, string) {
		switch {
		case l.format.joined:
			return a + " " + b, ""
		case l.format.logout == "":
			return "", strings.TrimPrefix(b, "- ")
		}
		return a, b
	}
	switch k {
	case moment:
		return "", ""
	case running:
		return words("  still", "running")
	case loggedIn:
		return words("  still", "logged in")
	case gone:
		if l.format.joined {
			return "  gone - no logout", ""
		}
		return words("   gone", "- no logout")
	}
	length = span(out - in)
	switch {
	case l.format.logout == "":
	case k == crashed:
		end = "- crash"
	case k == stopped:
		end = "- down"
	default:
		end = time.Unix(out, 0).In(l.zone).Format(l.format.logout)
	}
	return end, length
}

// span returns the length of a session of secs seconds. A clock that went
// back gives a negative one.
func span(secs int64) string {
	abs := func(n int64) int64 { return max(n, -n) }
	mins, hours, days := secs/60%60, secs/3600%24, secs/86400
	switch {
	case days != 0:
		return fmt.Sprintf("(%d+%02d:%02d)", days, abs(hours), abs(mins))
	case hours != 0:
		return fmt.Sprintf(" (%02d:%02d)", hours, abs(mins))
	case secs >= 0:
		return fmt.Sprintf(" (%02d:%02d)", hours, mins)
	}
	return fmt.Sprintf(" (-00:%02d)", abs(mins))
}

// pad returns s with blanks after it, up to width bytes. The verbs of the
// package fmt count characters.
func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(width-len(s), 0))
}

// name returns the name s in a column of width bytes. A star says that the
// name is cut.
func (l *lister) name(s string, width int) string {
	if !l.wide && len(s) > width {
		return s[:width-1] + "*"
	}
	return pad(s, width)
}

// host returns the host of the record r, as -d and -i ask for it.
func (l *lister) host(r *utmp.Record) string {
	if !l.dns && !l.ip {
		// The reference keeps 255 bytes of a host of 256.
		return r.Host[:min(len(r.Host), 255)]
	}
	a := addrOf(r.Addr)
	text := addrText(a)
	if l.ip || a == netip.IPv4Unspecified() {
		return text
	}
	name, ok := l.names[text]
	if !ok {
		var err error
		if name, err = l.inv.LookupAddr(l.ctx, a.String()); err != nil || name == "" {
			name = text
		}
		l.names[text] = name
	}
	return name
}

// addrOf returns the address of a record. An address of IPv4 is the first
// word.
func addrOf(b [16]byte) netip.Addr {
	if [12]byte(b[4:]) == [12]byte{} {
		return netip.AddrFrom4([4]byte(b[:4]))
	}
	return netip.AddrFrom16(b).Unmap()
}

// addrText returns the address a as inet_ntop(3) writes it. It differs from
// the package netip for an address with only its last 32 bits set.
func addrText(a netip.Addr) string {
	if b := a.As16(); a.Is6() && [12]byte(b[:12]) == [12]byte{} && binary.BigEndian.Uint16(b[12:]) != 0 {
		return "::" + netip.AddrFrom4([4]byte(b[12:])).String()
	}
	return a.String()
}

// clean returns the field s with each control character as a star and a
// letter, and each byte outside ASCII in octal, as the reference writes them.
// The reference keeps a bell, a tab, a line feed and a carriage return. A
// terminal gets these as a star and a letter too (D82).
func (l *lister) clean(s string) string {
	plain := func(c byte) bool {
		return c >= ' ' && c < 0x7f || !l.tty && (c == '\a' || c == '\t' || c == '\n' || c == '\r')
	}
	i := 0
	for i < len(s) && plain(s[i]) {
		i++
	}
	if i == len(s) {
		return s
	}
	b := []byte(s[:i])
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case plain(c):
			b = append(b, c)
		case c < 0x80:
			b = append(b, '*', c^0x40)
		default:
			b = fmt.Appendf(b, "\\%03o", c)
		}
	}
	return string(b)
}
