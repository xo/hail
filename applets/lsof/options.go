package lsof

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sockets"
	"github.com/xo/hail/regex"
)

// options is what the command line asks for.
type options struct {
	and, avoid, human, noUsers, noHosts, noPorts bool
	unix, nfs, noTasks, tasks, tasksOnly         bool
	quietSearch, verbose, terse, noInet          bool
	warn                                         bool
	// size and offset ask for only one of the two, and digits is the most
	// digits of an offset in base 10, or 0 for no limit.
	size, offset bool
	digits       int
	ppid, pgid   bool
	links        bool
	// maxLinks selects the files with fewer links, when limitLinks is true.
	limitLinks bool
	maxLinks   uint64
	// flagNames and flagBits show the flags of an open file.
	flagNames, flagBits bool
	// plainFlags says that JSON shows the flags as names without +fg.
	plainFlags bool
	// tcpState and queues are what -T asks for.
	tcpState, queues bool
	// width is the most characters of a command, or 0 for all.
	width int

	pids, pgids, uids idSet
	commands          []*command
	inet              []*inetSpec
	// descriptors holds the set of -d. excludeFD says that it excludes.
	descriptors []fdRange
	excludeFD   bool
	states      []*stateSpec

	// names holds the operands, with what +f or -f says about them: 1 for
	// file systems, -1 for files, and 0 for either.
	names    []string
	nameKind int
	// folders holds the items that +d and +D found.
	folders []*item
	// crossLinks and crossMounts are what -x said last.
	crossLinks, crossMounts bool

	// fields holds the letters of -F, and nul ends each field with a NUL.
	fields          string
	nul             bool
	json, jsonLines bool

	repeat    bool
	untilNone bool
	delay     time.Duration
	cycles    int
	marker    string
	hasMarker bool
}

// selects reports whether an option selects files.
func (o *options) selects() bool {
	return o.pids.selects() || o.pgids.selects() || o.uids.selects() || slices.ContainsFunc(o.commands, func(c *command) bool { return !c.not }) ||
		len(o.inet) > 0 || o.descriptors != nil || o.unix || o.nfs || o.tasksOnly || o.limitLinks || len(o.names)+len(o.folders) > 0
}

// id is a number that an option names.
type id struct {
	n    int
	name string
	not  bool
	// found says that a process has the number.
	found bool
}

// idSet is a set of numbers of processes, groups or users.
type idSet struct{ list []*id }

// selects reports whether the set names a number that is not negated.
func (s *idSet) selects() bool {
	return slices.ContainsFunc(s.list, func(i *id) bool { return !i.not })
}

// excludes reports whether the set negates n.
func (s *idSet) excludes(n int) bool {
	return slices.ContainsFunc(s.list, func(i *id) bool { return i.not && i.n == n })
}

// match reports whether the set names n, and marks it as found.
func (s *idSet) match(n int) bool {
	ok := false
	for _, i := range s.list {
		if !i.not && i.n == n {
			i.found, ok = true, true
		}
	}
	return ok
}

// add adds n, and reports false when the set has it with the other sign.
func (s *idSet) add(n int, name string, not bool) bool {
	for _, i := range s.list {
		if i.n == n {
			return i.not == not
		}
	}
	s.list = append(s.list, &id{n: n, name: name, not: not})
	return true
}

// command is a value of -c.
type command struct {
	text  string
	not   bool
	re    *regex.Regexp
	found bool
}

// fdRange is a range of descriptors, or a name such as "cwd".
type fdRange struct {
	name      string
	low, high int
}

// stateSpec is a state of TCP that -s names.
type stateSpec struct {
	state      uint8
	name       string
	not, found bool
}

// inetSpec is a value of -i.
type inetSpec struct {
	text string
	// family is 4, 6 or 0, and proto the name of a protocol or "".
	family int
	proto  string
	addrs  []netip.Addr
	ports  [][2]int
	found  bool
}

