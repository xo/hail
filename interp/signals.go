package interp

// This file follows src/sys/signal.rs and src/traps.rs of brush-core, and
// the handling of signals in bash: where a signal goes, and what the shell
// does with it.
//
// hail runs a subshell in a goroutine (D6), so one process of the system
// holds many processes of the shell: the shell at the top, and each
// subshell, with the process ID that hail makes up for it. Each of them has
// a queue of signals. A signal that another process sends to hail reaches
// the queue of the shell at the top, through the receiver of signals
// (Shell.HandleSignals). A signal that kill sends to a subshell reaches the
// queue of that subshell. Each shell takes the signals of its queue at a
// safe point, between two commands or while it waits, and acts on each one
// as bash does: it runs the trap, ignores the signal, or ends.

import (
	"slices"
	"sync"
	"sync/atomic"
)

// sigQueue holds the signals sent to one process of the shell. A shell and
// its functions share the queue, and each subshell has a queue of its own.
type sigQueue struct {
	// pid is the process ID of the process: $$ for the shell at the top,
	// and $BASHPID for a subshell.
	pid int
	// chld is true while the shell of the queue has a trap for SIGCHLD, so
	// that the end of each child queues the signal.
	chld atomic.Bool
	// direct is true for a subshell that runs one simple command, as a job
	// of one command or a stage of a pipeline does. bash runs such a
	// command in the process of the subshell itself, so a signal to the
	// subshell goes to the program that runs.
	direct atomic.Bool
	// pgid is the process group of the job that the process runs in, or 0
	// for the group of hail.
	pgid atomic.Int64
	// killedBy is the signal that ended the subshell of the queue, or 0.
	killedBy atomic.Int32

	mu   sync.Mutex
	sigs []int
	// woken gets a value when a signal arrives, for a shell that waits on
	// a channel.
	woken chan struct{}
	// wakers get a byte when a signal arrives, for a shell that waits in
	// poll, as read does.
	wakers map[*waker]bool
	// watchers get a value when a signal arrives, for the wait for an
	// applet, which must not take the value of woken from the shell that
	// owns the queue.
	watchers map[chan struct{}]bool
	// children holds the programs that the shell of the queue runs now,
	// by process ID.
	children map[int]bool
	// prompt asks the line editor to run Shell.AtPrompt, on the queue of
	// the shell at the top (Shell.SetPromptWaker), or is nil.
	prompt atomic.Pointer[func() bool]
}

// newSigQueue returns the queue of the process pid.
func newSigQueue(pid int) *sigQueue {
	return &sigQueue{pid: pid, woken: make(chan struct{}, 1)}
}

// push adds the signal n to the queue, and wakes the shell. A signal that
// already waits in the queue is not added again: bash runs a trap once for
// the signals of one kind that arrive before it runs. SIGCHLD is the
// exception, as bash runs its trap once for each child.
func (q *sigQueue) push(n int) {
	q.mu.Lock()
	if n == sigCHLD || !slices.Contains(q.sigs, n) {
		q.sigs = append(q.sigs, n)
	}
	q.mu.Unlock()
	q.wake()
	wakePrompt(q.prompt.Load())
}

// wake tells the shell of the queue that something happened, such as a
// signal or Ctrl-C.
func (q *sigQueue) wake() {
	select {
	case q.woken <- struct{}{}:
	default:
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for w := range q.wakers {
		w.wake()
	}
	for ch := range q.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// addWatcher adds ch, a channel with a buffer, to the watchers of the
// queue.
func (q *sigQueue) addWatcher(ch chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.watchers == nil {
		q.watchers = make(map[chan struct{}]bool)
	}
	q.watchers[ch] = true
}

// removeWatcher removes ch from the watchers of the queue.
func (q *sigQueue) removeWatcher(ch chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.watchers, ch)
}

// first returns the first signal of the queue, without taking it, or 0.
// It also returns the channel that gets a value when a signal arrives.
func (q *sigQueue) first() (int, chan struct{}) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.sigs) == 0 {
		return 0, q.woken
	}
	return q.sigs[0], q.woken
}

// peek returns a copy of the signals of the queue.
func (q *sigQueue) peek() []int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.sigs)
}

// take returns the signals of the queue and empties it.
func (q *sigQueue) take() []int {
	q.mu.Lock()
	defer q.mu.Unlock()
	sigs := q.sigs
	q.sigs = nil
	return sigs
}

// drop removes the signal n from the queue.
func (q *sigQueue) drop(n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.sigs = slices.DeleteFunc(q.sigs, func(m int) bool { return m == n })
}

// addWaker adds w to the wakers of the queue.
func (q *sigQueue) addWaker(w *waker) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.wakers == nil {
		q.wakers = make(map[*waker]bool)
	}
	q.wakers[w] = true
}

// removeWaker removes w from the wakers of the queue.
func (q *sigQueue) removeWaker(w *waker) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.wakers, w)
}

