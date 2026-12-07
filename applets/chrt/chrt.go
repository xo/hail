// Package chrt is the applet chrt, which follows chrt of util-linux (D47,
// D51). It runs a program with a scheduling policy and priority, or shows
// and sets the policy of a process that runs. In a whole process, the
// program replaces the process, as D57 says.
package chrt

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/hail/proc"
	"github.com/xo/ox"
)

// Chrt is the applet chrt.
var Chrt = &applet.Command{Name: "chrt", Run: run}

// The policies of Linux.
const (
	schedOther    = 0
	schedFIFO     = 1
	schedRR       = 2
	schedBatch    = 3
	schedIdle     = 5
	schedDeadline = 6
	schedExt      = 7
)

// policy is a scheduling policy, with its name and its range of
// priorities.
type policy struct {
	value    int
	name     string
	min, max int
}

// policies holds the policies in the order of chrt --max.
var policies = []policy{
	{schedOther, "SCHED_OTHER", 0, 0},
	{schedFIFO, "SCHED_FIFO", 1, 99},
	{schedRR, "SCHED_RR", 1, 99},
	{schedBatch, "SCHED_BATCH", 0, 0},
	{schedIdle, "SCHED_IDLE", 0, 0},
	{schedDeadline, "SCHED_DEADLINE", 0, 0},
	{schedExt, "SCHED_EXT", 0, 0},
}

// policyOf returns the policy of the value v.
func policyOf(v int) policy {
	for _, p := range policies {
		if p.value == v {
			return p
		}
	}
	return policy{value: v, name: "unknown"}
}

// options holds what the flags of chrt ask for.
type options struct {
	policy, polGiven, all, max, pid, reset, verbose bool
	value                                           int
	runtime, period, deadline                       uint64
}

