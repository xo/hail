//go:build unix && !wasip2

package interp

// This file receives the signals that other processes send to hail, on
// Unix, through os/signal, and keeps the action of each signal of the
// process as the traps of the shell at the top and its mode ask.

import (
	"errors"
	"io"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/xo/hail/internal/sigdie"
	"github.com/xo/hail/proc"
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
	// entry holds the signals that hail ignored when it started. soft holds
	// those of them that the trap of an interactive shell can change
	// (softEntrySignal).
	entry map[syscall.Signal]bool
	soft  map[syscall.Signal]bool
	// expect counts, for each signal, the copies that hail sent to its own
	// process group and already gave to the shell, so that the copy that
	// arrives is dropped.
	expect map[int]int
	// writes counts the writes of builtins that run now, for ownPipe.
	writes atomic.Int32
	// intTrap is true while the shell at the top traps SIGINT with a
	// command.
	intTrap atomic.Bool
}

// HandleSignals makes the shell at the top receive the signals that other
// processes send to hail, and act on them as bash does: the traps run at
// the next safe point, an interactive shell ignores SIGTERM and SIGQUIT,
// and a signal that ends the process runs the trap EXIT first. It also
// records the signals that hail ignored when it started: a shell that is
// not interactive keeps them ignored, as trap cannot change them. An
// interactive shell keeps ignored those that bash does not handle itself
// as it starts (softEntrySignal). Call it once, after the options of the
// command line and before the program. A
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
		soft:    make(map[syscall.Signal]bool),
		expect:  make(map[int]int),
	}
	for _, e := range signalTable() {
		sig := syscall.Signal(e.num)
		if handledSignal(sig) && sigdie.Ignored(sig) {
			h.entry[sig] = true
			if s.opts.interactive && softEntrySignal(e.num) {
				h.soft[sig] = true
				continue
			}
			s.traps[e.num] = &trap{action: "", fixed: true}
		}
	}
	s.fam.hub = h
	s.syncSignals()
}

// handledSignal reports whether hail can catch the signal sig. hail leaves
// alone the signals that the runtime needs, those that no process can
// catch, and under TinyGo those from 32 up. The runtime of Go sends
// SIGURG to its own threads, and a trap would run for each one, so only a
// build by TinyGo catches SIGURG.
func handledSignal(sig syscall.Signal) bool {
	switch sig {
	case syscall.SIGKILL, syscall.SIGSTOP, syscall.SIGSEGV, syscall.SIGBUS,
		syscall.SIGFPE, syscall.SIGILL, syscall.SIGTRAP, syscall.SIGABRT,
		syscall.SIGSYS, syscall.SIGPROF:
		return false
	case syscall.SIGURG:
		return tinygoBuild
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
	t := s.traps[sigINT]
	h.intTrap.Store(t != nil && t.action != "" && !t.inherited)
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
		case sig == syscall.SIGINT && s.intReset:
			// trap - INT ends the shell on SIGINT (Shell.intReset).
			want = catch
		case h.entry[sig] && !interactive:
			// It stays ignored, whatever the traps say.
		case t != nil && t.action != "" && !t.inherited:
			want = catch
		case t != nil && t.action == "":
			want = ignore
		case sig == syscall.SIGWINCH, sig == syscall.SIGCONT:
			// The runtime and the line editor handle these.
		case sig == syscall.SIGPIPE && !tinygoBuild:
			// The runtime of Go ignores a SIGPIPE from another process.
			// It also hides whether hail started with SIGPIPE ignored,
			// as a shell that is not interactive then keeps it, so hail
			// leaves it to the runtime. Under TinyGo, SIGPIPE ends the
			// shell as it ends bash, but for the writes of hail itself
			// (ownPipe).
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
	wasIgnored := h.ignored[sig]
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
	if !catch && !ignore && (caught || wasIgnored) {
		leaveSignal(sig, wasIgnored)
	}
}

// softIgnored reports whether hail started with the signal n ignored, and
// the interactive shell at the top lets trap change it (softEntrySignal).
func (h *sigHub) softIgnored(n int) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.soft[syscall.Signal(n)]
}

// procIgnores reports whether the process of hail can ignore the signal n
// now: for a trap of the shell at the top with an empty action, for the
// mode of the shell, or because hail started with n ignored. A program that is not to ignore n then
// starts with its default action (proc.Attr.Default).
func (h *sigHub) procIgnores(n int) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sig := syscall.Signal(n)
	return h.ignored[sig] || h.entry[sig]
}

