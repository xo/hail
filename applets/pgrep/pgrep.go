// Package pgrep is the applets pgrep, pkill and pidwait, which follow the
// programs of procps-ng (D47, D51). They find processes whose name or command
// line matches an extended regular expression, and other criteria, through
// the part Procs of the host. pgrep lists them, pkill sends them a signal
// through the part Signals, and pidwait waits until they end, through the part
// Exits.
package pgrep

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/sigtab"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Pgrep is the applet pgrep.
var Pgrep = &applet.Command{Name: "pgrep", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, modeList)
}}

// Pkill is the applet pkill.
var Pkill = &applet.Command{Name: "pkill", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, modeKill)
}}

// Pidwait is the applet pidwait.
var Pidwait = &applet.Command{Name: "pidwait", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(ctx, inv, modeWait)
}}

// mode says what a run does with the processes that it finds.
type mode int

const (
	modeList mode = iota
	modeKill
	modeWait
)

// The statuses of pgrep, pkill and pidwait.
const (
	statusMatch   = 0
	statusNone    = 1
	statusUsage   = 2
	statusFailure = 3
)

// options holds what the flags ask for.
type options struct {
	delim     string
	listName  bool
	listFull  bool
	quiet     bool
	inverse   bool
	light     bool
	count     bool
	full      bool
	icase     bool
	newest    bool
	oldest    bool
	older     string
	olderSet  bool
	exact     bool
	pidfile   string
	logpid    bool
	states    string
	ancestors bool
	quote     bool
	echo      bool
	sig       int
	lists     map[byte][]string
	ns        string
	nslist    string
	env       []string
	cgroups   []string
}

