// Package logger is the applet logger, which follows logger of util-linux
// (D47, D51). It sends messages to the system log: to the socket /dev/log,
// to another socket of the local system, or to a remote server over UDP
// or TCP, through the part Net of the host.
package logger

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Logger is the applet logger.
var Logger = &applet.Command{Name: "logger", Run: run}

// The formats of a message.
const (
	formatLocal = iota
	format3164
	format5424
)

// options holds what the flags of logger ask for.
type options struct {
	pid       bool
	id        string
	idSet     bool
	file      string
	fileSet   bool
	skipEmpty bool
	noAct     bool
	prio      int
	octet     bool
	prefix    bool
	stderr    bool
	size      int
	tag       string
	tagSet    bool
	server    string
	port      string
	tcp, udp  bool
	format    int
	formatSet bool
	noTime    bool
	noTQ      bool
	noHost    bool
	sd        []element
	msgid     string
	socket    string
	sockErr   string
	journald  bool
}

// element is an element of structured data of RFC 5424.
type element struct {
	id     string
	params []string
}

// run runs logger.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{prio: 8 | 5, size: 1024, sockErr: "auto"}
	fail := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: 1}
	}
	value := func(f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "send a message to the system log",
		Operands:     "[MESSAGE]",
		LongOptions:  []string{"stderr", "socket", "socket-errors", "server", "size", "skip-empty", "sd-id", "sd-param"},
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("i", "log the ID of the process of logger", ox.Short("i"), ox.ShortOnly(), ox.Bind(&o.pid)).
			Var("id", "log the ID ID, or the ID of the process", ox.HookT, ox.OptionalValue("ID"), value(func(s string) error {
				o.pid = true
				if s == "" || s == "ID" {
					return nil
				}
				if _, err := strconv.ParseUint(s, 10, 32); err != nil {
					return fail("failed to parse id: '%s'", s)
				}
				o.id, o.idSet = s, true
				return nil
			})).
			Var("file", "log the lines of FILE", ox.HookT, ox.Short("f"), ox.Spec("FILE"), value(func(s string) error {
				o.file, o.fileSet = s, true
				return nil
			})).
			Bool("skip-empty", "do not log the empty lines of a file", ox.Short("e"), ox.Bind(&o.skipEmpty)).
			Bool("no-act", "do everything but write to the log", ox.Bind(&o.noAct)).
			Var("priority", "give the message the priority PRIO", ox.HookT, ox.Short("p"), ox.Spec("PRIO"), value(func(s string) error {
				p, err := priority(s, o.prio)
				if err != nil {
					return fail("%s", err)
				}
				o.prio = p
				return nil
			})).
			Bool("octet-count", "count the bytes of each message, as RFC 6587 does", ox.Bind(&o.octet)).
			Bool("prio-prefix", "read a priority at the start of each line of input", ox.Bind(&o.prefix)).
			Bool("stderr", "write each message to the standard error too", ox.Short("s"), ox.Bind(&o.stderr)).
			Var("size", "cut each message at SIZE bytes", ox.HookT, ox.Short("S"), ox.Spec("SIZE"), value(func(s string) error {
				n, ok := parseSize(s)
				if !ok {
					return fail("failed to parse message size: '%s': Invalid argument", s)
				}
				o.size = n
				return nil
			})).
			Var("tag", "start each line with TAG", ox.HookT, ox.Short("t"), ox.Spec("TAG"), value(func(s string) error {
				o.tag, o.tagSet = s, true
				return nil
			})).
			String("server", "write to the remote server NAME", ox.Short("n"), ox.Spec("NAME"), ox.Bind(&o.server)).
			String("port", "use the port PORT on the server", ox.Short("P"), ox.Spec("PORT"), ox.Bind(&o.port)).
			Hook("tcp", "use TCP only", func(*ox.Context) { o.tcp, o.udp = true, false }, ox.Short("T")).
			Hook("udp", "use UDP only", func(*ox.Context) { o.udp, o.tcp = true, false }, ox.Short("d")).
			Hook("rfc3164", "use the old BSD protocol of syslog", func(*ox.Context) {
				o.format, o.formatSet = format3164, true
			}).
			Var("rfc5424", "use the protocol of syslog, and leave out the parts in SNIP: notime, notq, nohost", ox.HookT, ox.OptionalValue("SNIP"), value(func(s string) error {
				o.format, o.formatSet = format5424, true
				if s == "SNIP" {
					return nil
				}
				for _, w := range strings.Split(s, ",") {
					switch w {
					case "notime":
						o.noTime, o.noTQ = true, true
					case "notq":
						o.noTQ = true
					case "nohost":
						o.noHost = true
					case "":
					default:
						inv.Errorf("ignoring unknown option argument: %s", w)
					}
				}
				return nil
			})).
			Var("sd-id", "add an element ID of structured data", ox.HookT, ox.Spec("ID"), value(func(s string) error {
				if !validID(s) {
					return fail("invalid structured data ID: '%s'", s)
				}
				o.sd = append(o.sd, element{id: s})
				return nil
			})).
			Var("sd-param", "add a parameter NAME=\"VALUE\" to the last element", ox.HookT, ox.Spec("DATA"), value(func(s string) error {
				if len(o.sd) == 0 {
					return fail("--sd-id was not specified for --sd-param %s", s)
				}
				if !validParam(s) {
					return fail("invalid structured data parameter: '%s'", s)
				}
				o.sd[len(o.sd)-1].params = append(o.sd[len(o.sd)-1].params, s)
				return nil
			})).
			Var("msgid", "set the field MSGID of RFC 5424", ox.HookT, ox.Spec("MSGID"), value(func(s string) error {
				if strings.Contains(s, " ") {
					return fail("--msgid cannot contain space")
				}
				o.msgid = s
				return nil
			})).
			String("socket", "write to the Unix socket SOCKET", ox.Short("u"), ox.Spec("SOCKET"), ox.Bind(&o.socket)).
			Var("socket-errors", "print the errors of a Unix socket: on, off or auto", ox.HookT, ox.Spec("WHEN"), value(func(s string) error {
				switch s {
				case "on", "off", "auto":
					o.sockErr = s
				default:
					inv.Errorf("invalid argument: %s: using automatic errors", s)
					o.sockErr = "auto"
				}
				return nil
			})).
			Var("journald", "write an entry of journald", ox.HookT, ox.OptionalValue("FILE"), value(func(string) error {
				o.journald = true
				return nil
			})),
	})
	if !ok {
		return res
	}
	if o.fileSet && len(operands) > 0 {
		inv.Errorf("--file <file> and <message> are mutually exclusive; file is ignored")
	}
	if !o.formatSet && o.server != "" {
		o.format = format5424
	}
	l := &logger{inv: inv, o: o}
	if !o.tagSet {
		l.o.tag = loginName(inv)
	}
	if err := l.open(ctx); err != nil {
		return applet.Exit(1)
	}
	defer l.close()
	if o.journald {
		return applet.Exit(l.status)
	}
	if len(operands) > 0 {
		msg := strings.Join(operands, " ")
		if len(msg) > o.size {
			msg = msg[:o.size]
		}
		l.send(o.prio, msg)
		return applet.Exit(l.status)
	}
	in := inv.Stdin
	if o.fileSet {
		f, err := inv.Open(o.file)
		if err != nil {
			inv.Errorf("file %s: %s", o.file, applet.ErrorText(err))
			return applet.Exit(1)
		}
		defer f.Close()
		in = f
	}
	r := bufio.NewReader(in)
	for {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		line, err := r.ReadString('\n')
		if line == "" && err != nil {
			break
		}
		line = strings.TrimSuffix(line, "\n")
		pri := o.prio
		if o.prefix {
			pri, line = prefix(line, o.prio, l.lastPrio)
			l.lastPrio = pri
		}
		if line == "" && o.skipEmpty {
			continue
		}
		for first := true; first || line != ""; first = false {
			chunk := line
			if o.size > 0 && len(chunk) > o.size {
				chunk = chunk[:o.size]
			}
			line = line[len(chunk):]
			l.send(pri, chunk)
			if o.size == 0 {
				break
			}
		}
		if err != nil {
			break
		}
	}
	return applet.Exit(l.status)
}

