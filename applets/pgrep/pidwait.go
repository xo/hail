package pgrep

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/proc"
	"github.com/xo/hail/applets/internal/quotestyle"
)

// waitSlice is the longest time of one wait. pidwait looks at its context after
// it.
const waitSlice = 100 * time.Millisecond

// wait waits until each process of found ends.
func (m *matcher) wait(ctx context.Context, out *bufio.Writer, found []*proc.Proc) applet.Result {
	inv := m.inv
	noWait := func() applet.Result {
		inv.Errorf("this system does not tell when a process ends that is not a child")
		return applet.Exit(statusFailure)
	}
	if inv.Host.Exits == nil {
		return noWait()
	}
	set, err := inv.Host.Exits.Watch()
	if errors.Is(err, errors.ErrUnsupported) {
		return noWait()
	}
	if err != nil {
		inv.Errorf("cannot wait: %s", applet.ErrorText(err))
		return applet.Exit(statusFailure)
	}
	defer set.Close()
	if m.o.count {
		fmt.Fprintf(out, "%d\n", len(found))
	}
	// others holds the numbers in the set of processes that are not those
	// of found.
	others := map[int]bool{}
	n := 0
	for _, p := range found {
		if m.o.echo {
			fmt.Fprintf(out, "waiting for %s (pid %d)\n", quotestyle.Terminal(inv, 1, p.Comm), p.PID)
		}
		switch _, err := set.Add(p.PID); {
		case errors.Is(err, errors.ErrUnsupported):
			return noWait()
		case errors.Is(err, syscall.ESRCH):
			// The process ended in the meantime.
			continue
		case err != nil:
			inv.Errorf("opening pid %d failed: %s", p.PID, applet.ErrorText(err))
			continue
		}
		// The set holds the process that has the ID now. When that is
		// not the process that matched, the process that matched ended.
		if q, err := proc.Read(m.procs, p.PID); err != nil || q.Field(proc.FieldStart) != p.Field(proc.FieldStart) {
			others[n] = true
		}
		n++
	}
	m.warnLong(found)
	// The user sees the processes during the wait, and not after it.
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if n == 0 {
		return applet.Exit(statusNone)
	}
	for left := n - len(others); left > 0; {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		ended, err := set.Wait(waitSlice)
		if err != nil {
			inv.Errorf("cannot wait: %s", applet.ErrorText(err))
			return applet.Exit(statusFailure)
		}
		for _, i := range ended {
			if !others[i] {
				left--
			}
		}
	}
	return applet.Exit(statusMatch)
}