// run runs pgrep, pkill or pidwait, as do says.
func run(ctx context.Context, inv *applet.Invocation, do mode) applet.Result {
	o := options{delim: "\n", sig: int(syscall.SIGTERM), lists: make(map[byte][]string)}
	name := inv.ShortName()
	args := inv.Args
	// pkill takes the first argument that names a signal, such as -9 or
	// -KILL, before it reads the flags.
	if do == modeKill {
		for i, a := range args[1:] {
			if len(a) < 2 || a[0] != '-' {
				continue
			}
			if n, ok := sigtab.Parse(a[1:]); ok {
				o.sig = n
				args = slices.Delete(slices.Clone(args), i+1, i+2)
				break
			}
		}
	}
	list := func(key byte) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			o.lists[key] = append(o.lists[key], splitList(s)...)
			return nil
		})
	}
	str := func(dst *string, set *bool) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			*dst = s
			if set != nil {
				*set = true
			}
			return nil
		})
	}
	sigHook := ox.Default(func(_ *ox.Context, s string) error {
		n, ok := sigtab.Parse(s)
		if !ok {
			inv.Errorf("Unknown signal \"%s\".", s)
			return &applet.Stop{Status: statusUsage, Usage: true}
		}
		o.sig = n
		return nil
	})
	flags := ox.Flags()
	switch do {
	case modeWait:
		flags = flags.Bool("echo", "print each process before the wait", ox.Short("e"), ox.Bind(&o.echo)).
			Bool("count", "print the number of matching processes", ox.Short("c"), ox.Bind(&o.count))
	case modeKill:
		flags = flags.Var("signal", "send the signal SIG, a number or a name", ox.HookT, ox.Spec("SIG"), sigHook).
			Bool("echo", "print each process that gets the signal", ox.Short("e"), ox.Bind(&o.echo)).
			Bool("count", "print the number of matching processes", ox.Short("c"), ox.Bind(&o.count))
	default:
		flags = flags.Var("delimiter", "print STRING between two IDs", ox.HookT, ox.Short("d"), ox.Spec("STRING"), str(&o.delim, nil)).
			Bool("list-name", "print the ID and the name of each process", ox.Short("l"), ox.Bind(&o.listName)).
			Bool("list-full", "print the ID and the command line of each process", ox.Short("a"), ox.Bind(&o.listFull)).
			Bool("quiet", "print nothing", ox.Bind(&o.quiet)).
			Bool("inverse", "list the processes that do not match", ox.Short("v"), ox.Bind(&o.inverse)).
			Bool("lightweight", "list the threads too", ox.Short("w"), ox.Bind(&o.light)).
			Bool("count", "print the number of matching processes", ox.Short("c"), ox.Bind(&o.count))
	}
	flags = flags.
		Bool("full", "match the whole command line", ox.Short("f"), ox.Bind(&o.full)).
		Var("pgroup", "match the process groups PGID", ox.HookT, ox.Short("g"), ox.Spec("PGID,..."), list('g')).
		Var("group", "match the real groups GID", ox.HookT, ox.Short("G"), ox.Spec("GID,..."), list('G')).
		Bool("ignore-case", "match without regard to case", ox.Short("i"), ox.Bind(&o.icase)).
		Bool("newest", "select the newest process", ox.Short("n"), ox.Bind(&o.newest)).
		Bool("oldest", "select the oldest process", ox.Short("o"), ox.Bind(&o.oldest)).
		Var("older", "select processes older than SECS seconds", ox.HookT, ox.Short("O"), ox.Spec("SECS"), str(&o.older, &o.olderSet)).
		Var("pid", "match the processes PID", ox.HookT, ox.Short("p"), ox.Spec("PID,..."), list('p')).
		Var("parent", "match the children of PPID", ox.HookT, ox.Short("P"), ox.Spec("PPID,..."), list('P')).
		Var("session", "match the sessions SID", ox.HookT, ox.Short("s"), ox.Spec("SID,..."), list('s'))
	if do != modeKill {
		flags = flags.Var("signal", "taken, as pkill takes it", ox.HookT, ox.Spec("SIG"), sigHook)
	}
	flags = flags.
		Var("terminal", "match the controlling terminals TTY", ox.HookT, ox.Short("t"), ox.Spec("TTY,..."), list('t')).
		Var("euid", "match the effective users ID", ox.HookT, ox.Short("u"), ox.Spec("ID,..."), list('u')).
		Var("uid", "match the real users ID", ox.HookT, ox.Short("U"), ox.Spec("ID,..."), list('U')).
		Bool("exact", "match the whole name", ox.Short("x"), ox.Bind(&o.exact)).
		Var("pidfile", "read the process IDs from FILE", ox.HookT, ox.Short("F"), ox.Spec("FILE"), str(&o.pidfile, nil)).
		Bool("logpidfile", "fail when the file of -F is not locked", ox.Short("L"), ox.Bind(&o.logpid)).
		Var("runstates", "match the states STATE, such as D, S or Z", ox.HookT, ox.Short("r"), ox.Spec("STATE"), str(&o.states, nil)).
		Bool("ignore-ancestors", "leave out the ancestors of this process", ox.Short("A"), ox.Bind(&o.ancestors))
	if do == modeList {
		flags = flags.Bool("shell-quote", "quote the command line as the shell reads it", ox.Short("Q"), ox.Bind(&o.quote))
	}
	flags = flags.
		Var("cgroup", "match the control groups GRP of version 2", ox.HookT, ox.Spec("GRP,..."), ox.Default(func(_ *ox.Context, s string) error {
			o.cgroups = append(o.cgroups, splitList(s)...)
			return nil
		})).
		Var("ns", "match the processes in the namespaces of PID", ox.HookT, ox.Spec("PID"), str(&o.ns, nil)).
		Var("nslist", "the namespaces of --ns: ipc, mnt, net, pid, user, uts", ox.HookT, ox.Spec("NS,..."), str(&o.nslist, nil)).
		Var("env", "match the variable NAME, or NAME=VALUE", ox.HookT, ox.Spec("NAME[=VAL],..."), ox.Default(func(_ *ox.Context, s string) error {
			o.env = append(o.env, splitList(s)...)
			return nil
		}))
	usage := "find processes by name and other criteria"
	if do == modeWait {
		usage = "wait until processes end that match a name and other criteria"
	}
	sub := *inv
	sub.Args = args
	operands, res, ok := sub.Parse(applet.Spec{
		Usage:        usage,
		Operands:     "[PATTERN]",
		Status:       statusUsage,
		VersionShort: "V",
		HelpShort:    "h",
		Flags:        flags,
	})
	if !ok {
		return res
	}
	m := &matcher{inv: inv, o: o, name: name}
	if res, ok := m.prepare(operands); !ok {
		return res
	}
	procs, err := proc.Procs(inv)
	if err != nil {
		inv.Errorf("cannot read /proc: %s", applet.ErrorText(err))
		return applet.Exit(statusFailure)
	}
	all, err := proc.All(procs)
	if err != nil {
		inv.Errorf("cannot read /proc: %s", applet.ErrorText(err))
		return applet.Exit(statusFailure)
	}
	m.procs = procs
	var found []*proc.Proc
	for _, p := range all {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		match := m.match(p)
		if m.err != nil {
			inv.Errorf("%s", m.err)
			return applet.Exit(statusFailure)
		}
		if match != o.inverse && !m.skip(p) {
			found = append(found, p)
		}
	}
	found = m.pick(found)
	out := bufio.NewWriter(inv.Stdout)
	status := statusNone
	if len(found) > 0 {
		status = statusMatch
	}
	if do == modeWait {
		return m.wait(ctx, out, found)
	}
	if do == modeKill {
		status = m.kill(out, found)
	} else if !o.quiet && !o.count {
		m.list(out, found)
	}
	if o.count {
		fmt.Fprintf(out, "%d\n", len(found))
	}
	m.warnLong(found)
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// warnLong says that a pattern is longer than the name of a command, when it
// matched nothing.
func (m *matcher) warnLong(found []*proc.Proc) {
	if len(found) == 0 && m.long {
		inv, name, procs := m.inv, m.name, m.procs
		inv.Errorf("pattern that searches for process name longer than %d characters will result in zero matches", proc.CommLen(procs))
		io.WriteString(inv.Stderr, "Try `"+name+" -f' option to match against the complete command line.\n")
	}
}

