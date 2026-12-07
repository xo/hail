// Package taskset is the applet taskset, which follows taskset of
// util-linux (D47, D51). It runs a program with a CPU affinity, or shows
// and sets the affinity of a process that runs. In a whole process, the
// program replaces the process, as D57 says.
package taskset

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/ox"
)

// Taskset is the applet taskset.
var Taskset = &applet.Command{Name: "taskset", Run: run}

// maxCPUs is the number of processors that a mask can name, as the CPU
// set of the kernel interface holds them.
const maxCPUs = 1024

// options holds what the flags of taskset ask for.
type options struct {
	all, pid, list bool
}

// run runs taskset.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program with a CPU affinity, or show and set the affinity of a process",
		Operands:      "[MASK | CPU-LIST] [PID | COMMAND [ARG]...]",
		StopAtOperand: true,
		HelpShort:     "h",
		VersionShort:  "V",
		Flags: ox.Flags().
			Bool("all-tasks", "act on every thread of the process", ox.Short("a"), ox.Bind(&o.all)).
			Bool("pid", "act on the process PID that runs", ox.Short("p"), ox.Bind(&o.pid)).
			Bool("cpu-list", "read and show a list of processors, as 0,5,7,9-11, and not a mask", ox.Short("c"), ox.Bind(&o.list)),
	})
	if !ok {
		return res
	}
	if o.pid {
		return runPid(inv, &o, operands)
	}
	if len(operands) < 2 {
		return inv.Usage(1, "bad usage")
	}
	cpus, ok := parse(inv, &o, operands[0])
	if !ok {
		return applet.Exit(1)
	}
	attr := applet.ProcAttr{Replace: true}
	attr.Settings.CPUs = cpus
	argv := operands[1:]
	res, err := wrap.Run(ctx, inv, argv, attr)
	if err == nil {
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		inv.Errorf("failed to set pid %d's affinity: %s", ae.Pid, applet.ErrorText(ae.Err))
		return applet.Exit(1)
	}
	inv.Errorf("failed to execute %s: %s", argv[0], applet.ErrorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// runPid shows the affinity of a process, and sets it when a mask comes
// before the process ID. util-linux reads the process ID from the last
// argument.
func runPid(inv *applet.Invocation, o *options, operands []string) applet.Result {
	last := inv.Args[len(inv.Args)-1]
	pid, err := strconv.Atoi(last)
	if err != nil || pid < 0 || strings.TrimLeft(last, "0123456789") != "" {
		inv.Errorf("invalid PID argument: '%s'", last)
		return applet.Exit(1)
	}
	if len(operands) > 2 {
		return inv.Usage(1, "bad usage")
	}
	var cpus []uint64
	if len(operands) == 2 {
		var ok bool
		if cpus, ok = parse(inv, o, operands[0]); !ok {
			return applet.Exit(1)
		}
	}
	sched := inv.Host.Sched
	if sched == nil {
		inv.Errorf("failed to get pid %d's affinity: %s", pid, applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(1)
	}
	tids := []int{pid}
	if o.all {
		if t, err := threads(inv, pid); err == nil {
			tids = t
		}
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	for _, tid := range tids {
		shown := tid
		if shown == 0 {
			shown = os.Getpid()
		}
		cur, err := sched.Affinity(tid)
		if err != nil {
			_ = out.Flush()
			inv.Errorf("failed to get pid %d's affinity: %s", shown, applet.ErrorText(err))
			return applet.Exit(1)
		}
		write(out, o, shown, "current", cur)
		if cpus == nil {
			continue
		}
		if err := sched.SetAffinity(tid, cpus); err != nil {
			_ = out.Flush()
			inv.Errorf("failed to set pid %d's affinity: %s", shown, applet.ErrorText(err))
			status = 1
		}
		cur, err = sched.Affinity(tid)
		if err != nil {
			_ = out.Flush()
			inv.Errorf("failed to get pid %d's affinity: %s", shown, applet.ErrorText(err))
			return applet.Exit(1)
		}
		write(out, o, shown, "new", cur)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// write writes the affinity cpus of the process pid, as a mask or as a
// list.
func write(out *bufio.Writer, o *options, pid int, which string, cpus []uint64) {
	if o.list {
		fmt.Fprintf(out, "pid %d's %s affinity list: %s\n", pid, which, List(cpus))
		return
	}
	fmt.Fprintf(out, "pid %d's %s affinity mask: %s\n", pid, which, Mask(cpus))
}

// threads returns the threads of the process pid, the names of its
// folder task in /proc.
func threads(inv *applet.Invocation, pid int) ([]int, error) {
	if pid == 0 {
		pid = os.Getpid()
	}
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
	slices.Sort(tids)
	return tids, nil
}

// parse reads the mask or the list s, and writes its error.
func parse(inv *applet.Invocation, o *options, s string) ([]uint64, bool) {
	if o.list {
		cpus, ok := ParseList(s)
		if !ok {
			inv.Errorf("failed to parse CPU list: %s", s)
		}
		return cpus, ok
	}
	cpus, ok := ParseMask(s)
	if !ok {
		inv.Errorf("failed to parse CPU mask: %s", s)
	}
	return cpus, ok
}

// ParseMask reads a mask of processors in hexadecimal, with or without
// 0x, as util-linux reads it. Commas are left out. A processor beyond the
// largest set is left out too.
func ParseMask(s string) ([]uint64, bool) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	cpus := make([]uint64, maxCPUs/64)
	bit := 0
	for i := len(s) - 1; i >= 0; i-- {
		c := s[i]
		if c == ',' {
			continue
		}
		v, err := strconv.ParseUint(string(c), 16, 8)
		if err != nil {
			return nil, false
		}
		for b := range 4 {
			if v&(1<<b) != 0 && bit+b < maxCPUs {
				cpus[(bit+b)/64] |= 1 << ((bit + b) % 64)
			}
		}
		bit += 4
	}
	return cpus, true
}

// ParseList reads a list of processors, as 0,5,7,9-11 or 0-10:2, as
// util-linux reads it.
func ParseList(s string) ([]uint64, bool) {
	cpus := make([]uint64, maxCPUs/64)
	for _, part := range strings.Split(s, ",") {
		rng, step, hasStep := strings.Cut(part, ":")
		lo, hi, hasHi := strings.Cut(rng, "-")
		a, ok1 := number(lo)
		b, ok2 := a, true
		if hasHi {
			b, ok2 = number(hi)
		}
		st, ok3 := 1, true
		if hasStep {
			st, ok3 = number(step)
		}
		if !ok1 || !ok2 || !ok3 || st == 0 || b < a || hasStep && !hasHi {
			return nil, false
		}
		for c := a; c <= b; c += st {
			if c >= maxCPUs {
				return nil, false
			}
			cpus[c/64] |= 1 << (c % 64)
		}
	}
	return cpus, true
}

// number reads a decimal number of digits only.
func number(s string) (int, bool) {
	if s == "" || strings.TrimLeft(s, "0123456789") != "" || len(s) > 9 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// Mask writes the processors cpus as a mask in hexadecimal, without
// leading zeros.
func Mask(cpus []uint64) string {
	var b strings.Builder
	for i := len(cpus) - 1; i >= 0; i-- {
		if b.Len() == 0 {
			if cpus[i] != 0 {
				b.WriteString(strconv.FormatUint(cpus[i], 16))
			}
			continue
		}
		fmt.Fprintf(&b, "%016x", cpus[i])
	}
	if b.Len() == 0 {
		return "0"
	}
	return b.String()
}

// List writes the processors cpus as a list, with a range for each run of
// three or more processors that follow each other.
func List(cpus []uint64) string {
	var parts []string
	n := len(cpus) * 64
	set := func(c int) bool {
		return c < n && cpus[c/64]&(1<<(c%64)) != 0
	}
	for c := 0; c < n; c++ {
		if !set(c) {
			continue
		}
		e := c
		for set(e + 1) {
			e++
		}
		switch e - c {
		case 0:
			parts = append(parts, strconv.Itoa(c))
		case 1:
			parts = append(parts, strconv.Itoa(c), strconv.Itoa(e))
		default:
			parts = append(parts, strconv.Itoa(c)+"-"+strconv.Itoa(e))
		}
		c = e
	}
	return strings.Join(parts, ",")
}
