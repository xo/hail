// Package prlimit is the applet prlimit, which follows prlimit of util-linux
// (D47, D51). It shows and changes the limits of a process, or runs a program
// with other limits. The part ProcLimits of the host reads and sets them, and
// the runner gives them to a program (D57). Only Linux lets hail reach the
// limits of another process.
package prlimit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/ox"
)

// Prlimit is the applet prlimit.
var Prlimit = &applet.Command{Name: "prlimit", Run: run}

// resource is a resource with its texts.
type resource struct {
	id   applet.Resource
	flag string
	// short is the letter of the flag, which is id for most of them.
	short, usage     string
	name, text, unit string
}

// resources holds the resources in the order of the output.
var resources = []resource{
	{applet.AddressSpace, "as", "v", "the size of the address space", "AS", "address space limit", "bytes"},
	{applet.CoreSize, "core", "c", "the size of a core file", "CORE", "max core file size", "bytes"},
	{applet.CPUTime, "cpu", "t", "the time on the processor, in seconds", "CPU", "CPU time", "seconds"},
	{applet.DataSize, "data", "d", "the size of the data", "DATA", "max data size", "bytes"},
	{applet.FileSize, "fsize", "f", "the size of a file that the process writes", "FSIZE", "max file size", "bytes"},
	{applet.FileLocks, "locks", "x", "the number of locks on files", "LOCKS", "max number of file locks held", "locks"},
	{applet.LockedMemory, "memlock", "l", "the memory that the process locks", "MEMLOCK", "max locked-in-memory address space", "bytes"},
	{applet.MessageQueues, "msgqueue", "q", "the size of the POSIX message queues", "MSGQUEUE", "max bytes in POSIX mqueues", "bytes"},
	{applet.NicePriority, "nice", "e", "the highest priority of nice", "NICE", "max nice prio allowed to raise", ""},
	{applet.OpenFiles, "nofile", "n", "the number of open files", "NOFILE", "max number of open files", "files"},
	{applet.Processes, "nproc", "u", "the number of processes of the user", "NPROC", "max number of processes", "processes"},
	{applet.ResidentSize, "rss", "m", "the memory that the process uses", "RSS", "max resident set size", "bytes"},
	{applet.RealtimePriority, "rtprio", "r", "the highest real-time priority", "RTPRIO", "max real-time priority", ""},
	{applet.RealtimeTime, "rttime", "y", "the time of a real-time process without a wait, in microseconds", "RTTIME", "timeout for real-time tasks", "microsecs"},
	{applet.PendingSignals, "sigpending", "i", "the number of signals that wait", "SIGPENDING", "max number of pending signals", "signals"},
	{applet.StackSize, "stack", "s", "the size of the stack", "STACK", "max stack size", "bytes"},
}

// request is one flag of a resource.
type request struct {
	r *resource
	// text is the limit of the flag, and set is false for a flag without
	// one, which shows the limit.
	text string
	set  bool
	// soft and hard are the parts of the limit that the flag gives.
	soft, hard       uint64
	hasSoft, hasHard bool
}

// limits holds a soft and a hard limit.
type limits struct{ soft, hard uint64 }

// program holds the state of a run.
type program struct {
	inv *applet.Invocation
	// pid is the process of -p, or 0 for the program that prlimit starts.
	pid     int
	verbose bool
	// own holds the limits that the flags set for the pid 0.
	own map[applet.Resource]limits
	// changes holds them in their order.
	changes []applet.LimitRange
}

