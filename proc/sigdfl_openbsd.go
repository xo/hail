package proc

import (
	"syscall"

	"github.com/xo/hail/internal/sigdie"
)

// setDefault gives the signal sig of the process its default action:
// os/signal gives back the action that the process started with, which can be
// to ignore the signal.
func setDefault(sig syscall.Signal) {
	sigdie.Default(int(sig))
}
