//go:build js

package interp

// A web page runs hail and the page itself on one thread. Go hands the
// thread back to the event loop of the page only when every goroutine
// waits. So a loop that never waits, such as "while :; do :; done", would
// keep the page from giving hail the next key, and Ctrl-C could not stop
// it. The shell waits a moment from time to time, so that the page runs.

import (
	"sync/atomic"
	"time"
)

// yieldEvery is how many commands run between two looks at the clock, and
// yieldAfter how long the shell runs before it lets the page run.
const (
	yieldEvery = 256
	yieldAfter = 50 * time.Millisecond
)

var (
	// commands counts the commands since the last look at the clock.
	commands atomic.Uint32
	// lastYield is when the page last ran, in nanoseconds of the Unix
	// time.
	lastYield atomic.Int64
)

// yieldToHost lets the event loop of the page run, when the shell ran for
// yieldAfter since it last did.
func yieldToHost() {
	if commands.Add(1)%yieldEvery != 0 {
		return
	}
	now := time.Now().UnixNano()
	if now-lastYield.Load() < int64(yieldAfter) {
		return
	}
	// A goroutine that sleeps waits, and when all of them wait, the page
	// runs. The runtime of Go goes back to the page only when the next
	// timer is still ahead once every goroutine waits, so a sleep of a
	// nanosecond would not do.
	time.Sleep(time.Millisecond)
	lastYield.Store(time.Now().UnixNano())
}
