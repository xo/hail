//go:build unix && !wasip2

package interp

// This file receives the signals that other processes send to hail, on
// Unix, through os/signal, and keeps the action of each signal of the
// process as the traps of the shell at the top and its mode ask.

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// sigHub is the receiver of signals of a process of hail. Only the shell at
// the top has one, and only after Shell.HandleSignals.
type sigHub struct {
	fam *family

	mu sync.Mutex
	// caught holds a channel for each signal that hail catches.
	caught map[syscall.Signal]chan os.Signal
	// ignored holds the signals that hail ignores, for trap ''.
	ignored map[syscall.Signal]bool
	// entry holds the signals that hail ignored when it started.
	entry map[syscall.Signal]bool
	// expect counts, for each signal, the copies that hail sent to its own
	// process group and already gave to the shell, so that the copy that
	// arrives is dropped.
	expect map[int]int
}

// HandleSignals makes the shell at the top receive the signals that other
// processes send to hail, and act on them as bash does: the traps run at
// the next safe point, an interactive shell ignores SIGTERM and SIGQUIT,
// and a signal that ends the process runs the trap EXIT first. It also
// records the signals that hail ignored when it started: a shell that is
// not interactive keeps them ignored, as trap cannot change them. Call it
// once, after the options of the command line and before the program. A
// shell that runs inside another program, such as a test, does without it,
// and then a signal to $$ goes to the process.
func (s *Shell) HandleSignals() {
	if s.fam.hub != nil {
		return
	}
	h := &sigHub{
		fam:     s.fam,
		caught:  make(map[syscall.Signal]chan os.Signal),
		ignored: make(map[syscall.Signal]bool),
		entry:   make(map[syscall.Signal]bool),
		expect:  make(map[int]int),
	}
	for _, e := range signalTable() {
		sig := syscall.Signal(e.num)
		if handledSignal(sig) && entryIgnored(sig) {
			h.entry[sig] = true
			if !s.opts.interactive {
				s.traps[e.num] = &trap{action: "", fixed: true}
			}
		}
	}
	s.fam.hub = h
	s.syncSignals()
}

// handledSignal reports whether hail can catch the signal sig. hail leaves
// alone the signals that the runtime needs, those that no process can
// catch, and under TinyGo those from 32 up.
func handledSignal(sig syscall.Signal) bool {
	switch sig {
	case syscall.SIGKILL, syscall.SIGSTOP, syscall.SIGSEGV, syscall.SIGBUS,
		syscall.SIGFPE, syscall.SIGILL, syscall.SIGTRAP, syscall.SIGABRT,
		syscall.SIGSYS, syscall.SIGPROF, syscall.SIGURG:
		return false
	}
	return sig < 32 || !tinygoBuild
}

// syncSignals sets the action of each signal of the process from the traps
// of the shell at the top and from its mode. It does nothing in a subshell,
// or without the receiver of signals.
func (s *Shell) syncSignals() {
	h := s.fam.hub
	if h == nil || !s.isTop() {
		return
	}
	interactive := s.opts.interactive
	monitor := s.opts.on("monitor")
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range signalTable() {
		sig := syscall.Signal(e.num)
		if !handledSignal(sig) {
			continue
		}
		const (
			leave = iota
			catch
			ignore
		)
		want := leave
		t := s.traps[e.num]
		switch {
		case sig == syscall.SIGCHLD:
			// The shell queues SIGCHLD itself as each of its children
			// ends, as many of its children run in hail and not as
			// processes of their own.
		case h.entry[sig] && !interactive:
			// It stays ignored, whatever the traps say.
		case t != nil && t.action != "" && !t.inherited:
			want = catch
		case t != nil && t.action == "":
			want = ignore
		case sig == syscall.SIGPIPE, sig == syscall.SIGWINCH, sig == syscall.SIGCONT:
			// The runtime and the line editor handle these.
		case sig == syscall.SIGTSTP:
			// A shell with job control does not stop. It catches
			// SIGTSTP, and does not ignore it, so that a child starts
			// with its default action.
			if interactive && monitor {
				want = catch
			}
		case sig == syscall.SIGTTIN, sig == syscall.SIGTTOU:
			// It ignores these two, as bash does: a read or a write of
			// the terminal from the background then fails, and does not
			// raise the signal again each time the call starts again.
			// Its programs start with their default action
			// (proc.Attr.Default).
			if interactive && monitor {
				want = ignore
			}
		case ignoredByDefault(e.num):
		default:
			// The signal ends the process. hail catches it, to run the trap
			// EXIT first, or to ignore it as an interactive shell does.
			want = catch
		}
		h.set(sig, want == catch, want == ignore)
	}
}

