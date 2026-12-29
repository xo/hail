//go:build (linux || (!tinygo && unix)) && !wasip2

package proc

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// keptSignals are the signals that a keeper catches and sends to hail. A
// signal that stops a process stops the keeper, which hail sees. Any other
// signal ends the keeper, which hail also sees.
var keptSignals = []syscall.Signal{
	syscall.SIGHUP, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGUSR1,
	syscall.SIGUSR2, syscall.SIGPIPE, syscall.SIGALRM, syscall.SIGTERM,
}

const (
	// ownSignal is the signal that a keeper sends itself for a flush. No
	// program sends it to end or to stop a job.
	ownSignal = syscall.SIGWINCH
	// ownPause is the time between the two that it sends.
	ownPause = 50 * time.Microsecond
)

// startKeeper starts the keeper with a pipe for its signals on descriptor
// 3, and the pipe that it reads on descriptor 4.
func startKeeper(attr *Attr) (*Keeper, error) {
	sigR, sigW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("starting a keeper: %w", err)
	}
	ctlR, ctlW, err := os.Pipe()
	if err != nil {
		_ = sigR.Close()
		_ = sigW.Close()
		return nil, fmt.Errorf("starting a keeper: %w", err)
	}
	ka := &Attr{
		Dir: "/",
		// A keeper needs one thread of the runtime of Go, and a script
		// can start many keepers.
		Env:     []string{"GOMAXPROCS=1"},
		Files:   []*os.File{nil, nil, nil, sigW, ctlR},
		Setpgid: attr.Setpgid,
		Pgid:    attr.Pgid,
	}
	p, err := start(starterPath(attr.Starter), []string{starterName, starterArg, keeperArg}, ka)
	_ = sigW.Close()
	_ = ctlR.Close()
	if err != nil {
		_ = sigR.Close()
		_ = ctlW.Close()
		return nil, fmt.Errorf("starting a keeper: %w", err)
	}
	// The keeper writes a 0 once it catches its signals, so that a signal
	// sent to it after StartKeeper returns reaches hail.
	var b [1]byte
	if _, err := io.ReadFull(sigR, b[:]); err != nil || b[0] != 0 {
		_ = sigR.Close()
		_ = ctlW.Close()
		_, _ = p.Wait()
		return nil, fmt.Errorf("starting a keeper: the keeper ended at once")
	}
	sigs := make(chan syscall.Signal, 16)
	go func() {
		defer close(sigs)
		defer func() { _ = sigR.Close() }()
		var b [1]byte
		for {
			if _, err := io.ReadFull(sigR, b[:]); err != nil {
				return
			}
			sigs <- syscall.Signal(b[0])
		}
	}()
	return &Keeper{Process: p, Signals: sigs, ctl: ctlW}, nil
}

// runKeeper is the keeper. It writes the number of each signal that it
// catches to descriptor 3, and ends when descriptor 4 ends, which is when
// hail releases it or ends itself.
func runKeeper() {
	out := os.NewFile(3, "signals")
	in := os.NewFile(4, "control")
	ch := make(chan os.Signal, 16)
	for _, sig := range keptSignals {
		signal.Notify(ch, sig)
	}
	own := make(chan os.Signal, 1)
	signal.Notify(own, ownSignal)
	if _, err := out.Write([]byte{0}); err != nil {
		os.Exit(0)
	}
	go func() {
		var b [1]byte
		for {
			if _, err := in.Read(b[:]); err != nil {
				os.Exit(0)
			}
			if b[0] != keeperFlush {
				continue
			}
			// A signal can wait in the system while this goroutine runs.
			// The system delivers one that the keeper sends itself after
			// it. A thread can also have taken a signal and not run its
			// handler yet, so the second one follows after a pause.
			for i := range 2 {
				if i > 0 {
					time.Sleep(ownPause)
				}
				if syscall.Kill(os.Getpid(), ownSignal) == nil {
					<-own
				}
			}
			// On Linux, this waits for a handler that did not run yet,
			// however long the pause was (W322).
			SettleSignals(keptSignals...)
			// signal.Stop returns after os/signal sent each signal that
			// the runtime took to its channels, ch too. The mark then
			// goes on ch after them.
			idle := make(chan os.Signal, 1)
			for _, sig := range keptSignals {
				signal.Notify(idle, sig)
			}
			signal.Stop(idle)
			ch <- keeperMark{}
		}
	}()
	for sig := range ch {
		n, _ := sig.(syscall.Signal)
		if _, ok := sig.(keeperMark); ok {
			n = 0
		}
		if _, err := out.Write([]byte{byte(n)}); err != nil {
			os.Exit(0)
		}
	}
}

// keeperMark goes on the channel of the signals of a keeper after the
// signals that wait there, for a flush. The keeper sends a 0 for it.
type keeperMark struct{}

// String implements [os.Signal].
func (keeperMark) String() string { return "mark" }

// Signal implements [os.Signal].
func (keeperMark) Signal() {}
