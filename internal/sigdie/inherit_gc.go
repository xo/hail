//go:build unix && !tinygo

package sigdie

import (
	"os/signal"
	"syscall"
)

// ignoreAgain makes the process ignore the signal sig.
func ignoreAgain(sig syscall.Signal) {
	signal.Ignore(sig)
}