// logger sends messages.
type logger struct {
	inv  *applet.Invocation
	o    options
	conn io.WriteCloser
	// stream is true for a connection that carries a stream of messages,
	// which then each end with a newline or start with their length.
	stream bool
	// quiet is true when the errors of the socket are not printed.
	quiet bool
	// lastPrio is the priority of the last line with --prio-prefix, or
	// -1.
	lastPrio int
	status   int
}

// open connects to the log, unless --no-act was given. It writes the
// error, and returns it, when it cannot connect.
func (l *logger) open(ctx context.Context) error {
	l.lastPrio = -1
	if l.o.noAct {
		return nil
	}
	nw := l.inv.Host.Net
	if nw == nil {
		l.inv.Errorf("socket %s: %s", l.socketPath(), applet.ErrorText(errors.ErrUnsupported))
		return errors.ErrUnsupported
	}
	if l.o.journald {
		l.inv.Errorf("journald: %s", applet.ErrorText(errors.ErrUnsupported))
		l.status = 1
		return nil
	}
	if l.o.server != "" {
		port := l.o.port
		if port == "" {
			port = "514"
		}
		network := "udp"
		if l.o.tcp {
			network, l.stream = "tcp", true
		}
		conn, err := nw.Dial(ctx, network, net.JoinHostPort(l.o.server, port))
		if err != nil {
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) {
				name := l.o.port
				if name == "" {
					name = "syslog"
				}
				l.inv.Errorf("failed to resolve name %s port %s: Name or service not known", l.o.server, name)
			} else {
				l.inv.Errorf("failed to connect to %s port %s", l.o.server, port)
			}
			return err
		}
		l.conn = conn
		return nil
	}
	p := l.socketPath()
	conn, err := nw.Dial(ctx, "unixgram", p)
	if err != nil {
		var serr error
		if conn, serr = nw.Dial(ctx, "unix", p); serr == nil {
			l.stream = true
			err = nil
		}
	}
	if err != nil {
		if l.o.sockErr == "off" {
			l.quiet = true
			return nil
		}
		l.inv.Errorf("socket %s: %s", p, applet.ErrorText(err))
		return err
	}
	l.conn = conn
	return nil
}