// addChild records the program pid as one that the shell of the queue runs.
func (q *sigQueue) addChild(pid int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.children == nil {
		q.children = make(map[int]bool)
	}
	q.children[pid] = true
}

// removeChild forgets the program pid, which ended.
func (q *sigQueue) removeChild(pid int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.children, pid)
}

// runsProgram reports whether the shell of the queue runs a program now.
func (q *sigQueue) runsProgram() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.children) > 0
}

// runsOneOf reports whether the subshell of the queue runs one program, which
// is its process in bash, and that program is one of pids.
func (q *sigQueue) runsOneOf(pids []int) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.direct.Load() && slices.ContainsFunc(pids, func(pid int) bool { return q.children[pid] })
}

// deliver sends the signal n to the process of the queue, as kill sends it
// to a process. A subshell that runs one program gives the signal to the
// program, as the program is the process of the subshell in bash. Any
// other process takes the signal into its queue.
func (q *sigQueue) deliver(n int) {
	q.mu.Lock()
	if q.direct.Load() && len(q.children) > 0 {
		pids := make([]int, 0, len(q.children))
		for pid := range q.children {
			pids = append(pids, pid)
		}
		q.mu.Unlock()
		for _, pid := range pids {
			_ = sendSignal(pid, n)
		}
		return
	}
	q.mu.Unlock()
	if n != 0 {
		q.push(n)
	}
}

// register records the queue of a subshell by its process ID, so that kill
// finds it.
func (f *family) register(q *sigQueue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.procs == nil {
		f.procs = make(map[int]*sigQueue)
	}
	f.procs[q.pid] = q
}

// unregister forgets the queue of a subshell that ended.
func (f *family) unregister(q *sigQueue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.procs[q.pid] == q {
		delete(f.procs, q.pid)
	}
}

// process returns the queue of the subshell with the process ID pid, or
// nil.
func (f *family) process(pid int) *sigQueue {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.procs[pid]
}

// processes returns the queues of every subshell that runs.
func (f *family) processes() []*sigQueue {
	f.mu.Lock()
	defer f.mu.Unlock()
	qs := make([]*sigQueue, 0, len(f.procs))
	for _, q := range f.procs {
		qs = append(qs, q)
	}
	return qs
}

// isTop reports whether s runs in the process of the shell at the top, and
// not in a subshell.
func (s *Shell) isTop() bool {
	return s.pending == s.fam.top
}

// runPending acts on each signal that waits in the queue of the process of
// s. It returns the error that ends the shell or the subshell, or the
// change of flow that a trap asks for.
func (s *Shell) runPending() error {
	if s.fam.subProgramEnded.Load() && s.isTop() {
		s.fam.subProgramEnded.Store(false)
		s.flushSignals()
	}
	sigs := s.pending.take()
	// bash runs the traps that wait in the order of their signals.
	slices.Sort(sigs)
	for _, n := range sigs {
		if err := s.actOn(n); err != nil {
			return err
		}
	}
	return nil
}

// actOn acts on the signal n that reached the process of s: it runs the
// trap of n, ignores n, or takes the default action of n.
func (s *Shell) actOn(n int) error {
	switch t := s.traps[n]; {
	case n == sigINT && s.intReset:
		// trap - INT gave SIGINT the default action, though the trap
		// still ignores it (Shell.intReset).
	case t != nil && t.action == "":
		// A subshell keeps the signals that its parent ignores.
		return nil
	case t != nil && !t.inherited:
		return s.runTrap(n, t.action)
	}
	if s.isTop() {
		return s.topDefault(n)
	}
	// A subshell takes the default action of each signal that its parent
	// traps, as bash resets the traps in a subshell. The shell at the top
	// ignores SIGQUIT, and an interactive one SIGTERM, but a subshell does
	// not. A job without job control ignores SIGINT and SIGQUIT.
	if ignoredByDefault(n) || stopSignal(n) || s.ignoresInt(n) {
		return nil
	}
	s.pending.killedBy.Store(int32(n))
	return &exitError{status: 128 + n}
}

// endsAtOnce reports whether the signal n ends the shell s at once.
// The shell at the top that waits for a program sees SIGINT only when the
// program ends, so for it endsAtOnce reports false for SIGINT.
func (s *Shell) endsAtOnce(n int) bool {
	if t := s.traps[n]; t != nil && (t.action == "" || !t.inherited) {
		return false
	}
	if ignoredByDefault(n) || stopSignal(n) || s.ignoresInt(n) {
		return false
	}
	if !s.isTop() {
		return true
	}
	if s.fam.hub == nil {
		return false
	}
	switch n {
	case sigQUIT:
		return false
	case sigINT:
		return false
	case sigTERM:
		return !s.opts.interactive
	}
	return true
}