// empty reports whether the value has no address and no port.
func (s *inetSpec) empty() bool {
	return s.addrs == nil && s.ports == nil
}

// errUsage is the error of a command line that is not right, after the
// messages.
var errUsage = errors.New("usage")

// errStop is the error of a command line after messages that need no usage.
var errStop = errors.New("stop")

// errHelp and errVersion ask for the help and the version.
var (
	errHelp    = errors.New("help")
	errVersion = errors.New("version")
	errFields  = errors.New("fields")
)

// parser reads the command line.
type parser struct {
	ctx   context.Context
	inv   *applet.Invocation
	names *sockets.Names
	o     *options
	args  []string
	// bad says that a message was written, and stop that it needs no usage.
	bad, stop     bool
	help, version bool
	cross         bool
	folderSeen    bool
	hasFields     bool
	fieldHelp     bool
}

// required are the options that need a value.
const required = "ceDkmApu"

// optional are the options that can have a value.
const optional = "dfFgiKLorsSTx"

// fail writes a message about the command line.
func (p *parser) fail(format string, args ...any) {
	p.bad = true
	p.inv.Errorf("%s", escape(fmt.Sprintf(format, args...), p.inv.UTF8(), false))
}

// parse reads the arguments.
func parse(ctx context.Context, inv *applet.Invocation, names *sockets.Names) (*options, error) {
	o := &options{warn: true, tcpState: true, digits: 8, width: 9}
	p := &parser{ctx: ctx, inv: inv, names: names, o: o, args: inv.Args[1:]}
	p.words()
	if p.cross && !p.folderSeen {
		p.fail("-x must accompany +d or +D")
	}
	if o.size && (o.offset || strings.Contains(o.fields, "o")) {
		p.fail("-o and -s are mutually exclusive")
	}
	if (p.hasFields || o.json || o.jsonLines) && o.terse {
		p.fail("-F and -t are mutually exclusive")
	}
	if o.json && o.jsonLines {
		p.fail("-J and -j are mutually exclusive")
	}
	if (o.json || o.jsonLines) && o.terse {
		p.fail("-J/-j and -t are mutually exclusive")
	}
	if o.and && !o.selects() && !p.bad {
		p.fail("no select options to AND via -a")
	}
	if p.hasFields || o.json || o.jsonLines {
		p.setFields()
	}
	if o.terse {
		o.warn = false
	}
	switch {
	case p.bad && (!p.stop || p.help):
		return nil, errUsage
	case p.bad:
		return nil, errStop
	case p.help:
		return nil, errHelp
	case p.version:
		return nil, errVersion
	case p.fieldHelp:
		return nil, errFields
	}
	return o, nil
}

// words reads each word. The first word that is not an option starts the
// names.
func (p *parser) words() {
	for len(p.args) > 0 {
		word := p.args[0]
		if word == "--" {
			p.o.names = append(p.o.names, p.args[1:]...)
			return
		}
		if len(word) < 2 || word[0] != '-' && word[0] != '+' {
			p.o.names = append(p.o.names, p.args...)
			return
		}
		p.args = p.args[1:]
		plus := word[0] == '+'
		for rest := word[1:]; rest != ""; {
			c := rest[0]
			rest = rest[1:]
			switch {
			case strings.IndexByte(required, c) >= 0:
				ok := true
				if rest == "" {
					if rest, ok = p.next(true); !ok {
						p.missing(c, plus)
						return
					}
				}
				p.value(c, plus, rest)
				rest = ""
			case strings.IndexByte(optional, c) >= 0:
				separate := rest == ""
				if separate {
					// A value such as -5 is a range without its start.
					rest, _ = p.next(c == 'd' && len(p.args) > 0 && len(p.args[0]) > 1 && p.args[0][0] == '-' && p.args[0][1] >= '0' && p.args[0][1] <= '9')
				}
				left := p.option(c, plus, rest)
				if separate && left != "" {
					// The word was not a value.
					p.args = append([]string{left}, p.args...)
					left = ""
				}
				rest = left
			default:
				p.flag(c, plus)
			}
		}
	}
}