// socketPath returns the path of the local socket.
func (l *logger) socketPath() string {
	if l.o.socket != "" {
		return l.o.socket
	}
	return "/dev/log"
}

// close closes the connection.
func (l *logger) close() {
	if l.conn != nil {
		l.conn.Close()
	}
}

// send formats the message msg with the priority pri, and sends it.
func (l *logger) send(pri int, msg string) {
	line := l.format(pri, msg)
	if l.o.octet {
		line = strconv.Itoa(len(line)) + " " + line
	}
	if l.o.stderr {
		io.WriteString(l.inv.Stderr, line+"\n")
	}
	if l.conn == nil {
		return
	}
	data := line
	if l.stream && !l.o.octet {
		data += "\n"
	}
	if _, err := io.WriteString(l.conn, data); err != nil && !l.quiet {
		l.inv.Errorf("write failed: %s", applet.ErrorText(err))
		l.status = 1
	}
}

// format returns the message msg with the header of the format of l.
func (l *logger) format(pri int, msg string) string {
	inv := l.inv
	now := inv.Now().In(inv.Zone())
	pid := ""
	if l.o.idSet {
		pid = l.o.id
	} else if l.o.pid {
		pid = strconv.Itoa(inv.PID())
	}
	switch l.o.format {
	case format5424:
		ts, host := "-", "-"
		if !l.o.noTime {
			ts = now.Format("2006-01-02T15:04:05.000000Z07:00")
		}
		if !l.o.noHost {
			host = hostname(inv, false)
		}
		var sd strings.Builder
		if !l.o.noTQ {
			sd.WriteString(timeQuality(inv))
		}
		for _, e := range l.o.sd {
			if len(e.params) > 0 {
				fmt.Fprintf(&sd, "[%s %s]", e.id, strings.Join(e.params, " "))
			}
		}
		return fmt.Sprintf("<%d>1 %s %s %s %s %s %s %s", pri, ts, host, dash(l.o.tag),
			dash(pid), dash(l.o.msgid), dash(sd.String()), msg)
	case format3164:
		return fmt.Sprintf("<%d>%s %s %s%s: %s", pri, now.Format(time.Stamp), hostname(inv, true), l.o.tag, brackets(pid), msg)
	}
	return fmt.Sprintf("<%d>%s %s%s: %s", pri, now.Format(time.Stamp), l.o.tag, brackets(pid), msg)
}

