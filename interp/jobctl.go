package interp

// This file follows src/jobs.rs of brush-core and jobs.c of bash: job
// control. With set -m, which is on in an interactive shell that has a
// terminal, each program that the shell runs in the foreground leads a
// process group of its own, and gets the terminal. A job of & runs in the
// process group of its keeper. Ctrl-Z stops the job in the foreground, which
// joins the table of jobs, and fg and bg make a job go on. The shell prints
// the jobs that changed before each prompt, or at once with set -b.
//
// A foreground command that runs on goroutines, such as a pipeline or a
// subshell, keeps its programs in the process group of hail, and hail keeps
// the terminal: a goroutine of hail cannot join another group, and it reads
// the terminal only while hail holds it. Ctrl-Z then reaches hail too, which
// catches it, and sees the job stop through its programs.

import (
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/xo/hail/proc"
	"github.com/xo/hail/syntax"
)

// jobControl is the job control of the shell at the top.
type jobControl struct {
	// tty is the descriptor of the terminal of hail when hasTTY is set, and
	// pgrp the process group of hail. origPgrp is the group that held the
	// terminal before hail took it.
	tty      int
	hasTTY   bool
	pgrp     int
	origPgrp int
	// notices is true in an interactive shell with job control, which
	// prints the jobs that changed. notify is set -b, which prints them at
	// once.
	notices atomic.Bool
	notify  atomic.Bool
	// quiet counts the commands that run now and print no notice: those of
	// PROMPT_COMMAND, of a trap and of a file of the builtin . (quietly).
	quiet atomic.Int32
	// table is the table of jobs of the shell at the top, and out the
	// writer of the notices that print at once.
	table *jobTable
	out   io.Writer
	// mu orders the notices that print at once.
	mu sync.Mutex
	// prompt asks the line editor to print the notices that print at
	// once while it waits for a key (Shell.SetPromptWaker), or is nil.
	prompt atomic.Pointer[func() bool]
}

// statusWidth is the width of the state of a job, as jobs prints it.
const statusWidth = 27

// SetTerminal gives the shell at the top the terminal f, for job control,
// as an interactive bash takes its terminal when it starts: hail leads a
// process group of its own, and puts it in the foreground of f. It reports
// false, after the warnings of bash, when the terminal cannot be taken, and
// the shell then runs without job control. Call it once, at start-up, for
// an interactive shell.
//
// Windows has no process groups that a terminal moves between, and no
// stops. There SetTerminal turns job control off and prints nothing, and
// the shell keeps its jobs, wait and kill without it.
func (s *Shell) SetTerminal(f *os.File) bool {
	if s.fam.win {
		_ = s.SetOption("monitor", false)
		return false
	}
	fd, ok := descriptorOf(f)
	pgrp := proc.Getpgrp()
	orig := pgrp
	fail := func(err error) bool {
		s.errorf("cannot set terminal process group (%d): %s", pgrp, errText(err))
		s.errorf("no job control in this shell")
		_ = s.SetOption("monitor", false)
		return false
	}
	if !ok || !IsTerminal(f) {
		return fail(syscall.ENOTTY)
	}
	if fg, err := proc.Foreground(fd); err != nil {
		return fail(err)
	} else if fg != pgrp {
		// Another group holds the terminal: hail runs in the background,
		// and must wait to get the terminal. bash stops itself until then.
		// hail does not take it.
		return fail(syscall.EPERM)
	}
	if pgrp != os.Getpid() {
		if err := proc.SetOwnGroup(); err != nil {
			return fail(err)
		}
		pgrp = proc.Getpgrp()
		if err := proc.SetForeground(fd, pgrp); err != nil {
			return fail(err)
		}
		s.resyncTTOU()
	}
	s.fam.ctl.tty, s.fam.ctl.hasTTY, s.fam.ctl.pgrp, s.fam.ctl.origPgrp = fd, true, pgrp, orig
	_ = s.SetOption("monitor", true)
	return true
}

// releaseTerminal gives the terminal back to the process group that held it
// before SetTerminal, as end_job_control of bash does when the shell ends.
// The program that started hail without job control of its own then gets
// its terminal back.
func (s *Shell) releaseTerminal() {
	c := &s.fam.ctl
	if !s.isTop() || !c.hasTTY || c.origPgrp == 0 || c.origPgrp == c.pgrp {
		return
	}
	_ = proc.SetForeground(c.tty, c.origPgrp)
}