// next takes the next word as a value. A value that is optional does not
// start with a sign.
func (p *parser) next(need bool) (string, bool) {
	if len(p.args) == 0 || !need && strings.HasPrefix(p.args[0], "-") || !need && strings.HasPrefix(p.args[0], "+") {
		return "", false
	}
	s := p.args[0]
	p.args = p.args[1:]
	return s, true
}

// missing writes the message for the option c without its value.
func (p *parser) missing(c byte, plus bool) {
	switch {
	case c == 'c' && plus:
		p.fail("+c not followed by width number")
	case c == 'c':
		p.fail("missing -c option value")
	case c == 'p':
		p.fail("no process ID specified")
	case c == 'u':
		p.fail("no UIDs specified")
	default:
		p.fail("missing -%c option value", c)
	}
}

// flag sets an option without a value.
func (p *parser) flag(c byte, plus bool) {
	o := p.o
	switch c {
	case 'a':
		o.and = true
	case 'b':
		o.avoid = true
	case 'E':
		p.out(c, plus, "the ends of pipes and sockets")
	case 'h', '?':
		p.help = true
	case 'H':
		o.human = true
	case 'j':
		o.jsonLines = true
	case 'J':
		o.json = true
	case 'l':
		o.noUsers = true
	case 'M':
		if plus {
			p.out(c, plus, "the names of a port mapper")
		}
	case 'n':
		o.noHosts = !plus
	case 'N':
		o.nfs = true
	case 'O':
		// The applet starts no process to avoid a block.
	case 'P':
		o.noPorts = !plus
	case 'Q':
		o.quietSearch = true
	case 'R':
		o.ppid = true
	case 't':
		o.terse = true
	case 'U':
		o.unix = true
	case 'v':
		p.version = true
	case 'V':
		o.verbose = true
	case 'w':
		o.warn = plus
	case 'X':
		o.noInet = true
	default:
		p.fail("illegal option character: %c", c)
	}
}

// out writes the message for an option of lsof that hail does not have.
func (p *parser) out(c byte, plus bool, what string) {
	p.fail("hail does not have the option %c%c, for %s", sign(plus), c, what)
}

// sign returns the first character of an option.
func sign(plus bool) byte {
	if plus {
		return '+'
	}
	return '-'
}

// commLen is the length of the longest name that Linux keeps of a command.
const commLen = 15

// value sets an option with a value.
func (p *parser) value(c byte, plus bool, v string) {
	o := p.o
	switch c {
	case 'c':
		if plus {
			n, err := strconv.ParseUint(v, 10, 31)
			switch {
			case err != nil:
				p.fail("+c not followed by width number")
			case n > commLen && runtime.GOOS == "linux":
				p.fail("+c %d > what system provides (%d)", n, commLen)
			case n == 0:
				o.width = 0
			default:
				o.width = max(int(n), len("COMMAND"))
			}
			return
		}
		p.command(v)
	case 'D':
		if plus {
			p.folder(v, true)
			return
		}
		p.fail("unsupported option: -D")
	case 'e':
		p.out(c, plus, "file systems to leave alone")
	case 'm':
		if plus {
			p.out(c, plus, "a list of the devices of mounts")
			return
		}
		p.fail("-m not supported")
	case 'A', 'k':
		p.fail("illegal option character: %c", c)
	case 'p':
		p.ids(&o.pids, v, "process ID", "PID")
	case 'u':
		p.users(v)
	}
}