// topDefault takes the default action of the signal n for the shell at the
// top, as bash does. An interactive shell ignores SIGTERM and SIGQUIT, and
// SIGINT abandons the command that runs. A shell that is not interactive
// ignores SIGQUIT. SIGHUP ends an interactive shell, and sends SIGHUP to its
// jobs first. Any other signal that ends a process ends the shell, after
// its trap EXIT. Without the receiver of signals, the signal goes to the
// process, as a test of this package runs the shell inside its own process.
func (s *Shell) topDefault(n int) error {
	if ignoredByDefault(n) {
		return nil
	}
	if s.fam.hub == nil {
		if n != sigQUIT {
			_ = sendSignal(s.pid, n)
		}
		return nil
	}
	switch {
	case n == sigQUIT:
		return nil
	case n == sigINT && s.opts.interactive:
		s.Interrupt()
		return nil
	case n == sigTERM && s.opts.interactive:
		return nil
	case stopSignal(n):
		if s.opts.interactive && s.opts.on("monitor") {
			return nil
		}
		// A shell without job control stops, as bash does.
		_ = sendSignal(s.pid, n)
		return nil
	case n == sigHUP && s.opts.interactive:
		s.hangUpJobs()
	}
	s.dieOfSignal(n)
	return nil
}

// dieOfSignal ends hail with the signal n, after the trap EXIT and the
// history, as bash ends when a signal that it does not trap ends it.
func (s *Shell) dieOfSignal(n int) {
	if s.fam.closeEditor != nil {
		s.fam.closeEditor()
	}
	s.end(128 + n)
	s.fam.hub.die(n)
}

// onTopShell returns the shell at the top when s runs on its goroutine: s
// itself when it is the shell at the top, or the shell onTop of a subshell
// such as ( list ). It returns nil for any other shell, such as a stage of
// a pipeline, which runs on a goroutine of its own.
func (s *Shell) onTopShell() *Shell {
	if s.isTop() {
		return s
	}
	return s.onTop
}

// topWoken returns the channel that gets a value when a signal reaches the
// shell at the top, when s is a subshell that runs on the goroutine of
// that shell. It returns nil otherwise, and a select never takes nil.
func (s *Shell) topWoken() <-chan struct{} {
	if s.onTop == nil || s.fam.hub == nil {
		return nil
	}
	return s.onTop.pending.woken
}

// waitTop waits for done. The shell at the top, with the receiver of
// signals, ends at once on a signal that ends it while it or a subshell on
// its goroutine waits, as bash ends while it waits for a child (W124). It
// waits so for the stages of a pipeline and for an applet in the process
// of the shell, which run on goroutines of their own. Any other shell gets
// no signal from the receiver, and waits.
func (s *Shell) waitTop(done <-chan struct{}) {
	if t := s.onTopShell(); t == nil || t.fam.hub == nil {
		<-done
		return
	}
	for {
		s.checkSignals()
		select {
		case <-done:
			return
		case <-s.pending.woken:
		case <-s.topWoken():
		}
	}
}

// checkSignals acts at once on a signal that ends s, as a shell that waits
// for a program or for input does. It returns the status that the shell
// ends with, or 0. A signal with a trap, and SIGINT for the shell at the
// top, wait in the queue for the next safe point. A subshell that runs on
// the goroutine of the shell at the top also ends hail on a signal that
// ends that shell, as bash ends while the process of the subshell goes on.
func (s *Shell) checkSignals() int {
	return s.checkSignalsBut(0)
}

// checkSignalsBut is checkSignals, but it leaves the signal but in the queue
// for the next safe point.
func (s *Shell) checkSignalsBut(but int) int {
	for _, n := range s.pending.peek() {
		if n == but || !s.endsAtOnce(n) {
			continue
		}
		if s.isTop() {
			s.pending.drop(n)
			s.dieOfSignal(n)
		}
		return 128 + n
	}
	if t := s.onTop; t != nil && t.fam.hub != nil {
		return t.checkSignalsBut(but)
	}
	return 0
}

// ignoresInt reports whether s runs in a job that ignores SIGINT and
// SIGQUIT, and n is one of them. trap can end this for SIGINT
// (Shell.intFreed), but not for SIGQUIT.
func (s *Shell) ignoresInt(n int) bool {
	return s.inIntJob(n) && (n != sigINT || !s.intFreed)
}

// inIntJob is ignoresInt without what trap did in the job.
func (s *Shell) inIntJob(n int) bool {
	return (n == sigINT || n == sigQUIT) && s.job != nil && s.job.ignoreInt
}

// childEnded queues SIGCHLD for the shell of q when it traps the signal.
func childEnded(q *sigQueue) {
	if q != nil && q.chld.Load() {
		q.push(sigCHLD)
	}
}

// stopSignal reports whether the signal n stops a process by default.
func stopSignal(n int) bool {
	return n == sigTSTP || n == sigTTIN || n == sigTTOU || n == sigSTOP
}