// descriptorOf returns the descriptor of f, without the change to blocking
// mode that Fd makes.
func descriptorOf(f *os.File) (int, bool) {
	if f == nil {
		return 0, false
	}
	rc, err := f.SyscallConn()
	if err != nil {
		// TinyGo gives no SyscallConn, and Fd changes no mode there.
		return int(f.Fd()), true
	}
	fd := -1
	_ = rc.Control(func(u uintptr) { fd = int(u) })
	return fd, fd >= 0
}

// jobControl reports whether s has job control: set -m in the shell at the
// top. A subshell has none, as in bash.
func (s *Shell) jobControl() bool {
	return s.isTop() && s.opts.on("monitor")
}

// pgrpOf returns the process group of hail.
func pgrpOf(s *Shell) int {
	if s.fam.ctl.pgrp == 0 {
		s.fam.ctl.pgrp = proc.Getpgrp()
	}
	return s.fam.ctl.pgrp
}

// jobOptionsChanged records the options of job control of the shell at the
// top, for the receiver of signals and for the notices.
func (s *Shell) jobOptionsChanged() {
	if !s.isTop() {
		return
	}
	on := s.opts.interactive && s.opts.on("monitor")
	s.fam.ctl.notices.Store(on)
	s.fam.ctl.notify.Store(on && s.opts.on("notify"))
	s.fam.ctl.table = s.jobs
	s.syncSignals()
}

// takeTerminal gives the terminal back to the process group of hail, after
// a job in the foreground ended or stopped.
func (s *Shell) takeTerminal() {
	c := &s.fam.ctl
	if !c.hasTTY {
		return
	}
	if fg, err := proc.Foreground(c.tty); err == nil && fg == c.pgrp {
		return
	}
	_ = proc.SetForeground(c.tty, c.pgrp)
	s.resyncTTOU()
}

// resyncTTOU catches SIGTTOU again after proc.SetForeground, which takes
// its handler away on a Unix system other than Linux.
func (s *Shell) resyncTTOU() {
	if s.fam.hub != nil {
		s.fam.hub.resync(syscall.Signal(sigTTOU))
	}
}

// giveTerminal puts the process group pgid in the foreground of the
// terminal of hail, as fg does.
func (s *Shell) giveTerminal(pgid int) {
	c := &s.fam.ctl
	if !c.hasTTY || pgid == 0 {
		return
	}
	_ = proc.SetForeground(c.tty, pgid)
}

// changed acts on a job that changed in the background: with set -b, the
// shell prints its notice at once. While the line editor waits for a key,
// the editor prints the notice through Shell.AtPrompt, and draws the line
// again below it. bash writes the notice after the line.
func (c *jobControl) changed(j *job) {
	if !c.notices.Load() || !c.notify.Load() || c.table == nil || c.quiet.Load() > 0 {
		return
	}
	j.mu.Lock()
	seen := j.notified || j.inFg
	j.mu.Unlock()
	if seen || wakePrompt(c.prompt.Load()) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	text := c.table.notices(true, true)
	if text != "" && c.out != nil {
		_, _ = io.WriteString(c.out, text)
	}
}

// asyncNotices returns the notices that print at once with set -b, of the
// jobs that changed and that the user did not see yet, or nothing without
// set -b.
func (c *jobControl) asyncNotices() string {
	if !c.notices.Load() || !c.notify.Load() || c.table == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.table.notices(true, true)
}

// quietly turns the notices off, and returns the function that turns them on
// again. bash runs PROMPT_COMMAND, a trap and the file of the builtin . as a
// shell that is not interactive, and prints a job that changed only after them.
// In a subshell, quietly does nothing, because a subshell prints no notice.
func (s *Shell) quietly() func() {
	if !s.isTop() {
		return func() {}
	}
	c := &s.fam.ctl
	c.quiet.Add(1)
	return func() { c.quiet.Add(-1) }
}

// notifyInList prints the jobs that changed between two commands of a list, as
// an interactive bash with job control does at each ; and at each new line of
// the list, but not at &&, || and &. In POSIX mode, bash waits for the prompt.
func (s *Shell) notifyInList() {
	if s.opts.interactive && s.fam.ctl.quiet.Load() == 0 && !s.opts.on("posix") {
		s.notifyJobs()
	}
}

