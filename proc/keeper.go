package proc

// A keeper is a copy of hail that stands for a job of the shell. The job
// runs in hail, on goroutines (D6), and has no process of its own. The
// keeper gives it one: its process ID is the $! of the job, so that another
// program can see the job and send it a signal, and in a shell with job
// control its process group is the group of the job, which every program of
// the job joins. The keeper sends each signal that it gets to hail, which
// gives it to the job. A signal that stops the keeper stops the job, as hail
// sees the stop when it waits for the keeper.

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// keeperArg follows starterArg in the arguments of a copy of hail that is a
// keeper.
const keeperArg = "keep"

// Keeper is a copy of hail that stands for a job.
type Keeper struct {
	// Process is the keeper. Wait for it with WaitChange until it ends.
	*Process
	// Signals gives each signal that the keeper got, in order. It closes
	// when the keeper ends. A 0 answers a call of Flush.
	Signals <-chan syscall.Signal

	// ctl is the end of the pipe that the keeper reads. When it closes,
	// the keeper ends with status 0.
	ctl *os.File
}

// StartKeeper starts a keeper from the copy of hail at attr.Starter. The
// keeper gets the process group of attr, and no other attribute: it starts
// with no descriptor of hail but its two pipes.
func StartKeeper(attr *Attr) (*Keeper, error) {
	if attr == nil || attr.Starter == "" {
		return nil, errors.New("starting a keeper: no copy of hail to start")
	}
	return startKeeper(attr)
}

// Release tells the keeper to end. The caller still waits for it.
func (k *Keeper) Release() {
	_ = k.ctl.Close()
}

// Flush asks the keeper to send each signal that it got before the call,
// and then a 0, on Signals. A stopped keeper answers when it goes on.
func (k *Keeper) Flush() error {
	if _, err := k.ctl.Write([]byte{keeperFlush}); err != nil {
		return fmt.Errorf("flushing a keeper: %w", err)
	}
	return nil
}

// keeperFlush is the byte that asks a keeper to flush its signals.
const keeperFlush = 'f'