// matcher holds the criteria of a run.
type matcher struct {
	inv   *applet.Invocation
	o     options
	name  string
	procs applet.Procs
	re    *regex.Regexp
	// err is the error of a search with re that did not end.
	err error
	// long is true for a pattern without -f of more bytes than the name
	// of a command has, 15 on Linux.
	long bool
	// ids holds the numbers of each list of IDs, by its letter.
	ids map[byte][]int64
	// ttys holds the terminals of -t.
	ttys []string
	// pidfile holds the ID of -F, or -1.
	pidfile int
	// older is the age of -O in seconds.
	older int64
	// skips holds the processes that are left out: pgrep itself and,
	// with -A, its ancestors.
	skips []int
	// trim is true when the pattern matches a name without ".exe", and
	// suffix when it matches the whole name too.
	trim, suffix bool
	// ns holds the namespaces that a process must share with --ns.
	ns map[string]string
}

// usage writes a message and the line that points to --help, in the form
// of procps.
func (m *matcher) usage(format string, args ...any) applet.Result {
	m.inv.Errorf(format, args...)
	io.WriteString(m.inv.Stderr, "Try `"+m.name+" --help' for more information.\n")
	return applet.Exit(statusUsage)
}

// prepare reads the pattern and the criteria. ok is false when the run
// must end with res.
func (m *matcher) prepare(operands []string) (res applet.Result, ok bool) {
	inv, o := m.inv, &m.o
	if len(operands) > 1 {
		return m.usage("only one pattern can be provided"), false
	}
	if o.newest && o.oldest {
		return m.usage("-n and -o are mutually exclusive"), false
	}
	if o.logpid && o.pidfile == "" {
		return m.usage("-L without -F makes no sense"), false
	}
	m.pidfile = -1
	m.ids = make(map[byte][]int64)
	for _, key := range []byte{'g', 'G', 'p', 'P', 's', 'u', 'U'} {
		for _, s := range o.lists[key] {
			n, err := m.id(key, s)
			if err != nil {
				inv.Errorf("%s", err)
				return applet.Exit(statusUsage), false
			}
			m.ids[key] = append(m.ids[key], n)
		}
	}
	m.ttys = o.lists['t']
	criteria := len(operands) > 0 || len(o.lists) > 0 || o.pidfile != "" || o.states != "" ||
		o.olderSet || o.ns != "" || len(o.env) > 0 || len(o.cgroups) > 0
	if !criteria {
		return m.usage("no matching criteria specified"), false
	}
	if o.olderSet {
		m.older = atol(o.older)
	}
	if o.pidfile != "" {
		pid, res, ok := m.readPidfile()
		if !ok {
			return res, false
		}
		m.pidfile = pid
	}
	if o.ns != "" {
		if res, ok := m.namespaces(); !ok {
			return res, false
		}
	}
	if len(operands) == 1 {
		m.long = !o.full && len(operands[0]) > proc.CommLen(inv.Host.Procs)
		if err := m.compile(operands[0], runtime.GOOS == "windows"); err != nil {
			inv.Errorf("regex error: %s", err)
			return applet.Exit(statusUsage), false
		}
	}
	if self, whole := proc.Self(inv); whole {
		m.skips = append(m.skips, self)
	}
	if o.ancestors {
		m.skips = append(m.skips, m.ancestors()...)
	}
	return applet.Result{}, true
}