// run runs prlimit.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var (
		noHeadings, raw, pidSet bool
		requests                []request
		columns                 = []int{0, 1, 2, 3, 4}
	)
	p := &program{inv: inv, own: map[applet.Resource]limits{}}
	flags := ox.Flags().
		Var("pid", "show or change the limits of the process PID", ox.HookT, ox.Short("p"), ox.Spec("PID"), ox.Default(func(_ *ox.Context, s string) error {
			if pidSet {
				inv.Errorf("option --pid may be specified only once")
				return &applet.Stop{Status: 1}
			}
			pidSet = true
			n, err := pidOf(s)
			if err != nil {
				ulopt.NumberError(inv, "invalid PID argument", quotestyle.Terminal(inv, 2, s), err)
				return &applet.Stop{Status: 1}
			}
			p.pid = n
			return nil
		})).
		Var("output", "show the columns LIST: RESOURCE, DESCRIPTION, SOFT, HARD, UNITS", ox.HookT, ox.Short("o"), ox.Spec("LIST"), ox.Default(func(_ *ox.Context, s string) error {
			ids, unknown, ok := smartcols.ParseList(s, 2*len(table), columnID)
			if !ok {
				if unknown != "" {
					quotestyle.Errorf(inv, "unknown column: %s", unknown)
				} else {
					quotestyle.Errorf(inv, "bad list of columns: '%s'", s)
				}
				return &applet.Stop{Status: 1}
			}
			columns = ids
			return nil
		})).
		Bool("noheadings", "leave out the line of headings", ox.Bind(&noHeadings)).
		Bool("raw", "show the table without spaces that align it", ox.Bind(&raw)).
		Bool("verbose", "say which limits prlimit sets", ox.Bind(&p.verbose))
	for i := range resources {
		r := &resources[i]
		flags = flags.Var(r.flag, r.usage, ox.HookT, ox.Short(r.short), ox.OptionalValue("LIMIT"), ox.Default(func(_ *ox.Context, s string) error {
			requests = append(requests, request{r: r, text: s})
			return nil
		}))
	}
	argv, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage: "show or change the limits of a process, or run a program with limits\n\n" +
			"LIMIT is SOFT:HARD, SOFT: or :HARD, or one number for both. The word\n" +
			"unlimited is no limit.",
		Operands:      "[COMMAND [ARG]...]",
		StopAtOperand: true,
		Flags:         flags,
	})
	if !ok {
		return res
	}
	if pidSet && len(argv) > 0 {
		inv.Errorf("options --pid and COMMAND are mutually exclusive")
		return applet.Exit(1)
	}
	if r := emptyLimit(inv.Args[1 : len(inv.Args)-len(argv)]); r != nil {
		inv.Errorf("failed to parse %s limit", r.name)
		return applet.Exit(1)
	}
	for i := range requests {
		if err := requests[i].parse(); err != nil {
			inv.Errorf("failed to parse %s limit", requests[i].r.name)
			return applet.Exit(1)
		}
	}
	if inv.Host.ProcLimits == nil {
		inv.Errorf("this system has no limits of processes")
		return applet.Exit(1)
	}
	if len(requests) == 0 {
		for i := range resources {
			requests = append(requests, request{r: &resources[i]})
		}
		if requests = p.known(requests); len(requests) == 0 {
			inv.Errorf("this system has no limits of processes")
			return applet.Exit(1)
		}
	}
	t := &smartcols.Table{Name: "limits", NoHeadings: noHeadings, UTF8: inv.UTF8()}
	for _, id := range columns {
		t.Columns = append(t.Columns, table[id].Column)
	}
	out := bufio.NewWriter(inv.Stdout)
	for _, q := range requests {
		if q.set {
			if !p.set(out, &q) {
				_ = out.Flush()
				return applet.Exit(1)
			}
		}
	}
	for _, q := range requests {
		if q.set {
			continue
		}
		l, err := p.get(q.r)
		if err != nil {
			_ = out.Flush()
			return p.failed("get", q.r, err)
		}
		cells := make([]string, len(columns))
		for i, id := range columns {
			cells[i] = table[id].value(q.r, l)
		}
		t.Rows = append(t.Rows, &smartcols.Row{Cells: cells})
	}
	if len(t.Rows) > 0 {
		if raw {
			t.WriteRaw(out)
		} else {
			t.WriteTable(out)
		}
	}
	// The table comes before the output of the program.
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if len(argv) == 0 {
		return applet.Exit(0)
	}
	return p.exec(ctx, argv)
}

