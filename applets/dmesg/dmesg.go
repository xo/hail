// Package dmesg is the applet dmesg, which follows dmesg of util-linux (D47,
// D51). It writes the messages of the kernel from the part Kernel of the
// host, or from a file in the format of syslog(2), and clears the buffer or
// sets the level of the console. On a terminal with colors it colors the
// time, the name of the subsystem and the messages of the high levels, as
// util-linux does, unless NO_COLOR or a file of terminal-colors.d turns the
// colors off. With -H on a terminal, it writes through the pager of PAGER,
// or less, which it starts through the runner of the invocation.
//
// The part Kernel of macOS and of the BSD systems gives the messages in the
// same form. A message there can have no time, and then dmesg writes none. On
// FreeBSD and DragonFly BSD, the buffer also holds what programs log, which
// dmesg hides unless the flag -a asks for it.
package dmesg

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/termcolors"
	"github.com/xo/ox"
)

// Dmesg is the applet dmesg.
var Dmesg = &applet.Command{Name: "dmesg", Run: run}

// facilities holds the names of the facilities of syslog, by number.
var facilities = [...]string{
	"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news",
	"uucp", "cron", "authpriv", "ftp", "res0", "res1", "res2", "res3",
	"local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7",
}

// levels holds the names of the levels of syslog, by number.
var levels = [...]string{"emerg", "alert", "crit", "err", "warn", "notice", "info", "debug"}

// exclusive holds the groups of options of which dmesg takes one at most.
var exclusive = [...][]string{
	{"clear", "console-off", "console-on", "read-clear", "console-level", "raw"},
	{"human", "raw"},
	{"color", "raw"},
	{"syslog", "follow"},
	{"ctime", "raw"},
	{"show-delta", "raw"},
	{"raw", "notime"},
	{"raw", "decode"},
	{"reltime", "raw"},
}

// The formats of the time of a message. dmesg writes each format that the
// flags ask for, in the order of the flags.
const (
	// timeRaw is the time since the start of the system.
	timeRaw = iota
	// timeRawDelta is the time and the delta of -d.
	timeRawDelta
	// timeDelta is the delta alone, of --time-format=delta.
	timeDelta
	// timeCtime is the date of -T.
	timeCtime
	// timeCtimeDelta is the date and the delta, of -T with a delta.
	timeCtimeDelta
	// timeISO is the date of --time-format=iso.
	timeISO
	// timeRel is the date of the minute, or the delta within a minute,
	// of -e.
	timeRel
)

// options holds what the flags of dmesg ask for.
type options struct {
	file    string
	fileSet bool
	// formats holds the formats of the time, in the order of the flags,
	// each once. notime drops them, but for a delta.
	formats  []int
	notime   bool
	decode   bool
	raw      bool
	noescape bool
	prefix   bool
	// human is -H, which starts a pager on a terminal unless nopager is
	// true.
	human, nopager bool
	// color is the mode of --color, or termcolors.Default.
	color string
	// clear clears the buffer, and readClear clears it after the read.
	clear, readClear bool
	// console is the level for the console, or applet.ConsoleOff or
	// applet.ConsoleOn. consoleSet says that a flag asks for it.
	console    int
	consoleSet bool
	// levels and facilities hold a bit for each level and facility that
	// the filters let through. A filter is on when its set is true.
	levels, facilities       uint32
	levelsSet, facilitiesSet bool
	// all is -a, which only the systems of [hidesPrograms] have.
	all bool
}

