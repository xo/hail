// Package killall is the applet killall, which follows killall of psmisc
// (D47, D51). It sends a signal to every process that runs a command of a
// name, through the parts Procs and Signals of the host.
package killall

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/sigtab"
	"github.com/xo/hail/regex"
	"github.com/xo/ox"
)

// Killall is the applet killall.
var Killall = &applet.Command{Name: "killall", Run: run}

// options holds what the flags of killall ask for.
type options struct {
	exact, icase, group, interactive, quiet, regexp, verbose, wait bool
	younger, older                                                 int64
	sig                                                            int
	user                                                           string
	ns, context                                                    string
}

// run runs killall.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{sig: int(syscall.SIGTERM), younger: -1, older: -1}
	args := inv.Args
	// killall takes a signal as its first argument: -9 or -KILL.
	if len(args) > 1 && len(args[1]) > 1 && args[1][0] == '-' && args[1] != "--" {
		if n, ok := sigtab.Parse(args[1][1:]); ok {
			o.sig = n
			args = append([]string{args[0]}, args[2:]...)
		}
	}
	listed := false
	age := func(dst *int64) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error {
			secs, ok := parseTime(s)
			if !ok {
				io.WriteString(inv.Stderr, "Invalid time format\n")
				return &applet.Stop{Status: 1, Usage: true}
			}
			*dst = secs
			return nil
		})
	}
	sub := *inv
	sub.Args = args
	names, res, ok := sub.Parse(applet.Spec{
		Usage:        "send a signal to the processes that run commands of a name",
		Operands:     "NAME...",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("exact", "match a long name whole", ox.Short("e"), ox.Bind(&o.exact)).
			Bool("ignore-case", "match names without regard to case", ox.Short("I"), ox.Bind(&o.icase)).
			Bool("process-group", "signal the process group of each process", ox.Short("g"), ox.Bind(&o.group)).
			Var("younger-than", "match processes younger than TIME", ox.HookT, ox.Short("y"), ox.Spec("TIME"), age(&o.younger)).
			Var("older-than", "match processes older than TIME", ox.HookT, ox.Short("o"), ox.Spec("TIME"), age(&o.older)).
			Bool("interactive", "ask before each signal", ox.Short("i"), ox.Bind(&o.interactive)).
			Bool("list", "list the names of the signals", ox.Short("l"), ox.Bind(&listed)).
			Bool("quiet", "print no complaints", ox.Short("q"), ox.Bind(&o.quiet)).
			Bool("regexp", "read each NAME as an extended regular expression", ox.Short("r"), ox.Bind(&o.regexp)).
			Var("signal", "send SIGNAL in place of SIGTERM", ox.HookT, ox.Short("s"), ox.Spec("SIGNAL"), ox.Default(func(_ *ox.Context, s string) error {
				n, ok := sigtab.Parse(s)
				if !ok {
					fmt.Fprintf(inv.Stderr, "%s: unknown signal; killall -l lists signals.\n", s)
					return &applet.Stop{Status: 1}
				}
				o.sig = n
				return nil
			})).
			String("user", "match only the processes of USER", ox.Short("u"), ox.Spec("USER"), ox.Bind(&o.user)).
			Bool("verbose", "report each signal sent", ox.Short("v"), ox.Bind(&o.verbose)).
			Bool("wait", "wait for the processes to end", ox.Short("w"), ox.Bind(&o.wait)).
			String("ns", "match the processes in the namespaces of PID", ox.Short("n"), ox.Spec("PID"), ox.Bind(&o.ns)).
			String("context", "match only the processes of the security context REGEXP", ox.Short("Z"), ox.Spec("REGEXP"), ox.Bind(&o.context)),
	})
	if !ok {
		return res
	}
	if listed {
		return list(inv)
	}
	if len(names) == 0 {
		return inv.Usage(1, "")
	}
	k := &killer{inv: inv, o: o}
	if res, ok := k.prepare(); !ok {
		return res
	}
	return k.run(ctx, names)
}

// killer holds the state of one run.
type killer struct {
	inv   *applet.Invocation
	o     options
	procs applet.Procs
	uid   int
	ns    map[string]string
	ctx   *regex.Regexp
	in    *bufio.Reader
	// err is the error of a search that did not end.
	err error
}