// dash returns s, or "-" when s is empty, for a field of RFC 5424.
func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// brackets returns "[pid]", or "" without a pid.
func brackets(pid string) string {
	if pid == "" {
		return ""
	}
	return "[" + pid + "]"
}

// timeQuality returns the element timeQuality of RFC 5424.
func timeQuality(inv *applet.Invocation) string {
	ts, ok := inv.Host.Clock.(applet.TimeSync)
	if !ok {
		return `[timeQuality tzKnown="1" isSynced="0"]`
	}
	synced, maxErr, known := ts.Synced()
	if !known || !synced {
		return `[timeQuality tzKnown="1" isSynced="0"]`
	}
	return fmt.Sprintf(`[timeQuality tzKnown="1" isSynced="1" syncAccuracy="%d"]`, maxErr)
}

// hostname returns the name of the host, up to its first dot when short is
// true.
func hostname(inv *applet.Invocation, short bool) string {
	if inv.Host.System == nil {
		return "-"
	}
	u, err := inv.Host.System.Uname()
	if err != nil || u.Nodename == "" {
		return "-"
	}
	if short {
		name, _, _ := strings.Cut(u.Nodename, ".")
		return name
	}
	return u.Nodename
}

// loginName returns the default tag: the name of the user who logged in,
// or the name of the effective user.
func loginName(inv *applet.Invocation) string {
	users := inv.Host.Users
	if users == nil {
		return ""
	}
	if ln, ok := users.(interface{ LoginName() (string, error) }); ok {
		if name, err := ln.LoginName(); err == nil && name != "" {
			return name
		}
	}
	ids, err := users.IDs()
	if err != nil {
		return ""
	}
	u, err := users.LookupUser("", ids.EUID, true)
	if err != nil {
		return ""
	}
	return u.Name
}

// validID reports whether s is an ID of structured data: a name that RFC
// 5424 holds, or a name with "@".
func validID(s string) bool {
	switch s {
	case "timeQuality", "origin", "meta":
		return true
	}
	return strings.Contains(s, "@") && !strings.HasPrefix(s, "@") && !strings.ContainsAny(s, " =]\"")
}

// validParam reports whether s is a parameter NAME="VALUE".
func validParam(s string) bool {
	name, val, ok := strings.Cut(s, "=")
	return ok && name != "" && !strings.ContainsAny(name, " ]\"") &&
		len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"'
}

// parseSize reads a size as strtosize of util-linux reads it: a number
// with an optional suffix K, M, G or T, alone, with "iB" for a power of
// 1024, or with "B" for a power of 1000.
func parseSize(s string) (int, bool) {
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	digits, suffix := s, ""
	if end >= 0 {
		digits, suffix = s[:end], s[end:]
	}
	n, err := strconv.ParseUint(digits, 10, 31)
	if err != nil {
		return 0, false
	}
	if suffix == "" {
		return int(n), true
	}
	p := strings.IndexByte("KMGT", suffix[0]&^0x20) + 1
	if p == 0 {
		return 0, false
	}
	base := uint64(1024)
	switch suffix[1:] {
	case "", "iB":
	case "B":
		base = 1000
	default:
		return 0, false
	}
	for ; p > 0; p-- {
		n *= base
		if n > 1<<31-1 {
			return 0, false
		}
	}
	return int(n), true
}

// prefix reads the priority at the start of the line line, for
// --prio-prefix. def is the priority of -p. A line without "<" keeps the
// priority of the line before it, last, when there is one. A line with a
// prefix that is not valid keeps its text and gets def.
func prefix(line string, def, last int) (int, string) {
	if !strings.HasPrefix(line, "<") {
		if last >= 0 {
			return last, line
		}
		return def, line
	}
	end := strings.IndexByte(line, '>')
	if end < 2 {
		return def, line
	}
	n, err := strconv.Atoi(line[1:end])
	if err != nil || n < 0 || n > 191 || strings.TrimLeft(line[1:end], "0123456789") != "" {
		return def, line
	}
	if n&^7 == 0 {
		n |= def &^ 7
	}
	return n, line[end+1:]
}