// NotifyJobs prints the jobs that ended or stopped since the last notice, for a
// shell with job control. The reader of the commands calls it after it expanded
// PS1, and before it shows the prompt. BeforePrompt prints the jobs that changed
// before PROMPT_COMMAND, and NotifyJobs those that changed while
// PROMPT_COMMAND and the commands of PS1 ran, as bash does.
func (s *Shell) NotifyJobs() {
	s.notifyJobs()
}

// notifyJobs prints the jobs of the shell at the top that changed since
// their last notice, as an interactive bash does before each prompt, and
// forgets the jobs that ended.
func (s *Shell) notifyJobs() {
	if !s.isTop() || !s.fam.ctl.notices.Load() {
		return
	}
	s.fam.ctl.mu.Lock()
	defer s.fam.ctl.mu.Unlock()
	if text := s.jobs.notices(false, s.jobCR()); text != "" {
		_, _ = io.WriteString(s.files.writer(2), text)
	}
}

// notifyAndCleanup is notify_and_cleanup of bash, which runs as the shell
// reads each line, and after the trap DEBUG. A shell that is not
// interactive reports each job of & that a signal killed, with the line
// number line, and forgets the job. wait for its process ID still gives
// its status. The shell then reaps the coprocesses that ended.
func (s *Shell) notifyAndCleanup(line int) {
	if !s.opts.interactive {
		saved := s.line
		s.line = line
		for _, j := range s.jobs.snapshot() {
			if j.num != 0 && j.kind == jobAsync && j.ended() && s.reportedKill(j) {
				j.reaped = true
				s.jobs.forget(j)
			}
		}
		s.line = saved
	}
	s.reapCoprocs()
}

// reportedKill reports the job j when a signal killed it and the shell did
// not show its end yet, as notify_of_job_status of bash does in a shell that
// is not interactive. It leaves out SIGINT, SIGPIPE, SIGTERM and a signal
// that the shell traps. It returns whether it reported the job.
func (s *Shell) reportedKill(j *job) bool {
	j.mu.Lock()
	sig, status, core, seen := j.termSig, j.status, j.core, j.notified
	if seen || sig == 0 || status != 128+sig || sig == sigINT || sig == sigPIPE || sig == sigTERM || s.trapsSignal(sig) {
		j.mu.Unlock()
		return false
	}
	j.notified = true
	j.mu.Unlock()
	s.reportKilled(j.pid, sig, core, j.text)
	return true
}

// trapsSignal reports whether the shell has a trap with an action for the
// signal n, as signal_is_trapped of bash does.
func (s *Shell) trapsSignal(n int) bool {
	t := s.traps[n]
	return t != nil && t.action != "" && !t.inherited
}

// notices returns the notices of the jobs that changed and that the user
// did not see yet, and forgets the jobs that ended. async is true for the
// notices that print at once with set -b. cr is as for line.
func (t *jobTable) notices(async, cr bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	var ended []*job
	for _, j := range t.list {
		if j.num == 0 {
			continue
		}
		j.mu.Lock()
		stopped := j.state == jobStopped
		show := !j.notified && !j.inFg && (stopped || j.state == jobDone)
		if show {
			j.notified = true
		}
		j.mu.Unlock()
		if !show {
			continue
		}
		if stopped {
			// bash ends the line that the cursor is on, for a job that
			// stopped.
			b.WriteByte('\n')
		}
		b.WriteString(t.line(j, false, false, cr))
		if j.ended() {
			ended = append(ended, j)
		}
	}
	// The marks of the lines come before the jobs that ended leave.
	for _, j := range ended {
		j.reaped = true
		t.forgetLocked(j)
	}
	return b.String()
}

// marker returns the mark of the job j in a line of jobs: + for the
// current job, - for the previous one, and a space for any other. The
// caller holds mu.
func (t *jobTable) marker(j *job) byte {
	switch j {
	case t.curLocked():
		return '+'
	case t.previousLocked():
		return '-'
	}
	return ' '
}

// line returns the line of the job j, as jobs prints it: its number, its
// mark, with long its process ID, its state, and its command. A job that
// runs in the background ends with " &". cr puts a carriage return before
// the new line (Shell.jobCR). The caller holds mu.
func (t *jobTable) line(j *job, long, pidOnly, cr bool) string {
	if pidOnly {
		return strconv.Itoa(j.leader()) + "\n"
	}
	head := "[" + strconv.Itoa(j.num) + "]" + string(t.marker(j)) + " "
	state, core, amp := j.stateText(long)
	if !long {
		head += " "
	} else {
		head += strconv.Itoa(j.leader()) + " "
	}
	text := j.text
	if core {
		text = "(core dumped) " + text
	}
	if amp {
		text += " &"
	}
	if cr {
		text += "\r"
	}
	return head + pad(state) + text + "\n"
}

