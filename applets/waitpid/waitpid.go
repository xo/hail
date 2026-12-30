// Package waitpid is the applet waitpid, which follows waitpid of util-linux
// (D47, D51). It waits until processes end that are no children of it. The
// system tells it through the part Exits of the host, so waitpid does not look
// for the processes again and again.
package waitpid

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/ox"
)

// Waitpid is the applet waitpid.
var Waitpid = &applet.Command{Name: "waitpid", Run: run}

// The statuses of waitpid beside 0 and 1.
const (
	statusUnsupported = 2
	statusTimeout     = 3
)

// slice is the longest time of one wait. waitpid looks at its context after it.
const slice = 100 * time.Millisecond

// target is one operand.
type target struct {
	pid int
	// inode is the number of the file of the process, or 0 for any.
	inode uint64
}

// run runs waitpid.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var (
		verbose, exited bool
		count           uint64
		timeout         time.Duration
	)
	ops, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "wait until processes end",
		Operands: "PID[:INODE]...",
		Flags: ox.Flags().
			Bool("verbose", "show each process that ends", ox.Short("v"), ox.Bind(&verbose)).
			Var("timeout", "wait at most SECONDS, and end with the status 3 after that", ox.HookT, ox.Short("t"), ox.Spec("SECONDS"), ox.Default(func(_ *ox.Context, s string) error {
				f, err := strconv.ParseFloat(inv.Numbers().Swap(s), 64)
				if err != nil && !errors.Is(err, strconv.ErrRange) || math.IsNaN(f) {
					quotestyle.Errorf(inv, "invalid timeout: '%s'", s)
					return &applet.Stop{Status: 1}
				}
				if f < 0 || f > math.MaxInt64/float64(time.Second)/2 {
					inv.Errorf("could not set timer: %s", applet.ErrorText(syscall.EINVAL))
					return &applet.Stop{Status: 1}
				}
				timeout = time.Duration(f * float64(time.Second))
				return nil
			})).
			Bool("exited", "accept a PID whose process ended already", ox.Short("e"), ox.Bind(&exited)).
			Var("count", "wait until COUNT of the processes end", ox.HookT, ox.Short("c"), ox.Spec("COUNT"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := ulopt.Uint(s, math.MaxInt32)
				if err == nil && n == 0 {
					err = syscall.ERANGE
				}
				if err != nil {
					ulopt.NumberError(inv, "invalid count", s, err)
					return &applet.Stop{Status: 1}
				}
				count = n
				return nil
			})),
	})
	if !ok {
		return res
	}
	if count > 0 && exited {
		inv.Errorf("options --count and --exited cannot be combined")
		return applet.Exit(1)
	}
	if len(ops) == 0 {
		inv.Errorf("no PIDs specified")
		return applet.Exit(1)
	}
	if count > uint64(len(ops)) {
		inv.Errorf("can't wait for %d of %d PIDs", count, len(ops))
		return applet.Exit(1)
	}
	targets := make([]target, len(ops))
	for i, s := range ops {
		t, err := parseTarget(s)
		if err != nil {
			quotestyle.Errorf(inv, "failed to parse PID argument '%s': %s", s, applet.ErrorText(err))
			return applet.Exit(1)
		}
		targets[i] = t
	}
	if inv.Host.Exits == nil {
		return unsupported(inv)
	}
	set, err := inv.Host.Exits.Watch()
	if err != nil {
		return failed(inv, "could not wait for processes", err)
	}
	defer set.Close()
	var pids []int
	for _, t := range targets {
		inode, err := set.Add(t.pid)
		switch {
		case err == nil && t.inode != 0 && inode == 0:
			inv.Errorf("this system has no inode for a process, so PID:INODE does not work")
			return applet.Exit(statusUnsupported)
		case err == nil && t.inode != 0 && inode != t.inode:
			err = syscall.ESRCH
		}
		if errors.Is(err, syscall.ESRCH) && exited {
			if verbose {
				inv.Errorf("PID %d has exited, skipping", t.pid)
			}
			if t.inode != 0 && inode != 0 {
				// The set holds another process with that PID.
				pids = append(pids, 0)
			}
			continue
		}
		if err != nil {
			return failed(inv, fmt.Sprintf("could not open PID %d", t.pid), err)
		}
		pids = append(pids, t.pid)
	}
	left := 0
	for _, pid := range pids {
		if pid != 0 {
			left++
		}
	}
	if count > 0 {
		left = int(count)
	}
	return wait(ctx, inv, set, pids, left, timeout, verbose)
}

// wait waits until left processes of set end, but not longer than timeout. pids
// holds the process ID of each number of the set, or 0 for a process that does
// not count.
func wait(ctx context.Context, inv *applet.Invocation, set applet.ExitSet, pids []int, left int, timeout time.Duration, verbose bool) applet.Result {
	end := inv.Now().Add(timeout)
	for left > 0 {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		d := slice
		if timeout > 0 {
			d = min(d, max(end.Sub(inv.Now()), 0))
		}
		ended, err := set.Wait(d)
		if err != nil {
			return failed(inv, "could not wait for processes", err)
		}
		for _, i := range ended {
			if left == 0 || pids[i] == 0 {
				continue
			}
			left--
			if verbose {
				if _, err := fmt.Fprintf(inv.Stdout, "PID %d finished\n", pids[i]); err != nil {
					return inv.WriteError(err)
				}
			}
		}
		if len(ended) == 0 && timeout > 0 && !inv.Now().Before(end) {
			if verbose {
				if _, err := fmt.Fprintln(inv.Stdout, "Timeout expired"); err != nil {
					return inv.WriteError(err)
				}
			}
			return applet.Exit(statusTimeout)
		}
	}
	return applet.Exit(0)
}

// failed writes the message what with the error err.
func failed(inv *applet.Invocation, what string, err error) applet.Result {
	if errors.Is(err, errors.ErrUnsupported) {
		return unsupported(inv)
	}
	inv.Errorf("%s: %s", what, applet.ErrorText(err))
	return applet.Exit(1)
}

// unsupported says that the system cannot wait for a process that is no child.
func unsupported(inv *applet.Invocation) applet.Result {
	inv.Errorf("this system does not tell when a process ends that is not a child")
	return applet.Exit(statusUnsupported)
}

// parseTarget reads an operand, a process ID with or without the number of the
// file of the process.
func parseTarget(s string) (target, error) {
	p, inode, both := strings.Cut(s, ":")
	n, err := number(p, math.MaxInt32)
	if err != nil {
		return target{}, err
	}
	t := target{pid: int(n)}
	if both {
		if t.inode, err = number(inode, math.MaxUint64); err != nil {
			return target{}, err
		}
	}
	return t, nil
}

// number reads s as a number from 1 to limit.
func number(s string, limit uint64) (uint64, error) {
	if t := strings.TrimLeft(s, " \t\n\v\f\r"); len(t) > 1 && t[0] == '-' && t[1] >= '0' && t[1] <= '9' {
		return 0, syscall.ERANGE
	}
	n, err := ulopt.Uint(s, limit)
	if err != nil {
		return 0, err //nolint:wrapcheck // an error number
	}
	if n == 0 {
		return 0, syscall.ERANGE
	}
	return n, nil
}