// prepare reads the criteria that do not depend on a name.
func (k *killer) prepare() (applet.Result, bool) {
	inv := k.inv
	k.uid = -1
	if k.o.user != "" {
		var u applet.User
		err := applet.ErrNotFound
		if inv.Host.Users != nil {
			u, err = inv.Host.Users.LookupUser(k.o.user, 0, false)
		}
		if err != nil {
			fmt.Fprintf(inv.Stderr, "Cannot find user %s\n", k.o.user)
			return applet.Exit(1), false
		}
		k.uid = u.UID
	}
	procs, err := proc.Procs(inv)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %s\n", "/proc", applet.ErrorText(err))
		return applet.Exit(1), false
	}
	k.procs = procs
	if k.o.ns != "" {
		pid, err := strconv.Atoi(k.o.ns)
		if err != nil || pid <= 0 {
			io.WriteString(inv.Stderr, "Invalid namespace PID\n")
			return inv.Usage(1, ""), false
		}
		k.ns = make(map[string]string)
		for _, n := range []string{"ipc", "mnt", "net", "pid", "user", "uts"} {
			link, err := procs.ReadLink(pid, "ns/"+n)
			if err != nil {
				link = "\x00"
			}
			k.ns[n] = link
		}
	}
	if k.o.context != "" {
		re, err := regex.Compile(k.o.context, regex.Extended)
		if err != nil {
			fmt.Fprintf(inv.Stderr, "Bad regular expression: %s\n", k.o.context)
			return applet.Exit(1), false
		}
		k.ctx = re
	}
	k.in = bufio.NewReader(inv.Stdin)
	return applet.Result{}, true
}

// run signals the processes of each name.
func (k *killer) run(ctx context.Context, names []string) applet.Result {
	inv := k.inv
	all, err := proc.All(k.procs)
	if err != nil {
		fmt.Fprintf(inv.Stderr, "%s: %s\n", "/proc", applet.ErrorText(err))
		return applet.Exit(1)
	}
	self, whole := proc.Self(inv)
	uptime := k.uptime()
	status := 0
	var killed []int
	for _, name := range names {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		match, err := k.matcher(name)
		if err != nil {
			if !k.o.quiet {
				fmt.Fprintf(inv.Stderr, "%s\n", err)
			}
			status = 1
			continue
		}
		found := 0
		var groups []int64
		for _, p := range all {
			if whole && p.PID == self {
				continue
			}
			ok := match(p) && k.criteria(p, uptime)
			if k.err != nil {
				fmt.Fprintf(inv.Stderr, "%s: %s\n", name, k.err)
				return applet.Exit(1)
			}
			if !ok {
				continue
			}
			target := p.PID
			if k.o.group {
				g := p.Field(proc.FieldPGRP)
				if slices.Contains(groups, g) {
					continue
				}
				groups = append(groups, g)
				target = -int(g)
			}
			if k.o.interactive && !k.ask(p) {
				continue
			}
			if err := k.signal(target); err != nil {
				if !k.o.quiet {
					fmt.Fprintf(inv.Stderr, "%s(%d): %s\n", p.Comm, p.PID, applet.ErrorText(err))
				}
				continue
			}
			found++
			killed = append(killed, target)
			if k.o.verbose {
				if k.o.group {
					fmt.Fprintf(inv.Stderr, "Killed %s(%d) with signal %d\n", p.Comm, -target, k.o.sig)
				} else {
					fmt.Fprintf(inv.Stderr, "Killed %s(%d) with signal %d\n", p.Comm, p.PID, k.o.sig)
				}
			}
		}
		if found == 0 {
			if !k.o.quiet {
				fmt.Fprintf(inv.Stderr, "%s: no process found\n", name)
			}
			status = 1
		}
	}
	if k.o.wait {
		k.waitAll(ctx, killed)
	}
	return applet.Exit(status)
}

// matcher returns the test of a process for the name name.
func (k *killer) matcher(name string) (func(*proc.Proc) bool, error) {
	o := k.o
	if o.regexp {
		flags := regex.Extended
		if o.icase {
			flags |= regex.ICase
		}
		re, err := regex.Compile("^("+name+")$", flags)
		if err != nil {
			return nil, fmt.Errorf("Bad regular expression: %s", name)
		}
		return func(p *proc.Proc) bool { return k.search(re, k.longName(p)) }, nil
	}
	if strings.Contains(name, "/") {
		abs := path.Clean(k.inv.Abs(name))
		if _, err := k.inv.Stat(name); err != nil {
			return nil, fmt.Errorf("%s: %s", name, applet.ErrorText(err))
		}
		// OpenBSD does not tell the program of a process. An answer that no
		// process has it would be wrong there.
		self, _ := proc.Self(k.inv)
		if _, err := k.procs.ReadLink(self, "exe"); errors.Is(err, errors.ErrUnsupported) {
			return nil, fmt.Errorf("%s: cannot read the programs of the processes: %s", name, applet.ErrorText(errors.ErrUnsupported))
		}
		return func(p *proc.Proc) bool {
			exe, err := k.procs.ReadLink(p.PID, "exe")
			return err == nil && proc.SameName(strings.TrimSuffix(exe, " (deleted)"), abs)
		}, nil
	}
	eq := func(a, b string) bool {
		if o.icase {
			return strings.EqualFold(a, b)
		}
		return proc.SameName(a, b)
	}
	commLen := proc.CommLen(k.procs)
	return func(p *proc.Proc) bool {
		if len(name) <= commLen || len(p.Comm) < commLen {
			return eq(p.Comm, name)
		}
		// The kernel cut the name of the command: compare the program
		// of the command line, or the first part of the name when there
		// is no command line and -e was not given.
		if args := p.Cmdline(); len(args) > 0 {
			return eq(proc.Base(args[0]), name)
		}
		return !o.exact && eq(p.Comm, name[:commLen])
	}, nil
}