// emptyLimit returns the resource of a long flag with an empty limit in args,
// such as --nofile=, or nil. The parser gives such a flag as one without a
// limit, and the program must not run without the limit that the user wanted.
func emptyLimit(args []string) *resource {
	for _, a := range args {
		name, ok := strings.CutSuffix(a, "=")
		if name, ok2 := strings.CutPrefix(name, "--"); ok && ok2 && name != "" {
			for i := range resources {
				if strings.HasPrefix(resources[i].flag, name) {
					return &resources[i]
				}
			}
		}
	}
	return nil
}

// known returns the requests whose resource the system has. A process that does
// not exist keeps all of them, so that the first one gives the error.
func (p *program) known(list []request) []request {
	var out []request
	for _, q := range list {
		if _, _, err := p.inv.Host.ProcLimits.ProcLimit(0, q.r.id); !errors.Is(err, errors.ErrUnsupported) {
			out = append(out, q)
		}
	}
	return out
}

// get returns the limits of r.
func (p *program) get(r *resource) (limits, error) {
	if l, ok := p.own[r.id]; ok && p.pid == 0 {
		return l, nil
	}
	soft, hard, err := p.inv.Host.ProcLimits.ProcLimit(p.pid, r.id)
	return limits{soft, hard}, err //nolint:wrapcheck // the message names the resource
}

// set sets the limits of the request q, or keeps them for the program that
// prlimit starts. It returns false after a message.
func (p *program) set(out *bufio.Writer, q *request) bool {
	var l limits
	if !q.hasHard || !q.hasSoft {
		var err error
		if l, err = p.get(q.r); err != nil {
			p.failed("get", q.r, err)
			return false
		}
	}
	old := l
	if q.hasHard {
		l.hard = q.hard
	}
	if q.hasSoft {
		l.soft = q.soft
	} else if p.pid == 0 && q.r.id == applet.OpenFiles && old.soft == old.hard {
		// The runtime of Go raises the soft limit to the hard limit in
		// hail (D35), so nobody chose this one.
		l.soft = min(l.soft, l.hard)
	}
	if l.soft > l.hard {
		p.inv.Errorf("the soft limit %s cannot exceed the hard limit", q.r.name)
		return false
	}
	if p.pid == 0 {
		if _, err := p.get(q.r); errors.Is(err, errors.ErrUnsupported) {
			p.failed("set", q.r, err)
			return false
		}
		p.own[q.r.id] = l
		p.changes = append(p.changes, applet.LimitRange{Resource: q.r.id, Soft: l.soft, Hard: l.hard})
	} else if err := p.inv.Host.ProcLimits.SetProcLimit(p.pid, q.r.id, l.soft, l.hard); err != nil {
		p.setFailed(q.r, l, err)
		return false
	}
	if p.verbose {
		if p.pid == 0 {
			fmt.Fprintf(out, "New %s limit for the program: <%s:%s>\n", q.r.name, limitText(l.soft), limitText(l.hard))
		} else {
			fmt.Fprintf(out, "New %s limit for pid %d: <%s:%s>\n", q.r.name, p.pid, limitText(l.soft), limitText(l.hard))
		}
	}
	return true
}

// failed says that prlimit could not get or set the limits of r.
func (p *program) failed(what string, r *resource, err error) applet.Result {
	switch {
	case errors.Is(err, errors.ErrUnsupported) && p.pid != 0 && p.pid != p.inv.PID():
		p.inv.Errorf("this system does not let hail %s the limits of another process", what)
	case errors.Is(err, errors.ErrUnsupported):
		p.inv.Errorf("this system has no %s resource limit that hail can %s", r.name, what)
	default:
		p.inv.Errorf("failed to %s the %s resource limit: %s", what, r.name, applet.ErrorText(err))
	}
	return applet.Exit(1)
}

// setFailed says that the system did not take the limits l of r.
func (p *program) setFailed(r *resource, l limits, err error) {
	if r.id == applet.OpenFiles && errors.Is(err, syscall.EPERM) {
		if n, ok := p.maxFiles(); ok && l.hard > n {
			p.inv.Errorf("the %s resource limit is not allowed to exceed %d (fs.nr_open)", r.name, n)
			return
		}
	}
	p.failed("set", r, err)
}