// option sets an option whose value is optional. It returns the part of v that
// is not its value.
func (p *parser) option(c byte, plus bool, v string) (rest string) {
	o := p.o
	digits := func() (n int, ok bool) {
		i := 0
		for i < len(v) && v[i] >= '0' && v[i] <= '9' {
			i++
		}
		m, err := strconv.ParseInt(v[:i], 10, 32)
		if i == 0 {
			return 0, false
		}
		if err != nil {
			m = math.MaxInt32
		}
		v = v[i:]
		return int(m), true
	}
	switch c {
	case 'd':
		if plus {
			p.folder(v, false)
		} else {
			p.descriptors(v)
		}
	case 'f':
		if v == "" {
			o.nameKind = -1
			if plus {
				o.nameKind = 1
			}
			return ""
		}
		for i := range len(v) {
			switch v[i] {
			case 'g':
				o.flagNames = plus
			case 'G':
				o.flagBits = plus
			default:
				p.fail("unknown file struct option: %c", v[i])
			}
		}
	case 'F':
		p.hasFields = true
		p.fieldList(v)
	case 'g':
		o.pgid = true
		if v != "" {
			p.ids(&o.pgids, v, "process group ID", "PGID")
		}
	case 'i':
		p.inet(v)
	case 'K':
		switch v {
		case "":
			o.tasks, o.tasksOnly = true, true
		case "i":
			o.noTasks = true
		default:
			p.fail("-K not followed by i (but by %s)", v)
		}
	case 'L':
		n, ok := digits()
		if ok && !plus {
			p.fail("no number may follow -L")
			return v
		}
		o.links, o.limitLinks, o.maxLinks = plus, plus && (ok || o.limitLinks), uint64(n)
		return v
	case 'o':
		if n, ok := digits(); ok {
			o.digits = n
		} else {
			o.offset = true
		}
		return v
	case 'r':
		o.repeat, o.untilNone, o.delay = true, plus, 15*time.Second
		if n, ok := digits(); ok {
			o.delay = time.Duration(n) * time.Second
		}
		if strings.HasPrefix(v, "c") {
			v = v[1:]
			n, ok := digits()
			if !ok || n == 0 {
				p.fail("c not followed by a count in: %cr", sign(plus))
				return ""
			}
			o.cycles = n
		}
		if strings.HasPrefix(v, "m") {
			o.marker, o.hasMarker = v[1:], true
			return ""
		}
		return v
	case 's':
		if v == "" {
			o.size = true
			return ""
		}
		p.states(v)
	case 'S':
		if n, ok := digits(); ok && n < 2 {
			p.inv.Errorf("WARNING: -S time (%d) changed to 2", n)
		}
		return v
	case 'T':
		o.tcpState, o.queues = false, false
		for i := range len(v) {
			switch v[i] {
			case 'f':
				// The kernel gives no flags of a socket under /proc.
			case 'q':
				o.queues = true
			case 's':
				o.tcpState = true
			default:
				p.fail("unsupported TCP/TPI info selection: %c", v[i])
			}
		}
	case 'x':
		p.cross = true
		if v == "" {
			o.crossLinks, o.crossMounts = true, true
		}
		for i := range len(v) {
			switch v[i] {
			case 'f':
				o.crossMounts = true
			case 'l':
				o.crossLinks = true
			default:
				p.fail("unknown cross-over option: %c", v[i])
			}
		}
	}
	return ""
}

// ids reads the list v of numbers into set.
func (p *parser) ids(set *idSet, v, name, short string) {
	for _, s := range strings.Split(v, ",") {
		if s == "" {
			continue
		}
		num, not := strings.CutPrefix(s, "^")
		n, err := strconv.ParseUint(num, 10, 31)
		if err != nil {
			p.fail("illegal %s: %s", name, v)
			return
		}
		if !set.add(int(n), "", not) {
			p.fail("%s %d has been included and excluded.", short, n)
		}
	}
}

