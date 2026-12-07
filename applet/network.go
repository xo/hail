package applet

import (
	"context"
	"io"
	"os"
)

// Network opens connections, for logger.
type Network interface {
	// Dial connects to address on the network network, such as "udp",
	// "tcp", "unixgram" or "unix", as net.Dial does.
	Dial(ctx context.Context, network, address string) (io.WriteCloser, error)
}

// TimeSync is a [Clock] that also says whether the clock of the system is
// kept in step with a time server, as adjtimex(2) says, for the field
// timeQuality of logger.
type TimeSync interface {
	// Synced reports whether the clock is in step, and the largest error
	// of the clock in microseconds. ok is false when the system does not
	// say.
	Synced() (synced bool, maxError int64, ok bool)
}

// PID returns the ID of the process that runs the applet. An applet in the
// shell runs in the process of hail.
func (inv *Invocation) PID() int {
	return os.Getpid()
}