// run runs chrt.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := options{value: schedRR}
	setPolicy := func(v int) func(*ox.Context) {
		return func(*ox.Context) {
			o.value, o.polGiven = v, true
		}
	}
	var runtimeText, periodText, deadlineText string
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with a scheduling policy, or show and set the policy of a process",
		Operands:      "[PRIORITY] COMMAND [ARG]... | -p [PRIORITY] PID",
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags: ox.Flags().
			Bool("all-tasks", "act on every thread of the process", ox.Short("a"), ox.Bind(&o.all)).
			Hook("batch", "use the policy SCHED_BATCH", setPolicy(schedBatch), ox.Short("b")).
			Hook("deadline", "use the policy SCHED_DEADLINE", setPolicy(schedDeadline), ox.Short("d")).
			Hook("ext", "use the policy SCHED_EXT", setPolicy(schedExt), ox.Short("e")).
			Hook("fifo", "use the policy SCHED_FIFO", setPolicy(schedFIFO), ox.Short("f")).
			Hook("idle", "use the policy SCHED_IDLE", setPolicy(schedIdle), ox.Short("i")).
			Hook("other", "use the policy SCHED_OTHER", setPolicy(schedOther), ox.Short("o")).
			Hook("rr", "use the policy SCHED_RR, the default", setPolicy(schedRR), ox.Short("r")).
			Bool("reset-on-fork", "give the children of the program the default policy", ox.Short("R"), ox.Bind(&o.reset)).
			String("sched-runtime", "the runtime of SCHED_DEADLINE, in nanoseconds", ox.Short("T"), ox.Spec("NS"), ox.Bind(&runtimeText)).
			String("sched-period", "the period of SCHED_DEADLINE, in nanoseconds", ox.Short("P"), ox.Spec("NS"), ox.Bind(&periodText)).
			String("sched-deadline", "the deadline of SCHED_DEADLINE, in nanoseconds", ox.Short("D"), ox.Spec("NS"), ox.Bind(&deadlineText)).
			Bool("max", "show the range of priorities of each policy", ox.Short("m"), ox.Bind(&o.max)).
			Bool("pid", "act on the process PID that runs", ox.Short("p"), ox.Bind(&o.pid)).
			Bool("verbose", "show the policy after a change", ox.Short("v"), ox.Bind(&o.verbose)),
	})
	if !ok {
		return res
	}
	for _, t := range []struct {
		text, name string
		v          *uint64
	}{{runtimeText, "runtime", &o.runtime}, {periodText, "period", &o.period}, {deadlineText, "deadline", &o.deadline}} {
		if t.text == "" {
			continue
		}
		n, err := strconv.ParseUint(t.text, 10, 64)
		if err != nil {
			inv.Errorf("invalid %s argument: '%s'", t.name, t.text)
			return applet.Exit(1)
		}
		*t.v = n
	}
	if o.max {
		return showMax(inv)
	}
	if len(operands) == 0 {
		return inv.Usage(1, "too few arguments")
	}
	if o.pid && !(o.polGiven && len(operands) == 1 && noPriority(o.value)) {
		return runPid(inv, &o, operands)
	}
	prio := 0
	if n, err := strconv.ParseInt(operands[0], 10, 32); err == nil && len(operands) > 1 {
		prio, operands = int(n), operands[1:]
	} else if errors.Is(err, strconv.ErrRange) && len(operands) > 1 {
		inv.Errorf("invalid priority argument: '%s': %s", operands[0], applet.ErrorText(syscall.ERANGE))
		return applet.Exit(1)
	} else if !noPriority(o.value) {
		if len(operands) == 1 && err == nil {
			inv.Errorf("no command or priority specified")
		} else {
			inv.Errorf("policy %s requires a priority argument", policyOf(o.value).name)
		}
		return applet.Exit(1)
	}
	if !inRange(o.value, prio) {
		inv.Errorf("unsupported priority value for the policy: %d: see --max for valid range", prio)
		return applet.Exit(1)
	}
	if o.all {
		inv.Errorf("cannot obtain the list of tasks: %s", applet.ErrorText(syscall.ENOENT))
		return applet.Exit(1)
	}
	attr := applet.ProcAttr{Replace: true}
	attr.Settings.Sched = o.sched(prio)
	res, err := wrap.Run(ctx, inv, operands, attr)
	if err == nil {
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		inv.Errorf("failed to set pid 0's policy: %s", applet.ErrorText(ae.Err))
		return applet.Exit(1)
	}
	inv.Errorf("failed to execute %s: %s", operands[0], applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// sched returns the policy that o asks for, with the priority prio.
func (o *options) sched(prio int) *proc.Sched {
	return &proc.Sched{
		Policy: o.value, Priority: prio, ResetOnFork: o.reset,
		Runtime: o.runtime, Deadline: o.deadline, Period: o.period,
	}
}

// noPriority reports whether the policy v runs without a priority.
func noPriority(v int) bool {
	return v != schedFIFO && v != schedRR
}

// inRange reports whether prio is a priority of the policy v.
func inRange(v, prio int) bool {
	p := policyOf(v)
	return prio >= p.min && prio <= p.max
}

// showMax writes the range of priorities of each policy.
func showMax(inv *applet.Invocation) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	for _, p := range policies {
		fmt.Fprintf(out, "%s min/max priority\t: %d/%d\n", p.name, p.min, p.max)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// runPid shows the policy of a process, and sets it when a priority comes
// before the process ID. util-linux reads the process ID from the last
// argument.
func runPid(inv *applet.Invocation, o *options, operands []string) applet.Result {
	last := inv.Args[len(inv.Args)-1]
	pid, err := strconv.Atoi(last)
	if err != nil || pid < 0 || strings.TrimLeft(last, "0123456789") != "" {
		inv.Errorf("invalid PID argument: '%s'", last)
		return applet.Exit(1)
	}
	set := len(operands) > 1
	prio := 0
	if set {
		n, err := strconv.ParseInt(operands[0], 10, 32)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) {
				inv.Errorf("invalid priority argument: '%s': %s", operands[0], applet.ErrorText(syscall.ERANGE))
			} else {
				inv.Errorf("invalid priority argument: '%s'", operands[0])
			}
			return applet.Exit(1)
		}
		prio = int(n)
		if !inRange(o.value, prio) {
			inv.Errorf("unsupported priority value for the policy: %d: see --max for valid range", prio)
			return applet.Exit(1)
		}
	}
	sched := inv.Host.Sched
	if sched == nil {
		inv.Errorf("failed to get pid %d's policy: %s", pid, applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(1)
	}
	tids := []int{pid}
	if o.all {
		t, err := threads(inv, pid)
		if err != nil {
			inv.Errorf("cannot obtain the list of tasks: %s", applet.ErrorText(err))
			return applet.Exit(1)
		}
		tids = t
	}
	out := bufio.NewWriter(inv.Stdout)
	for _, tid := range tids {
		if !set || o.verbose {
			if !show(inv, out, tid, "current") {
				return applet.Exit(1)
			}
		}
		if !set {
			continue
		}
		if err := sched.SetPolicy(tid, *o.sched(prio)); err != nil {
			_ = out.Flush()
			inv.Errorf("failed to set pid %d's policy: %s", tid, applet.ErrorText(err))
			return applet.Exit(1)
		}
		if o.verbose && !show(inv, out, tid, "new") {
			return applet.Exit(1)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// show writes the policy of the thread pid. It writes the error and
// returns false when it cannot read it.
func show(inv *applet.Invocation, out *bufio.Writer, pid int, which string) bool {
	s, err := inv.Host.Sched.Policy(pid)
	if err != nil {
		_ = out.Flush()
		inv.Errorf("failed to get pid %d's policy: %s", pid, applet.ErrorText(err))
		return false
	}
	name := policyOf(s.Policy).name
	if s.ResetOnFork {
		name += "|SCHED_RESET_ON_FORK"
	}
	fmt.Fprintf(out, "pid %d's %s scheduling policy: %s\n", pid, which, name)
	fmt.Fprintf(out, "pid %d's %s scheduling priority: %d\n", pid, which, s.Priority)
	switch s.Policy {
	case schedOther, schedBatch:
		fmt.Fprintf(out, "pid %d's %s runtime parameter: %d\n", pid, which, s.Runtime)
	case schedDeadline:
		fmt.Fprintf(out, "pid %d's %s runtime/deadline/period parameters: %d/%d/%d\n", pid, which, s.Runtime, s.Deadline, s.Period)
	}
	return true
}

// threads returns the threads of the process pid, the names of its
// folder task in /proc.
func threads(inv *applet.Invocation, pid int) ([]int, error) {
	fsys, dir, err := inv.Resolve("/proc/" + strconv.Itoa(pid) + "/task")
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var tids []int
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			tids = append(tids, n)
		}
	}
	return tids, nil
}