// users reads the list v of names and numbers of users.
func (p *parser) users(v string) {
	for _, s := range strings.Split(v, ",") {
		if s == "" {
			continue
		}
		name, not := strings.CutPrefix(s, "^")
		n, err := strconv.ParseUint(name, 10, 32)
		uid, login := int(n), ""
		if err != nil {
			var u applet.User
			err := errors.ErrUnsupported
			if p.inv.Host.Users != nil {
				u, err = p.inv.Host.Users.LookupUser(name, 0, false)
			}
			if err != nil {
				p.fail("can't get UID for %s", name)
				continue
			}
			uid, login = u.UID, name
		}
		if !p.o.uids.add(uid, login, not) {
			p.fail("UID %d has been included and excluded.", uid)
			p.stop = true
		}
	}
}

// command reads a value of -c.
func (p *parser) command(v string) {
	if v == "" {
		p.fail("missing -c option value")
		return
	}
	c := &command{text: v}
	if v[0] == '/' {
		i := strings.LastIndexByte(v, '/')
		if i == 0 {
			p.fail("regexp doesn't end with '/': %s", v)
			return
		}
		flags := regex.Extended
		for _, m := range v[i+1:] {
			switch m {
			case 'b':
				flags &^= regex.Extended
			case 'i':
				flags |= regex.ICase
			case 'x':
				flags |= regex.Extended
			default:
				p.fail("invalid regexp modifier: %c", m)
				return
			}
		}
		if p.inv.UTF8() {
			flags |= regex.UTF8
		}
		var err error
		c.text = v[1:i]
		if c.re, err = regex.Compile(c.text, flags); err != nil {
			p.fail("regexp error: %s: %v", v, err)
			return
		}
	} else {
		c.text, c.not = strings.CutPrefix(v, "^")
		if c.text == "" {
			p.fail("missing -c option value")
			return
		}
	}
	for _, d := range p.o.commands {
		if d.text == c.text && d.re == nil && c.re == nil {
			if d.not != c.not {
				p.fail("-c^%s and -c%s conflict.", c.text, c.text)
			}
			return
		}
	}
	p.o.commands = append(p.o.commands, c)
}

// fdNames are the descriptors that are not numbers.
// Those after NOFD are of other systems, and select nothing here.
var fdNames = []string{"cwd", "rtd", "txt", "mem", "DEL", "NOFD", "ctty", "err", "ltx", "m86", "mmap", "pd", "tr", "v86"}

// descriptors reads the list v of -d.
func (p *parser) descriptors(v string) {
	o := p.o
	n := 0
	for _, s := range strings.Split(v, ",") {
		if s == "" {
			continue
		}
		n++
		text, not := strings.CutPrefix(s, "^")
		if o.descriptors != nil && not != o.excludeFD {
			if not {
				p.fail("exclude in an include -d list: %s", s)
			} else {
				p.fail("include in an exclude -d list: %s", s)
			}
			continue
		}
		r := fdRange{name: text}
		low, high, isRange := strings.Cut(text, "-")
		a, err1 := strconv.ParseUint(low, 10, 31)
		b, err2 := a, error(nil)
		if isRange {
			b, err2 = strconv.ParseUint(high, 10, 31)
		}
		switch {
		case text == "fd":
			r = fdRange{high: math.MaxInt}
		case slices.Contains(fdNames, text):
		case isRange && low == "":
			p.fail("illegal FD range for -d: %s", text)
			continue
		case isRange && err1 == nil && high == "":
			p.fail("-d FD range's low >= its high: %s", text)
			continue
		case isRange && (err1 != nil || err2 != nil):
			p.fail("non-digit in -d FD range: %s", text)
			continue
		case err1 != nil:
			p.fail("invalid fd type given in -d option")
			p.stop = true
			continue
		case isRange && a >= b:
			p.fail("-d FD range's low >= its high: %s", s)
			continue
		default:
			r = fdRange{low: int(a), high: int(b)}
		}
		o.descriptors, o.excludeFD = append(o.descriptors, r), not
	}
	if n == 0 {
		p.fail("no file descriptor specified")
	}
}