// HandlesSignal reports whether the shell at the top catches or ignores the
// signal sig of the process itself, so that the line editor must leave it alone.
func (s *Shell) HandlesSignal(sig os.Signal) bool {
	h := s.fam.hub
	n, ok := sig.(syscall.Signal)
	if h == nil || !ok {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, caught := h.caught[n]
	return caught || h.ignored[n] || h.entry[n]
}

// receive gives each signal n that arrives on ch to the shell at the top.
// It closes each mark of flushSignals that arrives on ch.
func (h *sigHub) receive(n int, ch chan os.Signal) {
	for v := range ch {
		if m, ok := v.(sigMark); ok {
			close(m)
			continue
		}
		if h.expected(n) || n == sigPIPE && h.ownPipe() {
			continue
		}
		if n == sigINT {
			// Ctrl-C stops the loops of an interactive shell at once, and
			// a command that waits for input. With a trap, bash runs the
			// trap instead, and goes on with the command.
			h.fam.receiveInt(!h.intTrap.Load())
			continue
		}
		h.fam.top.push(n)
	}
}

// expected reports whether hail sent the signal n to itself and gave it to
// the shell already, and then forgets that copy.
func (h *sigHub) expected(n int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.expect[n] > 0 {
		h.expect[n]--
		return true
	}
	return false
}

// ownPipe reports whether the signal SIGPIPE that arrived came from a write
// of hail to a pipe with no reader, such as a write of a builtin. The
// kernel raises it in the process of hail, but in bash it reaches only the
// process that wrote, which can be a subshell. writeBuiltin gives it to
// the shell that wrote. The signal reaches receive before the write
// returns, so ownPipe waits while a write runs, for at most 100
// milliseconds. A write that blocks for longer delays a SIGPIPE that
// another process sent. A SIGPIPE from another process that arrives less
// than a second after a write of hail failed with EPIPE is lost.
func (h *sigHub) ownPipe() bool {
	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		// writeBuiltin and fileWriter record the signal before their
		// write counts as done, so the count comes first.
		writes := h.writes.Load() + pipeWrites.Load()
		if h.expected(sigPIPE) || recentBrokenPipe() {
			return true
		}
		if writes == 0 || time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Microsecond)
	}
}

// writeBuiltin writes text to w for a builtin. A write to a pipe with no
// reader raises SIGPIPE in the process of hail. When hail catches SIGPIPE,
// writeBuiltin records the signal, so that receive drops it, and the
// caller gives it to the shell that wrote.
func (h *sigHub) writeBuiltin(w io.Writer, text string) error {
	if h == nil {
		_, err := io.WriteString(w, text)
		return err
	}
	h.writes.Add(1)
	defer h.writes.Add(-1)
	_, err := io.WriteString(w, text)
	if errors.Is(err, syscall.EPIPE) {
		h.expectSelf(sigPIPE)
	}
	return err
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
// A shell that is not interactive also waits for each signal with no trap,
// as such a signal ends it. Without the wait, a copy of hail that a program
// sent SIGTERM to ran its next command in about 1 run in 13 on a busy host,
// and the yash tests saw it. Under Go, the runtime does not tell which
// signals hail started with ignored, other than SIGHUP and SIGINT. So a
// copy of hail that started with SIGTERM ignored ends by it, where bash
// goes on. The race hid some of these cases. The wait makes them fail each
// time, and makes more cases of yash pass under Go in all.
//
// The signal can also wait in the kernel, or in a thread of hail whose handler
// did not run yet. On Linux, [proc.SettleSignals] waits for it. On the other
// systems, such a signal can reach the shell late on a busy host.
func (s *Shell) flushSignals() {
	h := s.fam.hub
	if h == nil || !s.isTop() {
		return
	}
	var sigs []os.Signal
	var nums []syscall.Signal
	var chans []chan os.Signal
	h.mu.Lock()
	for sig, ch := range h.caught {
		// A shell that is not interactive catches a signal with no trap
		// only to run the trap EXIT and end.
		t := s.traps[int(sig)]
		if t != nil && t.action != "" && !t.inherited || t == nil && !s.opts.interactive {
			sigs = append(sigs, sig)
			nums = append(nums, sig)
			chans = append(chans, ch)
		}
	}
	h.mu.Unlock()
	if len(chans) == 0 {
		return
	}
	proc.SettleSignals(nums...)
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
	// is still open here. The marks go out first, so that the goroutines
	// of receive close them at once.
	marks := make([]sigMark, len(chans))
	for i, ch := range chans {
		marks[i] = make(sigMark)
		ch <- marks[i]
	}
	for _, m := range marks {
		<-m
	}
}

// receivedSignal reports whether the signal n reached the process of hail
// from another process and waits in the queue of the shell at the top. It
// first waits until each copy of n that reached hail is in the queue, as
// flushSignals does.
func (s *Shell) receivedSignal(n int) bool {
	h := s.fam.hub
	if h == nil {
		return true
	}
	sig := syscall.Signal(n)
	h.mu.Lock()
	ch := h.caught[sig]
	h.mu.Unlock()
	if ch != nil {
		proc.SettleSignals(sig)
		idle := make(chan os.Signal, 1)
		signal.Notify(idle, sig)
		signal.Stop(idle)
		m := make(sigMark)
		ch <- m
		<-m
	}
	return slices.Contains(s.fam.top.peek(), n)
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
