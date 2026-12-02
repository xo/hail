//go:build tinygo && unix && !wasip2

package interp

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// pipeDrain receives SIGPIPE when no trap asks for it (leaveSignal).
var pipeDrain = sync.OnceValue(func() chan os.Signal {
	c := make(chan os.Signal, 1)
	go func() {
		for range c {
		}
	}()
	return c
})

// leaveSignal gives the signal sig back the action that it has as hail
// starts, after the hub caught or ignored it. os/signal already gave sig
// its default action. For SIGPIPE, hail keeps a handler that drops it, as
// main does at start-up: otherwise a write of a builtin to a pipe with no
// reader ends hail, and not only the subshell that wrote. signal.Ignore
// and signal.Reset take away that handler of main.
func leaveSignal(sig syscall.Signal, _ bool) {
	if sig == syscall.SIGPIPE {
		signal.Notify(pipeDrain(), sig)
	}
}