// inetProtocols are the protocols of -i, and of the files of the kernel.
var inetProtocols = []string{"TCP", "UDP", "UDPLITE"}

// inet reads a value of -i.
func (p *parser) inet(v string) {
	s := &inetSpec{text: v}
	bad := func(format string, args ...any) {
		p.fail(format+" in: -i %s", append(args, v)...)
	}
	rest := v
	if rest != "" && (rest[0] == '4' || rest[0] == '6') {
		s.family, rest = int(rest[0]-'0'), rest[1:]
	}
	i := strings.IndexAny(rest, "@:")
	if i < 0 {
		i = len(rest)
	}
	if proto := rest[:i]; proto != "" {
		s.proto = strings.ToUpper(proto)
		if !slices.Contains(inetProtocols, s.proto) {
			bad("unknown protocol name (%s)", proto)
			return
		}
	}
	rest = rest[i:]
	if strings.HasPrefix(rest, "@") {
		rest = rest[1:]
		host := rest
		if strings.HasPrefix(rest, "[") {
			end := strings.IndexByte(rest, ']')
			a, err := netip.ParseAddr(rest[1:max(end, 1)])
			if err != nil || !a.Is6() {
				bad("unacceptable Internet address")
				return
			}
			if s.family == 4 {
				p.fail("IPv6 addresses are prohibited: -i %s", v)
				return
			}
			switch {
			case s.family == 6 && a.Is4In6():
				p.fail("IPv4 addresses are prohibited: -i %s", v)
				return
			case a.IsUnspecified():
				bad("unacceptable Internet address")
				return
			}
			s.addrs, rest = []netip.Addr{a.Unmap()}, rest[end+1:]
		} else {
			host, rest = cutPort(host)
			if host == "" {
				bad("unacceptable Internet address")
				return
			}
			if !p.host(s, host, bad) {
				return
			}
		}
	}
	if rest != "" {
		if rest == ":" || rest[0] != ':' {
			bad("unacceptable port specification")
			return
		}
		if !p.ports(s, rest[1:], bad) {
			return
		}
	}
	p.o.inet = append(p.o.inet, s)
}

// cutPort cuts s before its first colon.
func cutPort(s string) (host, rest string) {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[:i], s[i:]
	}
	return s, ""
}

// host finds the addresses of the host of s.
func (p *parser) host(s *inetSpec, host string, bad func(string, ...any)) bool {
	if a, err := applet.ParseHostAddr(host); err == nil {
		if s.family == 6 {
			p.fail("IPv4 addresses are prohibited: -i %s", s.text)
			return false
		}
		if a.IsUnspecified() {
			p.fail("incomplete Internet address specification: -i %s", s.text)
			return false
		}
		s.addrs = []netip.Addr{a}
		return true
	}
	network := "ip"
	if s.family != 0 {
		network += strconv.Itoa(s.family)
	}
	if !strings.ContainsAny(host, " %") {
		texts, _ := p.inv.ResolverOf().Lookup(p.ctx, network, host)
		for _, t := range texts {
			if a, err := netip.ParseAddr(t); err == nil {
				s.addrs = append(s.addrs, a.Unmap())
			}
		}
	}
	if s.addrs == nil {
		bad("unknown host name (%s)", host)
	}
	return s.addrs != nil
}