// longName returns the name of the command of p, from its command line
// when the kernel cut the name.
func (k *killer) longName(p *proc.Proc) string {
	if len(p.Comm) >= proc.CommLen(k.procs) {
		if args := p.Cmdline(); len(args) > 0 && strings.HasPrefix(path.Base(args[0]), p.Comm) {
			return path.Base(args[0])
		}
	}
	return p.Comm
}

// criteria reports whether the process p meets the criteria that do not
// depend on a name: user, age, namespaces and context.
func (k *killer) criteria(p *proc.Proc, uptime float64) bool {
	if k.uid >= 0 && p.IDs("Uid")[0] != k.uid {
		return false
	}
	if k.o.younger >= 0 || k.o.older >= 0 {
		age := int64(uptime) - p.Field(proc.FieldStart)/proc.Hz
		if k.o.younger >= 0 && age >= k.o.younger || k.o.older >= 0 && age <= k.o.older {
			return false
		}
	}
	for n, link := range k.ns {
		if l, err := k.procs.ReadLink(p.PID, "ns/"+n); err != nil || l != link {
			return false
		}
	}
	if k.ctx != nil {
		buf, err := k.procs.ReadFile(p.PID, "attr/current")
		if err != nil || !k.search(k.ctx, strings.TrimRight(string(buf), "\x00\n")) {
			return false
		}
	}
	return true
}

// search reports whether re matches s. It keeps the error of a search that
// did not end in k.err, which ends killall before the next signal.
func (k *killer) search(re *regex.Regexp, s string) bool {
	match, err := re.Match(s)
	if err != nil {
		k.err = err
	}
	return match
}

// uptime returns the time since the system started, in seconds.
func (k *killer) uptime() float64 {
	buf, err := k.procs.ReadFile(0, "uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(buf))
	if len(f) == 0 {
		return 0
	}
	up, _ := strconv.ParseFloat(f[0], 64)
	return up
}

// ask asks whether to signal the process p, and reads the answer.
func (k *killer) ask(p *proc.Proc) bool {
	if k.o.group {
		fmt.Fprintf(k.inv.Stderr, "Kill %s(%d) ? (y/N) ", p.Comm, p.Field(proc.FieldPGRP))
	} else {
		fmt.Fprintf(k.inv.Stderr, "Kill %s(%d) ? (y/N) ", p.Comm, p.PID)
	}
	line, _ := k.in.ReadString('\n')
	return strings.HasPrefix(line, "y") || strings.HasPrefix(line, "Y")
}

// signal sends the signal to target.
func (k *killer) signal(target int) error {
	sigs := k.inv.Host.Signals
	if sigs == nil {
		return errors.ErrUnsupported
	}
	return sigs.Kill(target, syscall.Signal(k.o.sig))
}

// waitAll waits until every process of pids has ended, checking each
// second, as killall -w does.
func (k *killer) waitAll(ctx context.Context, pids []int) {
	sigs := k.inv.Host.Signals
	for sigs != nil && len(pids) > 0 {
		pids = slices.DeleteFunc(pids, func(pid int) bool {
			return sigs.Kill(pid, 0) != nil
		})
		if len(pids) == 0 || k.inv.Sleep(ctx, time.Second) != nil {
			return
		}
	}
}

// list writes the names of the signals, as killall -l writes them: on
// lines of at most 80 columns.
func list(inv *applet.Invocation) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	col := 0
	for _, e := range sigtab.Entries(false) {
		if e.Name == "IOT" || e.Name == "CLD" || e.Name == "IO" {
			continue
		}
		if col > 0 && col+1+len(e.Name) > 79 {
			out.WriteString("\n")
			col = 0
		}
		if col > 0 {
			out.WriteString(" ")
			col++
		}
		out.WriteString(e.Name)
		col += len(e.Name)
	}
	out.WriteString("\n")
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// parseTime reads a time of -y and -o: a number and a unit of s, m, h, d,
// w, M or y, in seconds.
func parseTime(s string) (int64, bool) {
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' && r != '.' })
	if end <= 0 || end != len(s)-1 {
		return 0, false
	}
	n, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return 0, false
	}
	units := map[byte]float64{'s': 1, 'm': 60, 'h': 3600, 'd': 86400, 'w': 604800, 'M': 2592000, 'y': 31536000}
	u, ok := units[s[end]]
	if !ok {
		return 0, false
	}
	return int64(n * u), true
}