// id reads the ID s of the list key: a number, or a name of a user or a
// group for -u, -U and -G. 0 names the group or the session of pgrep for
// -g and -s.
func (m *matcher) id(key byte, s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	numeric := err == nil || errors.Is(err, strconv.ErrRange)
	users := m.inv.Host.Users
	switch key {
	case 'u', 'U':
		if numeric {
			return n, nil
		}
		if users != nil {
			if u, err := users.LookupUser(s, 0, false); err == nil {
				return int64(u.UID), nil
			}
		}
		return 0, fmt.Errorf("invalid user name: %s", s)
	case 'G':
		if numeric {
			return n, nil
		}
		if users != nil {
			if g, err := users.LookupGroup(s, 0, false); err == nil {
				return int64(g.GID), nil
			}
		}
		return 0, fmt.Errorf("invalid group name: %s", s)
	case 'g', 's':
		if !numeric {
			if key == 'g' {
				return 0, fmt.Errorf("invalid process group: %s", s)
			}
			return 0, fmt.Errorf("invalid session id: %s", s)
		}
		if n == 0 {
			return m.own(key), nil
		}
		return n, nil
	}
	if !numeric {
		return 0, fmt.Errorf("not a number: %s", s)
	}
	return n, nil
}

// own returns the process group or the session of the process of the
// applet, for -g 0 and -s 0.
func (m *matcher) own(key byte) int64 {
	procs, err := proc.Procs(m.inv)
	if err != nil {
		return -1
	}
	self, _ := proc.Self(m.inv)
	p, err := proc.Read(procs, self)
	if err != nil {
		return -1
	}
	if key == 'g' {
		return p.Field(proc.FieldPGRP)
	}
	return p.Field(proc.FieldSession)
}

// ancestors returns the parent of the process of the applet, its parent,
// and so on.
func (m *matcher) ancestors() []int {
	procs, err := proc.Procs(m.inv)
	if err != nil {
		return nil
	}
	var pids []int
	pid, _ := proc.Self(m.inv)
	for i := 0; i < 1024 && pid > 1; i++ {
		p, err := proc.Read(procs, pid)
		if err != nil {
			break
		}
		pid = int(p.Field(proc.FieldPPID))
		pids = append(pids, pid)
	}
	return pids
}

// readPidfile reads the process ID of the file of -F.
func (m *matcher) readPidfile() (int, applet.Result, bool) {
	inv := m.inv
	// The file "-" is the standard input, which holds no lock.
	var r io.Reader = inv.Stdin
	var f vfs.File
	if m.o.pidfile != "-" {
		var err error
		if f, err = inv.Open(m.o.pidfile); err != nil {
			inv.Errorf("Unable to open pidfile: %s", applet.ErrorText(err))
			return 0, applet.Exit(statusNone), false
		}
		defer f.Close()
		r = f
	}
	if m.o.logpid && f == nil {
		inv.Errorf("Locking check for pidfile failed: %s", applet.ErrorText(syscall.EBADF))
		return 0, applet.Exit(statusNone), false
	}
	if m.o.logpid {
		locks := inv.Host.Locks
		got, held := true, false
		if locks != nil {
			// A lock that fails for another reason than a conflict, as
			// on a system without locks, counts as no lock, as in
			// procps.
			var err error
			held, err = locks.TryLock(f, applet.Lock{Kind: applet.LockShared})
			got = held || err != nil
		}
		if got {
			// pgrep could take the lock, so no process holds it.
			if held {
				locks.TryLock(f, applet.Lock{Kind: applet.LockUnlock})
			}
			inv.Errorf("Locking check for pidfile failed: Success")
			return 0, applet.Exit(statusNone), false
		}
	}
	buf := make([]byte, 64)
	n, _ := io.ReadFull(r, buf)
	s := strings.TrimLeft(string(buf[:n]), " \t\n")
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		s = s[:end]
	}
	pid, err := strconv.Atoi(s)
	if err != nil || pid <= 0 {
		m.usage("pidfile not valid")
		return 0, applet.Exit(statusNone), false
	}
	return pid, applet.Result{}, true
}