// ports reads the list of ports text.
func (p *parser) ports(s *inetSpec, text string, bad func(string, ...any)) bool {
	port := func(t string) (int, bool) {
		if n, err := strconv.ParseUint(t, 10, 31); err == nil {
			return int(n), true
		}
		protos := inetProtocols[:2]
		if s.proto != "" {
			protos = []string{s.proto}
		}
		for _, proto := range protos {
			if n, ok := p.names.ServicePort(t, strings.ToLower(proto)); ok {
				return n, true
			}
		}
		return 0, false
	}
	unknown := func(t string) bool {
		if s.proto != "" {
			bad("unknown service %s for %s", t, strings.ToLower(s.proto))
		} else {
			bad("unknown service %s", t)
		}
		return false
	}
	for _, t := range strings.Split(text, ",") {
		// The name of a service can have a hyphen.
		if n, ok := port(t); ok {
			s.ports = append(s.ports, [2]int{n, n})
			continue
		}
		low, high, isRange := strings.Cut(t, "-")
		if strings.Count(t, "-") > 1 || isRange && low == "" {
			return unknown(t)
		}
		if t == "" || isRange && high == "" || strings.Contains(t, "@") {
			bad("unacceptable port specification")
			return false
		}
		a, ok := port(low)
		if !ok {
			return unknown(low)
		}
		b, ok := port(high)
		if !ok {
			return unknown(high)
		}
		if a >= b {
			bad("unacceptable port specification")
			return false
		}
		s.ports = append(s.ports, [2]int{a, b})
	}
	return true
}

// match reports whether the socket s has an end that the value names.
func (sp *inetSpec) match(s *applet.Socket) bool {
	// A socket of IPv6 can have the addresses of IPv4. The value 4 alone does
	// not select it.
	mapped := (sp.proto != "" || !sp.empty()) && (s.Local.Addr().Is4In6() || s.Peer.Addr().Is4In6())
	if sp.family != 0 && sp.family != s.Family && (sp.family != 4 || !mapped) || sp.proto != "" && sp.proto != strings.ToUpper(s.Kind.String()) {
		return false
	}
	end := func(a netip.AddrPort) bool {
		return (sp.addrs == nil || slices.Contains(sp.addrs, a.Addr().Unmap())) &&
			(sp.ports == nil || slices.ContainsFunc(sp.ports, func(r [2]int) bool { return r[0] <= int(a.Port()) && int(a.Port()) <= r[1] }))
	}
	if sp.empty() {
		return true
	}
	return end(s.Local) || hasPeer(s) && end(s.Peer)
}

// states reads the value p:s of -s.
func (p *parser) states(v string) {
	proto, list, ok := strings.Cut(v, ":")
	upper := strings.ToUpper(proto)
	switch {
	case !ok || upper != "TCP" && upper != "UDP":
		p.fail("unknown -s protocol: \"%s\"", v)
		return
	case list == "":
		p.fail("no %s state names in: %s", upper, v)
		return
	case upper == "UDP":
		// Linux and the other systems give no states of UDP.
		for _, s := range strings.Split(list, ",") {
			p.fail("unknown UDP state name: %s", strings.TrimPrefix(s, "^"))
		}
		return
	}
	for _, s := range strings.Split(list, ",") {
		if s == "" {
			continue
		}
		name, not := strings.CutPrefix(s, "^")
		i := slices.Index(tcpStates[:], strings.ToUpper(name))
		if name == "" || i < 1 {
			p.fail("unknown TCP state name: %s", name)
			continue
		}
		known := false
		for _, old := range p.o.states {
			if int(old.state) == i {
				known = true
				if old.not != not {
					p.fail("can't include and exclude TCP state: %s", tcpStates[i])
				}
			}
		}
		if !known {
			p.o.states = append(p.o.states, &stateSpec{state: uint8(i), name: tcpStates[i], not: not})
		}
	}
}

// folder reads the folder of +d or +D.
func (p *parser) folder(name string, deep bool) {
	p.folderSeen = true
	if name == "" {
		p.fail("+d not followed by a directory path")
		return
	}
	items, err := p.walk(name, deep)
	if err != nil {
		p.fail("WARNING: %v", err)
		return
	}
	p.o.folders = append(p.o.folders, items...)
}

// cleanJoin joins the target of a link to the folder of the link, as text.
func cleanJoin(name, target string) string {
	if path.IsAbs(target) {
		return target
	}
	return strings.TrimSuffix(name[:strings.LastIndexByte(name, '/')+1]+target, "/")
}
