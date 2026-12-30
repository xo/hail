// Package choom is the applet choom, which follows choom of util-linux (D47,
// D51). It shows and changes how soon Linux ends a process when it has no
// memory left, or runs a program with another value. The part OOMScores of the
// host reads and sets the value, and the runner gives it to a program (D57).
package choom

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/wrap"
	"github.com/xo/ox"
)

// Choom is the applet choom.
var Choom = &applet.Command{Name: "choom", Run: run}

// run runs choom.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var pid, adjust int
	var hasAdjust bool
	argv, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage: "show or change how soon Linux ends a process when it has no memory left\n\n" +
			"NUM is from -1000 to 1000. Linux never ends a process with -1000.",
		Operands:      "[COMMAND [ARG]...]",
		StopAtOperand: true,
		Flags: ox.Flags().
			Var("adjust", "set the adjustment of the score to NUM", ox.HookT, ox.Short("n"), ox.Spec("NUM"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := number(s)
				if err != nil {
					ulopt.NumberError(inv, "invalid adjust argument", quotestyle.Terminal(inv, 2, s), err)
					return &applet.Stop{Status: 1}
				}
				adjust, hasAdjust = n, true
				return nil
			})).
			Var("pid", "show or change the process PID", ox.HookT, ox.Short("p"), ox.Spec("PID"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := number(s)
				if err == nil && n <= 0 {
					err = syscall.ERANGE
				}
				if err != nil {
					ulopt.NumberError(inv, "invalid PID argument", quotestyle.Terminal(inv, 2, s), err)
					return &applet.Stop{Status: 1}
				}
				pid = n
				return nil
			})),
	})
	if !ok {
		return res
	}
	switch {
	case pid != 0 && len(argv) > 0:
		return ulopt.Usage(inv, "invalid argument: %s", quotestyle.Terminal(inv, 2, argv[0]))
	case pid == 0 && len(argv) == 0:
		return ulopt.Usage(inv, "no PID or COMMAND specified")
	case pid == 0 && !hasAdjust:
		return ulopt.Usage(inv, "no OOM score adjust value specified")
	}
	scores := inv.Host.OOMScores
	if scores == nil {
		inv.Errorf("this system has no OOM scores, which only Linux has")
		return applet.Exit(1)
	}
	if pid == 0 {
		return exec(ctx, inv, argv, adjust)
	}
	score, old, err := scores.OOMScore(pid)
	if err != nil {
		what := "score"
		if hasAdjust {
			what = "score adjust"
		}
		inv.Errorf("failed to read OOM %s value: %s", what, errorText(err))
		return applet.Exit(1)
	}
	text := fmt.Sprintf("pid %d's current OOM score: %d\npid %d's current OOM score adjust value: %d\n", pid, score, pid, old)
	if hasAdjust {
		if err := scores.SetOOMAdjust(pid, adjust); err != nil {
			inv.Errorf("failed to set score adjust value: %s", errorText(err))
			return applet.Exit(1)
		}
		text = fmt.Sprintf("pid %d's OOM score adjust value changed from %d to %d\n", pid, old, adjust)
	}
	if _, err := inv.Stdout.Write([]byte(text)); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// exec runs the program argv with the adjustment adjust.
func exec(ctx context.Context, inv *applet.Invocation, argv []string, adjust int) applet.Result {
	attr := applet.ProcAttr{Replace: true}
	attr.Settings.SetOOMScore, attr.Settings.OOMScore = true, adjust
	res, err := wrap.Run(ctx, inv, argv, attr)
	if err == nil {
		return res
	}
	if ae, ok := wrap.Setting(err); ok {
		inv.Errorf("failed to set score adjust value: %s", errorText(ae.Err))
		return applet.Exit(1)
	}
	quotestyle.Errorf(inv, "failed to execute %s: %s", argv[0], errorText(err))
	if errors.Is(err, wrap.ErrNoRunner) {
		return applet.Exit(wrap.StatusCannot)
	}
	return applet.Exit(wrap.Status(err))
}

// number reads s as strtos32_or_err of util-linux does: a decimal number of 32
// bits, with a sign or without one.
func number(s string) (int, error) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	n, err := strconv.ParseInt(t, 10, 64)
	switch {
	case errors.Is(err, strconv.ErrRange), err == nil && (n < math.MinInt32 || n > math.MaxInt32):
		return 0, syscall.ERANGE
	case err != nil:
		return 0, syscall.EINVAL
	}
	return int(n), nil
}

// errorText returns the text of the error err.
func errorText(err error) string { return applet.ErrorText(applet.Unwrap(err)) }