// run runs dmesg.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	var seen []string
	// mark records the option long, and stops when an option seen before
	// may not go with it.
	mark := func(long string) error {
		for _, g := range exclusive {
			if !contains(g, long) {
				continue
			}
			for _, s := range seen {
				if s != long && contains(g, s) {
					inv.Errorf("options --%s and --%s cannot be combined", s, long)
					return &applet.Stop{Status: 1}
				}
			}
		}
		seen = append(seen, long)
		return nil
	}
	flag := func(long string, f func()) func(*ox.Context) error {
		return func(*ox.Context) error {
			if err := mark(long); err != nil {
				return err
			}
			f()
			return nil
		}
	}
	value := func(long string, f func(string) error) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if err := mark(long); err != nil {
				return err
			}
			return f(s)
		}
	}
	addFormat := func(f int) {
		if !slices.Contains(o.formats, f) {
			o.formats = append(o.formats, f)
		}
	}
	// A host that gives no name is one of a test, and stands for Linux.
	sysname := "Linux"
	if inv.Host.System != nil {
		if u, err := inv.Host.System.Uname(); err == nil && u.Sysname != "" {
			sysname = u.Sysname
		}
	}
	hides := hidesPrograms(sysname)
	flags := ox.Flags()
	if hides {
		flags = flags.Hook("all", "write the messages of the programs too", flag("all", func() { o.all = true }), ox.Short("a"))
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "write or control the ring buffer of the kernel",
		HelpShort:    "h",
		VersionShort: "V",
		Status:       1,
		Flags: flags.
			Hook("clear", "clear the ring buffer", flag("clear", func() { o.clear = true }), ox.Short("C")).
			Hook("read-clear", "write the messages, then clear the ring buffer", flag("read-clear", func() { o.readClear = true }), ox.Short("c")).
			Hook("console-off", "stop the messages to the console", flag("console-off", func() { o.console, o.consoleSet = applet.ConsoleOff, true }), ox.Short("D")).
			Hook("show-delta", "write the time since the message before", flag("show-delta", func() { addFormat(timeRawDelta) }), ox.Short("d")).
			Hook("console-on", "start the messages to the console", flag("console-on", func() { o.console, o.consoleSet = applet.ConsoleOn, true }), ox.Short("E")).
			Hook("reltime", "write the date of each minute, and the time since the message before within it", flag("reltime", func() { addFormat(timeRel) }), ox.Short("e")).
			Var("file", "read the messages from FILE, in the format of syslog(2)", ox.HookT, ox.Short("F"), ox.Spec("FILE"), ox.Default(value("file", func(s string) error {
				o.file, o.fileSet = s, true
				return nil
			}))).
			Var("facility", "write the messages of the facilities in LIST", ox.HookT, ox.Short("f"), ox.Spec("LIST"), ox.Default(value("facility", func(s string) error {
				if err := bits(inv, s, "facility", facilities[:], &o.facilities); err != nil {
					return err
				}
				o.facilitiesSet = true
				return nil
			}))).
			Hook("human", "write for people: as -e, with colors and a pager on a terminal", flag("human", func() {
				addFormat(timeRel)
				o.human, o.color = true, termcolors.Auto
			}), ox.Short("H")).
			Hook("kernel", "write the messages of the kernel", flag("kernel", func() {
				o.facilities, o.facilitiesSet = o.facilities|1, true
			}), ox.Short("k")).
			Var("color", "color the messages: auto, always or never", ox.HookT, ox.Short("L"), ox.Spec("WHEN"), ox.NoArg(true, "auto"), ox.OptionalValue("WHEN"), ox.Default(value("color", func(s string) error {
				switch s {
				case termcolors.Auto, termcolors.Always, termcolors.Never:
					o.color = s
					return nil
				}
				inv.Errorf("unsupported color mode: %s", s)
				return &applet.Stop{Status: 1}
			}))).
			Var("level", "write the messages of the levels in LIST", ox.HookT, ox.Short("l"), ox.Spec("LIST"), ox.Default(value("level", func(s string) error {
				if err := bits(inv, s, "level", levels[:], &o.levels); err != nil {
					return err
				}
				o.levelsSet = true
				return nil
			}))).
			Var("console-level", "set the level of the messages to the console", ox.HookT, ox.Short("n"), ox.Spec("LEVEL"), ox.Default(value("console-level", func(s string) error {
				n, ok := consoleLevel(s)
				if !ok {
					inv.Errorf("unknown level '%s'", s)
					return &applet.Stop{Status: 1}
				}
				o.console, o.consoleSet = n, true
				return nil
			}))).
			Hook("nopager", "do not start a pager", flag("nopager", func() { o.nopager = true }), ox.Short("P")).
			Hook("force-prefix", "write the prefix on each line of a message", flag("force-prefix", func() { o.prefix = true }), ox.Short("p")).
			Hook("raw", "write the messages as they are", flag("raw", func() { o.raw = true }), ox.Short("r")).
			Hook("syslog", "read the messages through syslog(2)", flag("syslog", func() {}), ox.Short("S")).
			Var("buffer-size", "read a buffer of SIZE bytes", ox.HookT, ox.Short("s"), ox.Spec("SIZE"), ox.Default(value("buffer-size", func(s string) error {
				return bufferSize(inv, s)
			}))).
			Hook("ctime", "write the time of each message as a date", flag("ctime", func() { addFormat(timeCtime) }), ox.Short("T")).
			Hook("notime", "write no time", flag("notime", func() { o.notime = true }), ox.Short("t")).
			Hook("userspace", "write the messages of the programs", flag("userspace", func() {
				o.facilities, o.facilitiesSet = o.facilities|^uint32(1), true
			}), ox.Short("u")).
			Hook("follow", "write the messages, as hail reads them once", flag("follow", func() {}), ox.Short("w")).
			Hook("follow-new", "write the messages, as hail reads them once", flag("follow-new", func() {}), ox.Short("W")).
			Hook("decode", "write the facility and the level of each message", flag("decode", func() { o.decode = true }), ox.Short("x")).
			Hook("noescape", "write the bytes that cannot be printed as they are", flag("noescape", func() { o.noescape = true })).
			Var("time-format", "write the time in FORMAT: ctime, iso, notime, delta or raw", ox.HookT, ox.Spec("FORMAT"), ox.Default(value("time-format", func(s string) error {
				switch s {
				case "ctime":
					addFormat(timeCtime)
				case "iso":
					addFormat(timeISO)
				case "notime":
					o.notime = true
				case "delta":
					addFormat(timeDelta)
				case "raw":
					addFormat(timeRaw)
				case "reltime":
					addFormat(timeRel)
				default:
					inv.Errorf("unknown time format: %s", s)
					return &applet.Stop{Status: 1}
				}
				return nil
			}))),
	})
	if !ok {
		return res
	}
	switch {
	case len(operands) > 0:
		return inv.Usage(1, "bad usage")
	case o.prefix:
		inv.Errorf("only kmsg supports multi-line messages")
		return applet.Exit(1)
	case o.raw && (o.levelsSet || o.facilitiesSet):
		inv.Errorf("--raw can be used together with --level or --facility only when reading messages from /dev/kmsg")
		return applet.Exit(1)
	}
	kernel := inv.Host.Kernel
	switch {
	case o.clear:
		if err := clearBuffer(kernel); err != nil {
			inv.Errorf("clear kernel buffer failed: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		return applet.Exit(0)
	case o.consoleSet:
		err := errors.ErrUnsupported
		if kernel != nil {
			err = kernel.Console(o.console)
		}
		if err != nil {
			inv.Errorf("klogctl failed: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		return applet.Exit(0)
	}
	buf, res, ok := read(inv, &o)
	if !ok {
		return res
	}
	if hides && !o.all && !o.facilitiesSet && !o.fileSet {
		buf = dropPrograms(buf)
	}
	colored := !o.raw && termcolors.Enabled(inv, "dmesg", o.color)
	w := io.Writer(inv.Stdout)
	pg := startPager(ctx, inv, &o)
	if pg != nil {
		w = pg
	}
	out := bufio.NewWriter(w)
	if o.raw {
		writeRaw(out, &o, buf)
	} else {
		p := printer{o: &o, out: out, formats: timeFormats(&o)}
		p.untimed = sysname != "Linux" && !o.fileSet
		if colored {
			p.colors = loadColors(inv)
		}
		for _, f := range p.formats {
			if f >= timeCtime {
				p.boot = boot(inv)
				break
			}
		}
		for _, r := range parse(buf) {
			if ctx.Err() != nil {
				break
			}
			p.write(r)
		}
	}
	err := out.Flush()
	if pg != nil {
		if gone := pg.wait(); gone && err != nil {
			// util-linux ends with status 1, and no message, when the
			// pager ends before it reads everything.
			return applet.Exit(1)
		}
	}
	if err != nil {
		return inv.WriteError(err)
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if o.readClear {
		if err := clearBuffer(kernel); err != nil {
			inv.Errorf("clear kernel buffer failed: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
	}
	return applet.Exit(0)
}

// hidesPrograms reports whether dmesg on the system sysname hides the
// messages that are not from the kernel, and has the flag -a to show them.
//
// The maintainer decided on 2026-12-25 that FreeBSD and DragonFly BSD do, as
// dmesg of FreeBSD does. Their buffer also holds what programs write to the
// console and to syslog. Linux and NetBSD write the whole buffer.
func hidesPrograms(sysname string) bool {
	return sysname == "FreeBSD" || sysname == "DragonFly"
}

// dropPrograms returns the lines of the buffer buf that are from the kernel:
// those with the facility 0, and those without a priority.
func dropPrograms(buf []byte) []byte {
	var kept []byte
	for line := range bytes.Lines(buf) {
		if r := parseLine(string(line)); r.pri < len(levels) {
			kept = append(kept, line...)
		}
	}
	return kept
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// clearBuffer clears the buffer of kernel.
func clearBuffer(kernel applet.KernelLog) error {
	if kernel == nil {
		return errors.ErrUnsupported
	}
	return kernel.Clear()
}

// read reads the messages from the file of -F, or from the kernel.
func read(inv *applet.Invocation, o *options) ([]byte, applet.Result, bool) {
	if !o.fileSet {
		err := errors.ErrUnsupported
		var buf []byte
		if inv.Host.Kernel != nil {
			buf, err = inv.Host.Kernel.Read()
		}
		if err != nil {
			inv.Errorf("read kernel buffer failed: %s", applet.ErrorText(err))
			return nil, applet.Exit(1), false
		}
		return buf, applet.Result{}, true
	}
	f, err := inv.Open(o.file)
	if err != nil {
		inv.Errorf("cannot open %s: %s", o.file, applet.ErrorText(err))
		return nil, applet.Exit(1), false
	}
	defer f.Close()
	buf, err := io.ReadAll(f)
	switch {
	case err != nil:
		inv.Errorf("cannot read %s: %s", o.file, applet.ErrorText(err))
		return nil, applet.Exit(1), false
	case len(buf) == 0:
		// dmesg maps the file, and an empty file cannot be mapped.
		inv.Errorf("cannot mmap: %s: Invalid argument", o.file)
		return nil, applet.Exit(1), false
	}
	return buf, applet.Result{}, true
}

// bits reads the list s of names or numbers in names, and sets their bits
// in set. A name with a plus before it also takes the names after it, and a
// name with a plus after it the names before it. An empty name fails
// without a message.
func bits(inv *applet.Invocation, s, what string, names []string, set *uint32) error {
	for _, item := range strings.Split(s, ",") {
		if item == "" {
			return &applet.Stop{Status: 1}
		}
		name := item
		before, after := false, false
		switch {
		case strings.HasPrefix(name, "+"):
			name, after = name[1:], true
		case strings.HasSuffix(name, "+"):
			name, before = name[:len(name)-1], true
		}
		n := lookup(name, names)
		if n < 0 {
			inv.Errorf("unknown %s '%s'", what, item)
			return &applet.Stop{Status: 1}
		}
		lo, hi := n, n
		if before {
			lo = 0
		}
		if after {
			hi = len(names) - 1
		}
		for i := lo; i <= hi; i++ {
			*set |= 1 << i
		}
	}
	return nil
}

// lookup returns the place of name in names, or the number that name
// writes when it is below len(names). It returns -1 for anything else.
func lookup(name string, names []string) int {
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		n, err := strconv.Atoi(name)
		if err != nil || n >= len(names) {
			return -1
		}
		return n
	}
	for i, v := range names {
		if v == name {
			return i
		}
	}
	return -1
}

// consoleLevel reads the level of -n: a number from 1 to 8, or the name of
// a level, which is one more than its number.
func consoleLevel(s string) (int, bool) {
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= 1 && n <= len(levels)
	}
	n := lookup(s, levels[:])
	return n + 1, n >= 0
}

// bufferSize checks the size of -s, which dmesg only reads.
func bufferSize(inv *applet.Invocation, s string) error {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if rest, neg := strings.CutPrefix(t, "-"); neg && rest != "" && strings.Trim(rest, "0123456789") == "" {
		inv.Errorf("invalid buffer size argument: '%s': Numerical result out of range", s)
		return &applet.Stop{Status: 1}
	}
	if _, err := strconv.ParseUint(strings.TrimPrefix(t, "+"), 10, 32); err != nil {
		if errors.Is(err, strconv.ErrRange) {
			inv.Errorf("invalid buffer size argument: '%s': Numerical result out of range", s)
		} else {
			inv.Errorf("invalid buffer size argument: '%s'", s)
		}
		return &applet.Stop{Status: 1}
	}
	return nil
}

// boot returns the time at which the system started, as the part Kernel
// gives it, or the time now less the first field of /proc/uptime. It returns
// the time now when it cannot read that file.
func boot(inv *applet.Invocation) time.Time {
	now := inv.Now().In(inv.Zone())
	if b, ok := inv.Host.Kernel.(applet.BootTimer); ok {
		if t, err := b.BootTime(); err == nil {
			return t.In(now.Location())
		}
	}
	if inv.Host.Procs == nil {
		return now
	}
	buf, err := inv.Host.Procs.ReadFile(0, "uptime")
	if err != nil {
		return now
	}
	f := strings.Fields(string(buf))
	if len(f) == 0 {
		return now
	}
	up, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return now
	}
	return now.Add(-time.Duration(up * float64(time.Second)))
}

// record is one message of the buffer.
type record struct {
	// pri is the facility times 8 and the level, or -1 when the message
	// has none.
	pri int
	// sec and usec are the time of the message since the start of the
	// system, as the buffer writes them.
	sec, usec int64
	// timed is true when the buffer writes a time for the message.
	timed bool
	// text is the text of the message. A line of the buffer that does
	// not start with < goes on the message before it, after a newline.
	text string
}

// parse splits the buffer buf into its messages.
func parse(buf []byte) []record {
	s := strings.TrimSuffix(string(buf), "\n")
	var recs []record
	for i, line := range strings.Split(s, "\n") {
		if i > 0 && !strings.HasPrefix(line, "<") {
			recs[len(recs)-1].text += "\n" + line
			continue
		}
		recs = append(recs, parseLine(line))
	}
	return recs
}

// parseLine reads the priority and the time at the start of line.
func parseLine(line string) record {
	r := record{pri: -1}
	if rest, ok := strings.CutPrefix(line, "<"); ok {
		if end := strings.IndexByte(rest, '>'); end > 0 && digits(rest[:end]) {
			if n, err := strconv.Atoi(rest[:end]); err == nil {
				r.pri, line = n, rest[end+1:]
			}
		}
	}
	if rest, ok := strings.CutPrefix(line, "["); ok {
		if end := strings.IndexByte(rest, ']'); end > 0 {
			sec, usec, _ := strings.Cut(strings.TrimLeft(rest[:end], " "), ".")
			if digits(sec) && (usec == "" || digits(usec)) {
				r.sec, _ = strconv.ParseInt(sec, 10, 64)
				r.usec, _ = strconv.ParseInt(usec, 10, 64)
				r.timed = true
				line = strings.TrimPrefix(rest[end+1:], " ")
			}
		}
	}
	r.text = line
	return r
}

// digits reports whether s holds only decimal digits, and at least one.
func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// printer writes the messages.
type printer struct {
	o   *options
	out *bufio.Writer
	// boot is the time at which the system started, for the dates of
	// the messages.
	boot time.Time
	// last is the time of the message before, in microseconds, for the
	// delta. Zero means that there is none.
	last int64
	// formats holds the formats of the time, from [timeFormats].
	formats []int
	// minute is the minute of the last message that -e wrote, and
	// minuteSet is true after the first.
	minute    time.Time
	minuteSet bool
	// untimed is true when a message without a time prints none. On Linux
	// such a message prints the time 0.
	untimed bool
	// colors holds the colors, or nil without colors.
	colors *colors
}

// colors gives the escape sequences of the parts of a message.
type colors struct {
	scheme *termcolors.Colors
}

// colorReset ends a color.
const colorReset = "\x1b[0m"

// The names of the colors of dmesg in a scheme of terminal-colors.d.
const (
	colorSubsys    = "subsys"
	colorTime      = "time"
	colorTimeBreak = "timebreak"
	colorSegfault  = "segfault"
)

// levelColors holds the names of the colors of the levels, by number. A
// level without a color has "".
var levelColors = [8]string{1: "alert", 2: "crit", 3: "err", 4: "warn"}

// defaultColors holds the colors of dmesg without a scheme, by name.
var defaultColors = map[string]string{
	colorSubsys:    "\x1b[33m",
	colorTime:      "\x1b[32m",
	colorTimeBreak: "\x1b[32m\x1b[1m",
	colorSegfault:  "\x1b[2m\x1b[31m",
	"alert":        "\x1b[7m\x1b[31m",
	"crit":         "\x1b[1m\x1b[31m",
	"err":          "\x1b[31m",
	"warn":         "\x1b[1m",
}

// loadColors returns the colors of dmesg, from the scheme of
// terminal-colors.d where it gives one.
func loadColors(inv *applet.Invocation) *colors {
	return &colors{scheme: termcolors.Load(inv, "dmesg")}
}

// get returns the escape sequence of the color name. dmesg looks up a
// color each time it uses it, because the first lookup can differ.
func (c *colors) get(name string) string {
	return c.scheme.Get(name, defaultColors[name])
}

// paint writes s in the color color, or as it is without a color.
func (p *printer) paint(s, color string) {
	if color == "" {
		p.out.WriteString(s)
		return
	}
	p.out.WriteString(color)
	p.out.WriteString(s)
	p.out.WriteString(colorReset)
}

// write writes the message r, when the filters let it through.
func (p *printer) write(r record) {
	o := p.o
	fac, level := r.pri>>3, r.pri&7
	pass := (!o.levelsSet || r.pri >= 0 && o.levels&(1<<level) != 0) &&
		(!o.facilitiesSet || r.pri >= 0 && fac < len(facilities) && o.facilities&(1<<fac) != 0)
	// An empty message is an empty line, and does not count for the
	// delta of the next message.
	if r.text == "" {
		if pass {
			p.out.WriteString("\n")
		}
		return
	}
	// A message that the filters drop still counts for the delta.
	at := r.sec*1_000_000 + r.usec
	var delta int64
	if p.last != 0 {
		delta = at - p.last
	}
	p.last = at
	if !pass {
		return
	}
	var head string
	if o.decode && r.pri >= 0 && fac < len(facilities) {
		head = fmt.Sprintf("%-6s:%-6s: ", facilities[fac], levels[level])
	}
	// tm holds the times of the message. The next lines of the message
	// line up with the last of them alone.
	var tm, piece string
	timeBreak := false
	formats := p.formats
	if p.untimed && !r.timed {
		formats = nil
	}
	for _, f := range formats {
		var brk bool
		piece, brk = p.timeText(f, r, delta)
		timeBreak = timeBreak || brk
		tm += piece
	}
	indent := len(head) + len(piece)
	timeColor := colorTime
	if timeBreak {
		timeColor = colorTimeBreak
	}
	p.out.WriteString(head)
	c := p.colors
	if c == nil {
		p.out.WriteString(tm)
		p.text(r.text, indent)
		p.out.WriteString("\n")
		return
	}
	if tm != "" {
		p.paint(tm, c.get(timeColor))
	}
	text := r.text
	if n := subsysEnd(text); n > 0 {
		p.out.WriteString(c.get(colorSubsys))
		p.text(text[:n], indent)
		p.out.WriteString(colorReset)
		text = text[n:]
	}
	color := ""
	if r.pri >= 0 && levelColors[level] != "" {
		color = c.get(levelColors[level])
	} else if strings.Contains(text, "segfault at") {
		color = c.get(colorSegfault)
	}
	if color != "" {
		p.out.WriteString(color)
	}
	p.text(text, indent)
	if color != "" {
		p.out.WriteString(colorReset)
	}
	p.out.WriteString("\n")
}

// timeFormats returns the formats of the time that the options o ask for.
// A delta goes into the brackets of a date of -T, at the place of the
// first of the two. -t drops every format, but writes a delta alone when
// one was asked for. Without a format, dmesg writes the time since the
// start of the system.
func timeFormats(o *options) []int {
	isDelta := func(f int) bool { return f == timeRawDelta || f == timeDelta }
	if o.notime {
		if slices.ContainsFunc(o.formats, isDelta) {
			return []int{timeDelta}
		}
		return nil
	}
	formats := slices.Clone(o.formats)
	if c, d := slices.Index(formats, timeCtime), slices.IndexFunc(formats, isDelta); c >= 0 && d >= 0 {
		formats[min(c, d)] = timeCtimeDelta
		formats = slices.Delete(formats, max(c, d), max(c, d)+1)
	}
	if len(formats) == 0 {
		formats = []int{timeRaw}
	}
	return formats
}

// timeText returns the time of the message r in the format f, with the
// blank after it. delta is the time since the message before, in
// microseconds. brk is true when -e writes the date of a new minute.
func (p *printer) timeText(f int, r record, delta int64) (text string, brk bool) {
	stamp := fmt.Sprintf("%5d.%06d", r.sec, r.usec)
	switch f {
	case timeRawDelta:
		return "[" + stamp + " <" + deltaText(delta) + ">] ", false
	case timeDelta:
		return "[<" + deltaText(delta) + ">] ", false
	case timeCtime:
		return "[" + p.date(r).Format("Mon Jan _2 15:04:05 2006") + "] ", false
	case timeCtimeDelta:
		return "[" + p.date(r).Format("Mon Jan _2 15:04:05 2006") + " <" + deltaText(delta) + ">] ", false
	case timeISO:
		return p.date(r).Format("2006-01-02T15:04:05,000000-07:00") + " ", false
	case timeRel:
		return p.relText(r, delta)
	}
	return "[" + stamp + "] ", false
}

// relText returns the time of -e of the message r: the date of its minute
// when the message before that dmesg wrote had another minute, and else
// the delta, with a sign. util-linux writes a negative delta with two
// blanks before the sign.
func (p *printer) relText(r record, delta int64) (string, bool) {
	d := p.date(r)
	minute := time.Date(d.Year(), d.Month(), d.Day(), d.Hour(), d.Minute(), 0, 0, d.Location())
	if !p.minuteSet || !minute.Equal(p.minute) {
		p.minute, p.minuteSet = minute, true
		return "[" + d.Format("Jan_2 15:04") + "] ", true
	}
	if delta < 0 {
		delta = -delta
		return fmt.Sprintf("[  -%d.%06d] ", delta/1_000_000, delta%1_000_000), false
	}
	return fmt.Sprintf("[%+4d.%06d] ", delta/1_000_000, delta%1_000_000), false
}

// text writes the text s of a message, with indent spaces before each
// line after the first.
func (p *printer) text(s string, indent int) {
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			p.out.WriteString("\n" + strings.Repeat(" ", indent))
		}
		p.out.WriteString(escape(line, p.o.noescape))
	}
}

// subsysEnd returns the length of the name of the subsystem at the start
// of the text s of a message, with the colon and the blank after it, or
// 0 when s has none. The name ends at the first colon that a space or a
// tab follows, when more text comes after that blank.
func subsysEnd(s string) int {
	for i := 0; i+2 < len(s); i++ {
		if s[i] == ':' && (s[i+1] == ' ' || s[i+1] == '\t') {
			return i + 2
		}
	}
	return 0
}

// date returns the date of the message r.
func (p *printer) date(r record) time.Time {
	return p.boot.Add(time.Duration(r.sec)*time.Second + time.Duration(r.usec)*time.Microsecond)
}

// deltaText writes d microseconds as seconds with six decimals, in a
// column of 12.
func deltaText(d int64) string {
	sign := ""
	if d < 0 {
		sign, d = "-", -d
	}
	return fmt.Sprintf("%12s", fmt.Sprintf("%s%d.%06d", sign, d/1_000_000, d%1_000_000))
}

// writeRaw writes the buffer buf as it is, with the bytes that cannot be
// printed escaped.
func writeRaw(out *bufio.Writer, o *options, buf []byte) {
	s := strings.TrimSuffix(string(buf), "\n")
	for _, line := range strings.Split(s, "\n") {
		out.WriteString(escape(line, o.noescape))
		out.WriteString("\n")
	}
}

// escape writes each byte of s that cannot be printed as \xHH, unless raw
// is true. A tab and a printable character in UTF-8 stay as they are.
func escape(s string, raw bool) string {
	if raw {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == '\t' || (r != utf8.RuneError || n > 1) && unicode.IsPrint(r) {
			b.WriteString(s[i : i+n])
		} else {
			for _, c := range []byte(s[i : i+n]) {
				fmt.Fprintf(&b, "\\x%02x", c)
			}
		}
		i += n
	}
	return b.String()
}
