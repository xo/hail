// Package kill is the applet kill, which follows kill of util-linux (D47,
// D51). It sends a signal to processes through the part Signals of the
// host, and finds processes by name through the part Procs. It reads its
// arguments by hand, as util-linux does: a signal can be given as -NAME or
// -NUMBER, and the first process ends the options.
package kill

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/sigtab"
	"github.com/xo/ox"
)

// Kill is the applet kill.
var Kill = &applet.Command{Name: "kill", Run: run}

// exitSomeOK is the status when some of the processes got the signal.
const exitSomeOK = 64

// options holds what the arguments of kill ask for.
type options struct {
	sig        int
	sigSet     bool
	oldSig     bool
	all        bool
	pidOnly    bool
	verbose    bool
	require    bool
	queue      bool
	timeouts   []timeout
	showStates bool
}

// timeout is a follow-up signal of --timeout.
type timeout struct {
	wait time.Duration
	sig  int
}

// run runs kill.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{sig: int(syscall.SIGTERM)}
	out := bufio.NewWriter(inv.Stdout)
	flush := func(res applet.Result) applet.Result {
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return res
	}
	args := inv.Args[1:]
	if len(args) == 0 {
		inv.Errorf("not enough arguments")
		return applet.Exit(1)
	}
	next := func(i *int, flag string) (string, bool) {
		if *i+1 >= len(args) {
			inv.Errorf("option '%s' requires an argument", flag)
			return "", false
		}
		*i++
		return args[*i], true
	}
	i := 0
loop:
	for ; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			break
		}
		flag, val, hasVal := strings.Cut(a, "=")
		switch flag {
		case "--":
			i++
			break loop
		case "-V", "--version":
			inv.WriteVersion()
			return applet.Exit(0)
		case "-h", "--help":
			return help(inv)
		case "-a", "--all":
			o.all = true
		case "-p", "--pid":
			o.pidOnly = true
		case "-r", "--require-handler":
			o.require = true
		case "-d", "--show-process-state":
			o.showStates = true
		case "--verbose":
			o.verbose = true
		case "-L", "--table":
			table(out)
			return flush(applet.Exit(0))
		case "-l", "--list":
			if hasVal {
				return flush(list(inv, out, val))
			}
			if i+1 < len(args) {
				if i+2 < len(args) {
					inv.Errorf("too many arguments")
					return applet.Exit(1)
				}
				return flush(list(inv, out, args[i+1]))
			}
			listAll(out)
			return flush(applet.Exit(0))
		case "-s", "--signal":
			if i+1 >= len(args) {
				inv.Errorf("not enough arguments")
				return applet.Exit(1)
			}
			i++
			v := args[i]
			n, ok := sigtab.Parse(v)
			if !ok {
				inv.Errorf("unknown signal %s; valid signals:", v)
				table(bufio.NewWriter(inv.Stderr))
				return applet.Exit(1)
			}
			o.sig, o.sigSet = n, true
		case "-q", "--queue":
			v, ok := next(&i, flag)
			if !ok {
				return applet.Exit(1)
			}
			if _, err := strconv.ParseInt(v, 0, 64); err != nil {
				inv.Errorf("argument error: '%s'", v)
				return applet.Exit(1)
			}
			o.queue = true
		case "--timeout":
			ms, ok := next(&i, flag)
			if !ok {
				return applet.Exit(1)
			}
			n, err := strconv.ParseUint(ms, 10, 31)
			if err != nil {
				inv.Errorf("argument error: '%s'", ms)
				return applet.Exit(1)
			}
			v, ok := next(&i, flag)
			if !ok {
				return applet.Exit(1)
			}
			s, ok := sigtab.Parse(v)
			if !ok {
				inv.Errorf("unknown signal %s; valid signals:", v)
				table(bufio.NewWriter(inv.Stderr))
				return applet.Exit(1)
			}
			o.timeouts = append(o.timeouts, timeout{wait: time.Duration(n) * time.Millisecond, sig: s})
		default:
			if o.oldSig {
				break loop
			}
			n, ok := sigtab.Parse(a[1:])
			if !ok {
				inv.Errorf("invalid signal name or number: %s", a[1:])
				return applet.Exit(1)
			}
			o.sig, o.sigSet, o.oldSig = n, true, true
		}
	}
	targets := args[i:]
	if len(targets) == 0 {
		inv.Errorf("not enough arguments")
		return applet.Exit(1)
	}
	if o.pidOnly && o.sigSet {
		inv.Errorf("--pid and --signal are mutually exclusive")
		return applet.Exit(1)
	}
	k := &killer{inv: inv, o: o, out: out}
	errs := 0
	for _, t := range targets {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if !k.target(ctx, t) {
			errs++
		}
	}
	switch {
	case errs == 0:
		return flush(applet.Exit(0))
	case errs == len(targets):
		return flush(applet.Exit(1))
	}
	return flush(applet.Exit(exitSomeOK))
}