// set catches the signal sig, ignores it, or gives it back its action from
// the start of hail. The caller holds mu.
func (h *sigHub) set(sig syscall.Signal, catch, ignore bool) {
	ch, caught := h.caught[sig]
	switch {
	case catch && !caught:
		if h.ignored[sig] {
			signal.Reset(sig)
			delete(h.ignored, sig)
		}
		ch = make(chan os.Signal, 8)
		h.caught[sig] = ch
		signal.Notify(ch, sig)
		go h.receive(int(sig), ch)
	case !catch && caught:
		signal.Stop(ch)
		delete(h.caught, sig)
		close(ch)
	}
	switch {
	case ignore && !h.ignored[sig]:
		signal.Ignore(sig)
		h.ignored[sig] = true
	case !ignore && h.ignored[sig]:
		signal.Reset(sig)
		delete(h.ignored, sig)
	}
}

// receive gives each signal n that arrives on ch to the shell at the top.
// It closes each mark of flushSignals that arrives on ch.
func (h *sigHub) receive(n int, ch chan os.Signal) {
	for v := range ch {
		if m, ok := v.(sigMark); ok {
			close(m)
			continue
		}
		h.mu.Lock()
		if h.expect[n] > 0 {
			h.expect[n]--
			h.mu.Unlock()
			continue
		}
		h.mu.Unlock()
		if n == sigINT {
			// Ctrl-C stops the loops of an interactive shell at once, and
			// a command that waits for input.
			h.fam.interruptIfInteractive()
		}
		h.fam.top.push(n)
	}
}

// sigMark is a value that flushSignals sends on the channel of a signal,
// after the signals that wait there. receive closes it.
type sigMark chan struct{}

// String implements [os.Signal].
func (sigMark) String() string { return "mark" }

// Signal implements [os.Signal].
func (sigMark) Signal() {}

// flushSignals waits until each signal with a trap that reached hail before
// the call is in the queue of the shell at the top. The shell at the top
// calls it after a program ends. A program can send hail a signal and then
// end, as sh -c 'kill -USR1 $PPID' does. bash takes the signal during its
// wait for the program, and runs the trap before the next command. hail
// gets the signal from os/signal, on goroutines of its own, and can see the
// end of the program first.
//
// flushSignals cannot see a signal that the kernel took from its queue for
// a thread of hail whose handler did not run yet. Such a signal still
// reaches the shell late. On a host under a heavy load, this happened in
// about 1 run in 1000 of a program that sends hail a signal and ends.
func (s *Shell) flushSignals() {
	h := s.fam.hub
	if h == nil || !s.isTop() {
		return
	}
	var sigs []os.Signal
	var chans []chan os.Signal
	h.mu.Lock()
	for sig, ch := range h.caught {
		if t := s.traps[int(sig)]; t != nil && t.action != "" && !t.inherited {
			sigs = append(sigs, sig)
			chans = append(chans, ch)
		}
	}
	h.mu.Unlock()
	if len(chans) == 0 {
		return
	}
	// signal.Stop returns after os/signal sent each signal that the
	// runtime took to the channels of that signal. Under TinyGo, it
	// returns after os/signal took each signal from the runtime, and a
	// signal can still be on its way to its channel. The channel idle only
	// serves this call.
	idle := make(chan os.Signal, 1)
	signal.Notify(idle, sigs...)
	signal.Stop(idle)
	// A mark goes on the channel after the signals that wait there, and
	// receive closes it after it gave them to the shell. Only the shell at
	// the top closes a channel of h.caught, in syncSignals, so each channel
	// is still open here.
	for _, ch := range chans {
		m := make(sigMark)
		ch <- m
		<-m
	}
}

// expectSelf records that hail sent the signal n to its own process group,
// and gave it to the shell already.
func (h *sigHub) expectSelf(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.caught[syscall.Signal(n)]; ok {
		h.expect[n]++
	}
}

// resync sets the actions again, after a call that took away the handler of
// a signal, such as proc.SetForeground on a system other than Linux.
func (h *sigHub) resync(sig syscall.Signal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ch, ok := h.caught[sig]; ok {
		signal.Notify(ch, sig)
	}
}

// stop gives every signal back its action from the start of hail, for a
// test that runs the receiver inside the test process.
func (h *sigHub) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sig := range h.caught {
		h.set(sig, false, false)
	}
	for sig := range h.ignored {
		h.set(sig, false, false)
	}
}