// nsNames returns the namespaces that --ns compares.
func nsNames() []string {
	return []string{"ipc", "mnt", "net", "pid", "user", "uts"}
}

// namespaces reads the namespaces of the process of --ns.
func (m *matcher) namespaces() (applet.Result, bool) {
	inv := m.inv
	names := nsNames()
	if m.o.nslist != "" {
		names = splitList(m.o.nslist)
		for _, n := range names {
			if !slices.Contains(nsNames(), n) {
				return applet.Exit(statusUsage), false
			}
		}
	}
	pid := int(atol(m.o.ns))
	m.ns = make(map[string]string)
	procs := inv.Host.Procs
	for _, n := range names {
		link, err := "", error(errors.ErrUnsupported)
		if procs != nil {
			link, err = procs.ReadLink(pid, "ns/"+n)
		}
		if err != nil {
			// A namespace that pgrep cannot read matches no process.
			link = "\x00"
		}
		m.ns[n] = link
	}
	return applet.Result{}, true
}

// skip reports whether the process p is pgrep itself or one of its
// ancestors with -A.
func (m *matcher) skip(p *proc.Proc) bool {
	return slices.Contains(m.skips, p.PID)
}

// match reports whether the process p meets every criterion.
func (m *matcher) match(p *proc.Proc) bool {
	o := &m.o
	if m.pidfile >= 0 && p.PID != m.pidfile {
		return false
	}
	checks := []struct {
		key byte
		val func() int64
	}{
		{'p', func() int64 { return int64(p.PID) }},
		{'P', func() int64 { return p.Field(proc.FieldPPID) }},
		{'g', func() int64 { return p.Field(proc.FieldPGRP) }},
		{'s', func() int64 { return p.Field(proc.FieldSession) }},
		{'u', func() int64 { return int64(p.IDs("Uid")[1]) }},
		{'U', func() int64 { return int64(p.IDs("Uid")[0]) }},
		{'G', func() int64 { return int64(p.IDs("Gid")[0]) }},
	}
	for _, c := range checks {
		if ids, ok := m.ids[c.key]; ok && !slices.Contains(ids, c.val()) {
			return false
		}
	}
	if len(m.ttys) > 0 {
		name := p.Terminal()
		if !slices.ContainsFunc(m.ttys, func(t string) bool {
			return strings.TrimPrefix(t, "/dev/") == name || t == "-" && name == "?"
		}) {
			return false
		}
	}
	if o.states != "" && !strings.ContainsRune(o.states, rune(p.State())) {
		return false
	}
	if o.olderSet && m.age(p) < m.older {
		return false
	}
	if m.ns != nil {
		for n, link := range m.ns {
			if l, err := m.procs.ReadLink(p.PID, "ns/"+n); err != nil || l != link {
				return false
			}
		}
	}
	if len(o.env) > 0 && !m.envMatch(p) {
		return false
	}
	if len(o.cgroups) > 0 && !m.cgroupMatch(p) {
		return false
	}
	if m.re == nil {
		return true
	}
	if o.full {
		if args := p.Cmdline(); len(args) > 0 {
			return m.matchText(strings.Join(args, " "))
		}
		return m.matchText(p.Comm)
	}
	return m.matchName(p.Comm)
}

// compile compiles the pattern pat. On Windows, a pattern for a name matches
// in any case, as the system finds a program.
func (m *matcher) compile(pat string, windows bool) error {
	if windows && !m.o.full {
		m.trim, m.o.icase = true, true
		// A pattern that has the suffix matches the whole name too.
		m.suffix = strings.Contains(strings.ToLower(pat), ".exe")
	}
	if m.o.exact {
		pat = "^(" + pat + ")$"
	}
	flags := regex.Extended
	if m.o.icase {
		flags |= regex.ICase
	}
	if m.inv.UTF8() {
		flags |= regex.UTF8
	}
	re, err := regex.Compile(pat, flags)
	m.re = re
	return err
}

// matchName reports whether the pattern matches the name comm of a command.
// On Windows, it matches the name without the suffix ".exe", so that "exe"
// does not match every program.
func (m *matcher) matchName(comm string) bool {
	if !m.trim {
		return m.matchText(comm)
	}
	return m.matchText(proc.TrimExe(comm)) || m.suffix && m.matchText(comm)
}

// matchText reports whether the pattern matches text.
func (m *matcher) matchText(text string) bool {
	match, err := m.re.Match(text)
	if err != nil {
		m.err = err
	}
	return match
}