// killer sends the signal to each target.
type killer struct {
	inv *applet.Invocation
	o   options
	out *bufio.Writer
}

// target signals the process or the processes of the name t. It reports
// whether every one of them got the signal.
func (k *killer) target(ctx context.Context, t string) bool {
	if pid, ok := parsePID(t); ok {
		return k.signal(ctx, pid, t)
	}
	pids, err := k.find(t)
	if err != nil || len(pids) == 0 {
		k.inv.Errorf("cannot find process \"%s\"", t)
		return false
	}
	ok := true
	for _, pid := range pids {
		if !k.signal(ctx, pid, strconv.Itoa(pid)) {
			ok = false
		}
	}
	return ok
}

// signal sends the signal to the process pid, which the argument arg
// names.
func (k *killer) signal(ctx context.Context, pid int, arg string) bool {
	inv := k.inv
	if k.o.showStates {
		return k.states(pid)
	}
	if k.o.pidOnly {
		fmt.Fprintf(k.out, "%d\n", pid)
		return true
	}
	if k.o.require && !k.handles(pid) {
		return false
	}
	if k.o.verbose {
		fmt.Fprintf(k.out, "sending signal %d to pid %d\n", k.o.sig, pid)
	}
	sigs := inv.Host.Signals
	if sigs == nil {
		inv.Errorf("sending signal to %s failed: %s", arg, applet.ErrorText(errors.ErrUnsupported))
		return false
	}
	if err := sigs.Kill(pid, syscall.Signal(k.o.sig)); err != nil {
		inv.Errorf("sending signal to %s failed: %s", arg, applet.ErrorText(err))
		return false
	}
	for _, t := range k.o.timeouts {
		if !k.follow(ctx, pid, t) {
			break
		}
	}
	return true
}

// follow waits up to the time of t for the process pid to end, and sends
// it the signal of t when it has not. It reports whether the process still
// runs. util-linux waits on a descriptor of the process. This waits by
// sending the signal 0 now and then.
func (k *killer) follow(ctx context.Context, pid int, t timeout) bool {
	inv := k.inv
	deadline := inv.Now().Add(t.wait)
	for {
		if err := inv.Host.Signals.Kill(pid, 0); err != nil {
			return false
		}
		left := deadline.Sub(inv.Now())
		if left <= 0 {
			break
		}
		if err := inv.Sleep(ctx, min(left, 10*time.Millisecond)); err != nil {
			return false
		}
	}
	if k.o.verbose {
		fmt.Fprintf(k.out, "timeout, sending signal %d to pid %d\n", t.sig, pid)
	}
	if err := inv.Host.Signals.Kill(pid, syscall.Signal(t.sig)); err != nil {
		return false
	}
	return true
}

// handles reports whether the process pid catches the signal, from the
// mask SigCgt of its status.
func (k *killer) handles(pid int) bool {
	procs, err := proc.Procs(k.inv)
	if err != nil {
		return false
	}
	p, err := proc.Read(procs, pid)
	if err != nil {
		return false
	}
	v, _ := p.Status("SigCgt")
	mask, err := strconv.ParseUint(v, 16, 64)
	return err == nil && k.o.sig > 0 && mask&(1<<(k.o.sig-1)) != 0
}

// states writes the masks of signals of the status of the process pid.
func (k *killer) states(pid int) bool {
	procs, err := proc.Procs(k.inv)
	if err != nil {
		k.inv.Errorf("failed to initialize procfs handler: %s", applet.ErrorText(err))
		return false
	}
	p, err := proc.Read(procs, pid)
	if err != nil {
		k.inv.Errorf("failed to initialize procfs handler: %s", applet.ErrorText(syscall.ENOENT))
		return false
	}
	for _, f := range []struct{ field, title string }{
		{"SigPnd", "Pending (thread)"}, {"ShdPnd", "Pending (process)"},
		{"SigBlk", "Blocked"}, {"SigIgn", "Ignored"}, {"SigCgt", "Caught"},
	} {
		v, _ := p.Status(f.field)
		mask, err := strconv.ParseUint(v, 16, 64)
		if err != nil || mask == 0 {
			continue
		}
		fmt.Fprintf(k.out, "%s: ", f.title)
		writeMask(k.out, mask, " ")
		k.out.WriteString("\n")
	}
	return true
}