// jobCR reports whether a line of a job that s prints ends with a carriage
// return before its new line. bash adds it with set -b in an interactive
// shell, where a notice can come while the terminal is in raw mode. A
// subshell adds none.
func (s *Shell) jobCR() bool {
	return s.opts.interactive && s.opts.on("notify") && s.subshellDepth == 0 && s.substDepth == 0
}

// pad returns state followed by spaces to statusWidth.
func pad(state string) string {
	if len(state) >= statusWidth {
		return state + " "
	}
	return state + strings.Repeat(" ", statusWidth-len(state))
}

// leader returns the process ID that jobs -p prints for the job: its
// process group, or its process ID.
func (j *job) leader() int {
	if j.pgid != 0 {
		return j.pgid
	}
	return j.pid
}

// stateText returns the state of the job as jobs prints it, whether a
// core file came with it, and whether the job runs in the background.
func (j *job) stateText(long bool) (string, bool, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch j.state {
	case jobRunning:
		return "Running", false, j.background
	case jobStopped:
		if !long {
			return "Stopped", false, false
		}
		return signalText(j.stopSig), false, false
	}
	switch {
	case j.termSig != 0 && j.status == 128+j.termSig:
		return signalText(j.termSig), j.core, false
	case j.status == 0:
		return "Done", false, false
	}
	return "Exit " + strconv.Itoa(j.status), false, false
}

// foregroundGroup gives the job j of the foreground, which runs on the
// goroutines of subs, a process group of its own: the group of a keeper,
// which every program of the job joins, and which gets the terminal. A
// process group that a goroutine of hail cannot join is still needed: the
// group of hail is often orphaned, as hail leads its session, and the
// kernel drops Ctrl-Z for an orphaned group. Without a keeper, the
// programs of the job run in the group of hail.
func (s *Shell) foregroundGroup(j *job, subs ...*Shell) {
	k := s.startKeeper()
	if k == nil {
		return
	}
	j.keeper, j.pgid = k, k.Pid
	for _, sub := range subs {
		sub.pending.pgid.Store(int64(k.Pid))
	}
	s.watchKeeper(j)
	s.giveTerminal(k.Pid)
}

// stopForeground makes the job j of the foreground, which stopped, a job of
// the table, and prints its notice, as bash does when Ctrl-Z stops the
// command that runs. It returns the status of the command.
func (s *Shell) stopForeground(j *job) int {
	_, sig := j.stopped()
	s.takeTerminal()
	j.mu.Lock()
	j.background, j.notified = false, true
	if j.num == 0 {
		j.changed = s.jobs.changed
	}
	j.mu.Unlock()
	if j.num == 0 {
		s.jobs.add(j)
		s.fam.add(j)
	}
	// A job that stops becomes the current job.
	s.jobs.touch(j)
	if s.opts.interactive {
		s.jobs.mu.Lock()
		line := s.jobs.line(j, false, false, s.jobCR())
		s.jobs.mu.Unlock()
		_, _ = io.WriteString(s.files.writer(2), "\n"+line)
	}
	// A loop ends when SIGTSTP, the signal of Ctrl-Z, stops a job of the
	// foreground in it, as in bash. After another signal it goes on.
	if sig == sigTSTP && s.loopDepth > 0 {
		s.breakLoops = true
	}
	return 128 + sig
}

// waitForeground waits for the job j that runs in the foreground, until it
// ends or stops, as fg waits. It returns the status of the job.
func (s *Shell) waitForeground(j *job) int {
	defer func() {
		j.mu.Lock()
		j.inFg = false
		j.mu.Unlock()
	}()
	for {
		if j.ended() {
			s.takeTerminal()
			s.forgetForeground(j)
			status := j.result()
			if status == 128+sigINT && s.opts.interactive {
				switch t := s.traps[sigINT]; {
				case t == nil:
					s.interruptedByChild()
				case s.loopDepth == 0:
					// With a trap, bash only ends the line (wait_for of
					// jobs.c).
					_, _ = io.WriteString(s.files.writer(1), "\n")
				}
			}
			return status
		}
		if stopped, _ := j.stopped(); stopped && s.jobControl() {
			return s.stopForeground(j)
		}
		select {
		case <-j.done:
		case <-s.jobs.changed:
		case <-s.pending.woken:
			if st := s.checkSignals(); st != 0 {
				return st
			}
		}
	}
}

