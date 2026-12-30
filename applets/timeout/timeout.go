// Package timeout is the applet timeout, which follows timeout of GNU
// coreutils (D47, D51). It runs its program through inv.Runner, in a process
// group of its own unless --foreground is given, and sends it a signal when
// the time runs out (D56). It then ends with status 124.
package timeout

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/internal/cformat"
	"github.com/xo/ox"
)

// Timeout is the applet timeout.
var Timeout = &applet.Command{Name: "timeout", Run: run}

// The statuses of timeout.
const (
	statusTimedOut = 124
	statusFail     = 125
	statusCannot   = 126
	statusNotFound = 127
)

// defaults returns the signals that the program gets with their default action,
// though the shell ignores them: the signal sig that ends the program, and
// those that GNU timeout sets for itself. A program that ignored sig runs on
// after its time.
func defaults(inv *applet.Invocation, sig syscall.Signal) []syscall.Signal {
	var sigs []syscall.Signal
	if sig != 0 {
		sigs = append(sigs, sig)
	}
	for _, name := range []string{"ALRM", "CHLD", "TTIN", "TTOU"} {
		if s, ok := signame.Parse(name); ok && s != sig {
			sigs = append(sigs, s)
		}
	}
	if inv.Whole {
		// A whole process has no starter, which sets the default action.
		return inv.Unignored(sigs...)
	}
	return sigs
}

// run runs timeout.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var (
		sigText, killText             string
		preserve, foreground, verbose bool
		quiet                         bool
	)
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:         "run a program, and end it when the time runs out",
		Operands:      "DURATION COMMAND [ARG]...",
		Status:        statusFail,
		StopAtOperand: true,
		Flags: ox.Flags().
			Bool("foreground", "leave the program in the process group of timeout, so that it can read the terminal", ox.Short("f"), ox.Bind(&foreground)).
			String("kill-after", "send KILL when the program still runs DURATION after the signal", ox.Short("k"), ox.Spec("DURATION"), ox.Bind(&killText)).
			Bool("preserve-status", "end with the status of the program, even when the time ran out", ox.Short("p"), ox.Bind(&preserve)).
			String("signal", "the signal to send when the time runs out, TERM by default", ox.Short("s"), ox.Spec("SIGNAL"), ox.Bind(&sigText)).
			Hook("quiet", "write no messages of timeout itself about the run", func(*ox.Context) { quiet, verbose = true, false }, ox.Short("q")).
			Hook("verbose", "tell on the standard error each signal that timeout sends", func(*ox.Context) { quiet, verbose = false, true }, ox.Short("v")),
	})
	if !ok {
		return res
	}
	sig := syscall.SIGTERM
	if sigText != "" {
		s, ok := signame.Parse(sigText)
		if !ok {
			return inv.Usage(statusFail, "%s: invalid signal", inv.Quote(sigText))
		}
		sig = s
	}
	var kill time.Duration
	l := inv.Numbers()
	if killText != "" {
		d, ok := duration(l.Either(killText))
		if !ok {
			return inv.Usage(statusFail, "invalid time interval %s", inv.Quote(killText))
		}
		kill = d
	}
	if len(operands) < 2 {
		return inv.Usage(statusFail, "")
	}
	limit, ok := duration(l.Either(operands[0]))
	if !ok {
		return inv.Usage(statusFail, "invalid time interval %s", inv.Quote(operands[0]))
	}
	argv := operands[1:]
	// say writes a message about the run. -q hides these messages, and not
	// those about the command line.
	say := func(format string, args ...any) {
		if !quiet {
			inv.Errorf(format, args...)
		}
	}
	ar, ok := inv.Runner.(applet.AttrRunner)
	if !ok {
		say("failed to run command %s: this build cannot run a program", inv.Quote(argv[0]))
		return applet.Exit(statusCannot)
	}
	sigs := make(chan syscall.Signal, 4)
	var err error
	task := applet.Go(func() {
		res, err = ar.RunAttr(ctx, inv, argv, applet.ProcAttr{NewGroup: !foreground, Default: defaults(inv, sig), Signals: sigs})
	})
	timedOut, killed := false, false
	timerC, stopTimer := after(limit)
	defer stopTimer()
	var killC <-chan time.Time
	var stopKill func()
	defer func() {
		if stopKill != nil {
			stopKill()
		}
	}()
wait:
	for {
		select {
		case <-task.Done():
			break wait
		case <-timerC:
			timerC = nil
			timedOut = true
			if verbose {
				say("sending signal %s to command %s", signame.Name(sig), inv.Quote(argv[0]))
			}
			if sig != 0 {
				sigs <- sig
			}
			if cont, ok := signame.Parse("CONT"); ok && sig != 0 && sig != syscall.SIGKILL && sig != cont {
				// A program that stopped, as one that read the terminal
				// from its own group, takes the signal once it goes on.
				sigs <- cont
			}
			if kill > 0 {
				var c <-chan time.Time
				c, stopKill = after(kill)
				killC = c
			}
		case <-killC:
			killC = nil
			killed = true
			if verbose {
				say("sending signal KILL to command %s", inv.Quote(argv[0]))
			}
			sigs <- syscall.SIGKILL
		}
	}
	if perr := task.Wait(); perr != nil {
		say("%v", perr)
		return applet.Exit(statusFail)
	}
	if err != nil {
		say("failed to run command %s: %s", inv.Quote(argv[0]), applet.ErrorText(err))
		if errors.Is(err, fs.ErrNotExist) {
			return applet.Exit(statusNotFound)
		}
		return applet.Exit(statusCannot)
	}
	switch {
	case !timedOut:
		return res
	case preserve:
		// GNU timeout exits with 128 and the signal, and does not end by
		// the signal.
		return applet.Exit(res.Status)
	case killed || sig == syscall.SIGKILL:
		// GNU timeout is in the group that gets KILL, and ends by it.
		return applet.Killed(syscall.SIGKILL)
	}
	return applet.Exit(statusTimedOut)
}

// after returns a channel that gets the time after d, and a function that
// stops the timer. A d of 0 never ends.
func after(d time.Duration) (<-chan time.Time, func()) {
	if d <= 0 {
		return nil, func() {}
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// duration reads a time interval as GNU timeout reads it: a floating point
// number, as strtod reads it, and an optional suffix s, m, h or d. A
// number past the range of a time.Duration is the largest one.
func duration(s string) (time.Duration, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	n := cformat.FloatPrefix(t)
	if n == 0 {
		return 0, false
	}
	num := t[:n]
	if l := strings.ToLower(num); strings.Contains(l, "0x") && !strings.Contains(l, "p") {
		num += "p0"
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) || math.IsNaN(v) || v < 0 {
		return 0, false
	}
	mult := 1.0
	switch rest := t[n:]; rest {
	case "", "s":
	case "m":
		mult = 60
	case "h":
		mult = 3600
	case "d":
		mult = 86400
	default:
		return 0, false
	}
	secs := v * mult
	if secs*1e9 >= math.MaxInt64 {
		return math.MaxInt64, true
	}
	d := time.Duration(secs * 1e9)
	if d == 0 && secs > 0 {
		// A positive time below a nanosecond still runs out.
		d = 1
	}
	return d, true
}