// find returns the processes whose name is name, of the same user as kill
// unless -a was given, but not kill itself.
func (k *killer) find(name string) ([]int, error) {
	procs, err := proc.Procs(k.inv)
	if err != nil {
		return nil, err
	}
	all, err := proc.All(procs)
	if err != nil {
		return nil, err
	}
	uid := -1
	if !k.o.all && k.inv.Host.Users != nil {
		if ids, err := k.inv.Host.Users.IDs(); err == nil {
			uid = ids.UID
		}
	}
	self := k.inv.PID()
	var pids []int
	for _, p := range all {
		if !proc.SameName(p.Comm, name) || p.PID == self {
			continue
		}
		if uid >= 0 && p.IDs("Uid")[0] != uid {
			continue
		}
		pids = append(pids, p.PID)
	}
	return pids, nil
}

// parsePID reads a process ID as strtol reads it, whole: leading white
// space, a sign and decimal digits, in the range of an int of 32 bits.
func parsePID(s string) (int, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(t, 10, 32)
	if err != nil || t == "" || t[0] == '+' && strings.HasPrefix(t, "+-") {
		return 0, false
	}
	return int(n), true
}

// table writes the table of kill -L: a number and a name on each line.
func table(w *bufio.Writer) {
	for _, e := range sigtab.Entries(true) {
		fmt.Fprintf(w, "%2d %-8s\n", e.Num, e.Name)
	}
	w.Flush()
}

// listAll writes the names of kill -l, one on each line.
func listAll(w *bufio.Writer) {
	for _, e := range sigtab.Entries(false) {
		w.WriteString(e.Name + "\n")
	}
	if lo, _ := sigtab.RTRange(); lo > 0 {
		w.WriteString("RT<N>\nRTMIN+<N>\nRTMAX-<N>\n")
	}
}

// list writes the name of the signal s of kill -l, or the names of the
// signals in the mask 0xHEX.
func list(inv *applet.Invocation, w *bufio.Writer, s string) applet.Result {
	if hex, ok := strings.CutPrefix(s, "0x"); ok {
		mask, err := strconv.ParseUint(hex, 16, 64)
		if err != nil || hex == "" {
			inv.Errorf("invalid sigmask format: %s", s)
			return applet.Exit(1)
		}
		writeMask(w, mask, "\n")
		return applet.Exit(0)
	}
	n, ok := sigtab.Parse(s)
	if !ok && s != "" && s[0] >= '0' && s[0] <= '9' {
		// A status of a process that a signal ended is 128 plus the
		// signal.
		if v, err := strconv.Atoi(s); err == nil && v >= 128 && v < 256 {
			n, ok = v-128, v-128 <= sigtab.Max()
		}
	}
	if !ok {
		inv.Errorf("unknown signal: %s", s)
		return applet.Exit(1)
	}
	if n == 0 {
		w.WriteString("0\n")
		return applet.Exit(0)
	}
	w.WriteString(sigtab.Name(n) + "\n")
	return applet.Exit(0)
}

// writeMask writes the names of the signals in mask, each one followed by
// sep.
func writeMask(w *bufio.Writer, mask uint64, sep string) {
	for n := 1; n <= 64; n++ {
		if mask&(1<<(n-1)) != 0 {
			name := sigtab.Name(n)
			if name == "" {
				name = strconv.Itoa(n)
			}
			w.WriteString(name + sep)
		}
	}
}

// help writes the help of kill, from the flags that ox knows.
func help(inv *applet.Invocation) applet.Result {
	sub := *inv
	sub.Args = []string{inv.Name(), "--help"}
	_, res, _ := sub.Parse(applet.Spec{
		Usage:        "send a signal to processes",
		Operands:     "PID|NAME...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Bool("all", "find a NAME among the processes of every user", ox.Short("a")).
			String("signal", "send SIGNAL in place of SIGTERM", ox.Short("s"), ox.Spec("SIGNAL")).
			String("queue", "send the signal with the data VALUE", ox.Short("q"), ox.Spec("VALUE")).
			String("timeout", "after MS milliseconds, send SIGNAL to a process that still runs", ox.Spec("MS SIGNAL")).
			Bool("pid", "print the IDs of the processes, and send no signal", ox.Short("p")).
			String("list", "list the names of the signals, or name one signal", ox.Short("l"), ox.Spec("SIGNAL")).
			Bool("table", "list the names and the numbers of the signals", ox.Short("L")).
			Bool("require-handler", "send the signal only to a process that catches it", ox.Short("r")).
			Bool("show-process-state", "show the masks of signals of each process", ox.Short("d")).
			Bool("verbose", "print each process that gets the signal"),
	})
	return res
}