// interruptedByChild acts on a job of the foreground that SIGINT ended, as
// an interactive bash does: it ends the line on the screen, and abandons
// the rest of the command, as if it got SIGINT itself. bash writes the new
// line on its standard output.
func (s *Shell) interruptedByChild() {
	_, _ = io.WriteString(s.files.writer(1), "\n")
	s.Interrupt()
}

// forgetForeground takes a job that ended in the foreground out of the
// table, as its end needs no notice.
func (s *Shell) forgetForeground(j *job) {
	j.mu.Lock()
	j.notified = true
	j.mu.Unlock()
	if j.num != 0 {
		j.reaped = true
		s.jobs.forget(j)
	}
}

// hangUpJobs sends SIGHUP to each job of the shell at the top, and SIGCONT
// to each one that stopped, as an interactive bash does when it gets SIGHUP.
// A job that disown -h marked gets nothing.
func (s *Shell) hangUpJobs() {
	for _, j := range s.jobs.snapshot() {
		if j.ended() || j.num == 0 {
			continue
		}
		j.mu.Lock()
		nohup := j.nohup
		j.mu.Unlock()
		if nohup {
			continue
		}
		s.signalJob(j, sigHUP)
		if stopped, _ := j.stopped(); stopped {
			s.signalJob(j, sigCONT)
		}
	}
}

// signalJob sends the signal sig to the job j, as kill %n does: to its
// process group with job control, and to each of its processes without.
// A job that stopped also gets SIGCONT after SIGTERM or SIGHUP, so that it
// can act on the signal, as in bash. With job control, SIGCONT to a job
// that stopped makes it run in the background, as bg does.
func (s *Shell) signalJob(j *job, sig int) {
	if sig == 0 || j.ended() {
		return
	}
	if sig == sigCONT {
		s.sendContinue(j)
		return
	}
	if j.pgid != 0 {
		j.expectRelay(sig)
		for _, q := range j.goroutines() {
			q.push(sig)
		}
		for _, q := range j.unstarted() {
			// The program is not in the group yet. In bash, the process
			// of the job is in the group before it runs the program, and
			// takes the signal.
			q.push(sig)
		}
		_ = sendSignal(-j.pgid, sig)
	} else {
		j.signalMembers(sig)
	}
	if stopped, _ := j.stopped(); stopped && (sig == sigTERM || sig == sigHUP) {
		s.continueJob(j)
	}
}

// sendContinue sends SIGCONT to the job j, as kill -CONT %n does. kill that
// continues a stopped job acts as bg, as kill_pid of bash does: jobs shows the
// job running in the background at once.
func (s *Shell) sendContinue(j *job) {
	j.changeMu.Lock()
	defer j.changeMu.Unlock()
	if stopped, _ := j.stopped(); stopped {
		j.mu.Lock()
		j.background = true
		j.mu.Unlock()
		j.setRunning()
	}
	if j.pgid == 0 {
		j.continueMembers()
		return
	}
	for _, q := range j.goroutines() {
		q.push(sigCONT)
	}
	for _, q := range j.unstarted() {
		q.push(sigCONT)
	}
	j.continueGroup()
}

// goroutines returns the processes of the job that run in hail and not as
// one program.
func (j *job) goroutines() []*sigQueue {
	qs := j.processes()
	if len(qs) == 0 && j.root != nil {
		qs = []*sigQueue{j.root}
	}
	var out []*sigQueue
	for _, q := range qs {
		if !q.direct.Load() {
			out = append(out, q)
		}
	}
	return out
}

// unstarted returns the processes of the job that run one program and
// have not started it yet.
func (j *job) unstarted() []*sigQueue {
	qs := j.processes()
	if len(qs) == 0 && j.root != nil {
		qs = []*sigQueue{j.root}
	}
	var out []*sigQueue
	for _, q := range qs {
		if q.direct.Load() && !q.runsProgram() {
			out = append(out, q)
		}
	}
	return out
}

// continueJob makes the stopped job j go on, as bg does: it sends SIGCONT
// to its process group, or to each program of it that stopped. The job runs
// before the signal goes out, as in start_job of bash. A program can stop again
// at once, and its waiter then records the new stop. In the other order, the
// waiter could see the new stop while the job was still stopped, and the shell
// would then wait for a job that never changes.
func (s *Shell) continueJob(j *job) {
	j.changeMu.Lock()
	defer j.changeMu.Unlock()
	j.setRunning()
	if j.pgid != 0 {
		j.continueGroup()
	} else {
		j.continueKeeper()
		j.continuePrograms()
	}
}

