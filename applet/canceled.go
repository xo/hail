package applet

import (
	"context"
	"errors"
	"syscall"
)

// SignalCause is the cause of the end of the context of an applet that a
// signal to its job stops (D49). hail gives it to context.WithCancelCause.
type SignalCause struct {
	Signal syscall.Signal
}

func (e *SignalCause) Error() string {
	return "stopped by " + e.Signal.String()
}

// Canceled returns the result of an applet that stops because its context
// ctx ended. When the cause is a [SignalCause], the applet ends by that
// signal. Otherwise it ends with the status 1.
func Canceled(ctx context.Context) Result {
	var sc *SignalCause
	if errors.As(context.Cause(ctx), &sc) {
		return Killed(sc.Signal)
	}
	return Exit(1)
}