// age returns the time that the process p has run, in seconds.
func (m *matcher) age(p *proc.Proc) int64 {
	buf, err := m.procs.ReadFile(0, "uptime")
	if err != nil {
		return 0
	}
	up, err := strconv.ParseFloat(strings.Fields(string(buf) + " 0")[0], 64)
	if err != nil {
		return 0
	}
	return int64(up) - p.Field(proc.FieldStart)/proc.Hz
}

// envMatch reports whether the environment of the process p holds one of
// the variables of --env.
func (m *matcher) envMatch(p *proc.Proc) bool {
	buf, err := m.procs.ReadFile(p.PID, "environ")
	if err != nil {
		return false
	}
	vars := strings.Split(string(buf), "\x00")
	for _, want := range m.o.env {
		for _, v := range vars {
			if v == want || !strings.Contains(want, "=") && strings.HasPrefix(v, want+"=") {
				return true
			}
		}
	}
	return false
}

// cgroupMatch reports whether the process p is in one of the control
// groups of --cgroup, of version 2.
func (m *matcher) cgroupMatch(p *proc.Proc) bool {
	buf, err := m.procs.ReadFile(p.PID, "cgroup")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(buf), "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok && slices.Contains(m.o.cgroups, path) {
			return true
		}
	}
	return false
}

// pick keeps the newest or the oldest process with -n and -o.
func (m *matcher) pick(found []*proc.Proc) []*proc.Proc {
	if len(found) == 0 || !m.o.newest && !m.o.oldest {
		return found
	}
	best := found[0]
	for _, p := range found[1:] {
		start, bestStart := p.Field(proc.FieldStart), best.Field(proc.FieldStart)
		if m.o.newest && start >= bestStart || m.o.oldest && start < bestStart {
			best = p
		}
	}
	return []*proc.Proc{best}
}

// list writes the processes found, as pgrep lists them.
func (m *matcher) list(out *bufio.Writer, found []*proc.Proc) {
	for i, p := range found {
		if i > 0 && !m.o.listName && !m.o.listFull {
			out.WriteString(m.o.delim)
		}
		switch {
		case m.o.listFull:
			args := p.Cmdline()
			text := p.Comm
			if len(args) > 0 {
				if m.o.quote {
					text = shellQuote(args)
				} else {
					text = strings.Join(args, " ")
				}
			}
			fmt.Fprintf(out, "%d %s\n", p.PID, text)
		case m.o.listName:
			fmt.Fprintf(out, "%d %s\n", p.PID, p.Comm)
		default:
			fmt.Fprintf(out, "%d", p.PID)
		}
	}
	if len(found) > 0 && !m.o.listName && !m.o.listFull {
		out.WriteString("\n")
	}
}

// kill sends the signal to each process found, and returns the status.
func (m *matcher) kill(out *bufio.Writer, found []*proc.Proc) int {
	inv := m.inv
	if len(found) == 0 {
		return statusNone
	}
	sigs := inv.Host.Signals
	killed := 0
	for _, p := range found {
		var err error
		if sigs == nil {
			err = errors.ErrUnsupported
		} else {
			err = sigs.Kill(p.PID, syscall.Signal(m.o.sig))
		}
		if err != nil {
			if errors.Is(err, syscall.ESRCH) {
				continue
			}
			inv.Errorf("killing pid %d failed: %s", p.PID, applet.ErrorText(err))
			continue
		}
		killed++
		if m.o.echo {
			fmt.Fprintf(out, "%s killed (pid %d)\n", p.Comm, p.PID)
		}
	}
	if killed == 0 {
		return statusFailure
	}
	return statusMatch
}

// splitList splits a list of values at commas, and drops the empty ones.
func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// atol reads the leading number of s, as atol reads it: white space, a
// sign and digits, and 0 when there are none.
func atol(s string) int64 {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	end := 0
	if end < len(t) && (t[end] == '-' || t[end] == '+') {
		end++
	}
	for end < len(t) && t[end] >= '0' && t[end] <= '9' {
		end++
	}
	n, _ := strconv.ParseInt(t[:end], 10, 64)
	return n
}

// shellQuote quotes the arguments args, each one only when it needs
// quotes, as the shell reads them.
func shellQuote(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r))
		}) < 0 {
			quoted[i] = a
			continue
		}
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}