// signalText returns the text of the signal n that ends or stops a
// process, as strsignal of glibc gives it, such as "Terminated". bash on
// Linux is the reference on every system (D43), so macOS and the BSD
// systems give the texts of glibc too, and not those of their own C
// library.
func signalText(n int) string {
	if t, ok := signalTexts[trapName(n)]; ok {
		return t
	}
	return "Signal " + strconv.Itoa(n)
}

// signalTexts holds the texts of the signals, by name, as the C library of
// Linux gives them.
var signalTexts = map[string]string{
	"SIGHUP": "Hangup", "SIGINT": "Interrupt", "SIGQUIT": "Quit",
	"SIGILL": "Illegal instruction", "SIGTRAP": "Trace/breakpoint trap",
	"SIGABRT": "Aborted", "SIGBUS": "Bus error",
	"SIGFPE": "Floating point exception", "SIGKILL": "Killed",
	"SIGUSR1": "User defined signal 1", "SIGSEGV": "Segmentation fault",
	"SIGUSR2": "User defined signal 2", "SIGPIPE": "Broken pipe",
	"SIGALRM": "Alarm clock", "SIGTERM": "Terminated",
	"SIGSTKFLT": "Stack fault", "SIGCHLD": "Child exited",
	"SIGCONT": "Continued", "SIGSTOP": "Stopped (signal)",
	"SIGTSTP": "Stopped", "SIGTTIN": "Stopped (tty input)",
	"SIGTTOU": "Stopped (tty output)", "SIGURG": "Urgent I/O condition",
	"SIGXCPU":   "CPU time limit exceeded",
	"SIGXFSZ":   "File size limit exceeded",
	"SIGVTALRM": "Virtual timer expired",
	"SIGPROF":   "Profiling timer expired", "SIGWINCH": "Window changed",
	"SIGIO": "I/O possible", "SIGPWR": "Power failure",
	"SIGSYS": "Bad system call", "SIGEMT": "EMT trap",
	"SIGINFO": "Information request",
}

// reportKilled prints that a program that the shell waited for died of the
// signal n, as bash does for a command of the foreground: SIGTERM with its
// text and the command, and any other signal but SIGINT and SIGPIPE also
// with the line and the process ID.
func (s *Shell) reportKilled(pid, n int, core bool, text string) {
	if n == sigINT || n == sigPIPE {
		return
	}
	if core {
		text = "(core dumped) " + text
	}
	if n == sigTERM {
		_, _ = io.WriteString(s.files.writer(2), pad(signalText(n))+text+"\n")
		return
	}
	s.errorf("%d %s%s", pid, pad(signalText(n)), text)
}

// formatJobs is a helper of the builtin jobs: it returns the lines of the
// jobs js. cr is as for line.
func (t *jobTable) formatJobs(js []*job, long, pidOnly, cr bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	for _, j := range js {
		b.WriteString(t.line(j, long, pidOnly, cr))
	}
	return b.String()
}

// andOrText returns the text of the and-or list l, as jobs prints a job:
// each command on one line, the stages of a pipeline joined by " | ".
func andOrText(l *syntax.AndOrList) string {
	var b strings.Builder
	b.WriteString(pipelineText(&l.First))
	for _, next := range l.Additional {
		switch next := next.(type) {
		case *syntax.AndOrAnd:
			b.WriteString(" && " + pipelineText(&next.Pipeline))
		case *syntax.AndOrOr:
			b.WriteString(" || " + pipelineText(&next.Pipeline))
		}
	}
	return b.String()
}

// pipelineText returns the text of the pipeline p, as jobs prints it.
func pipelineText(p *syntax.Pipeline) string {
	parts := make([]string, len(p.Seq))
	for i, c := range p.Seq {
		parts[i] = oneLine(c.String())
	}
	text := strings.Join(parts, " | ")
	if p.Bang {
		text = "! " + text
	}
	return text
}

// oneLine returns the text of a command on one line, as bash prints a
// command of several lines in the line of a job.
func oneLine(text string) string {
	text = strings.ReplaceAll(text, "\n}", "; }")
	return commandString(strings.Join(strings.Fields(strings.ReplaceAll(text, "\n", " ")), " "))
}
