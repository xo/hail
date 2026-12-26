//go:build unix && !linux && !darwin && !freebsd && !netbsd && !(openbsd && (amd64 || arm64 || riscv64))

package sigdie

import (
	"os/signal"
	"syscall"
)

// Default gives the signal n the action that hail started with, which
// os/signal can give here. golang.org/x/sys/unix has no sigaction for this
// system.
func Default(n int) {
	signal.Reset(syscall.Signal(n))
}