// maxFiles returns the largest limit of open files of Linux.
func (p *program) maxFiles() (uint64, bool) {
	f, err := p.inv.Open("/proc/sys/fs/nr_open")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	buf := make([]byte, 32)
	k, _ := io.ReadFull(f, buf)
	n, err := strconv.ParseUint(strings.TrimSpace(string(buf[:k])), 10, 64)
	return n, err == nil
}

// exec runs the program argv with the limits.
func (p *program) exec(ctx context.Context, argv []string) applet.Result {
	inv := p.inv
	res, err := wrap.Run(ctx, inv, argv, applet.ProcAttr{Replace: true, Limits: p.changes})
	var le *proc.LimitError
	switch {
	case err == nil:
		return res
	case errors.As(err, &le):
		// The error does not name the limit. It is one that raises the
		// hard limit, when there is one.
		at := p.changes[0]
		for _, c := range p.changes {
			if _, hard, err := inv.Host.ProcLimits.ProcLimit(0, c.Resource); err == nil && c.Hard > hard {
				at = c
				break
			}
		}
		for i := range resources {
			if r := &resources[i]; r.id == at.Resource {
				p.setFailed(r, limits{at.Soft, at.Hard}, le.Err)
			}
		}
		return applet.Exit(1)
	}
	quotestyle.Errorf(inv, "failed to execute %s: %s", argv[0], applet.ErrorText(applet.Unwrap(err)))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// parse reads the text of a request.
func (q *request) parse() error {
	if q.text == "" {
		return nil
	}
	// The value of a short flag comes with its "=".
	s := strings.TrimPrefix(q.text, "=")
	q.set = true
	soft, hard, both := strings.Cut(s, ":")
	if s == "" || s == ":" {
		return syscall.EINVAL
	}
	var err error
	if soft != "" {
		q.hasSoft = true
		if q.soft, err = parseLimit(soft); err != nil {
			return err
		}
	}
	switch {
	case !both:
		q.hard, q.hasHard = q.soft, true
	case hard != "":
		q.hasHard = true
		if q.hard, err = parseLimit(hard); err != nil {
			return err
		}
	}
	return nil
}

// parseLimit reads one limit. A negative number is a large one, as strtoull
// gives it, so -1 is no limit.
func parseLimit(s string) (uint64, error) {
	if s == "unlimited" {
		return applet.NoLimit, nil
	}
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(t, "-")
	if neg {
		t = t[1:]
	} else {
		t = strings.TrimPrefix(t, "+")
	}
	n, err := strconv.ParseUint(t, 10, 64)
	if neg {
		n = -n
	}
	return n, err //nolint:wrapcheck // the message names the resource
}

// pidOf reads a process ID.
func pidOf(s string) (int, error) {
	if t := strings.TrimLeft(s, " \t\n\v\f\r"); len(t) > 1 && t[0] == '-' && t[1] >= '0' && t[1] <= '9' {
		return 0, syscall.ERANGE
	}
	n, err := ulopt.Uint(s, math.MaxInt32)
	if err == nil && n == 0 {
		err = syscall.ERANGE
	}
	return int(n), err //nolint:wrapcheck // an error number
}

// limitText returns the limit n as the table shows it.
func limitText(n uint64) string {
	if n == applet.NoLimit {
		return "unlimited"
	}
	return strconv.FormatUint(n, 10)
}

// column is a column of the table.
type column struct {
	smartcols.Column
	value func(r *resource, l limits) string
}

// table holds the columns in their default order.
var table = []column{
	{smartcols.Column{Name: "RESOURCE"}, func(r *resource, _ limits) string { return r.name }},
	{smartcols.Column{Name: "DESCRIPTION"}, func(r *resource, _ limits) string { return r.text }},
	{smartcols.Column{Name: "SOFT", Right: true}, func(_ *resource, l limits) string { return limitText(l.soft) }},
	{smartcols.Column{Name: "HARD", Right: true}, func(_ *resource, l limits) string { return limitText(l.hard) }},
	{smartcols.Column{Name: "UNITS"}, func(r *resource, _ limits) string { return r.unit }},
}

// columnID returns the number of the column name, or -1.
func columnID(name string) int {
	for i := range table {
		if strings.EqualFold(table[i].Name, name) {
			return i
		}
	}
	return -1
}
