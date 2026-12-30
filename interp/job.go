package interp

// This file follows src/jobs.rs of brush-core: the jobs of the shell. A job
// is a list that ends with &, a process substitution, a coprocess, or, in a
// shell with job control, a command of the foreground that stopped. Each
// runs in a subshell on a goroutine of its own, as a process of hail (D6).
//
// A job of & and a coprocess also get a keeper, a copy of hail that stands
// for the job (proc.Keeper), when the shell is hail itself and not a test:
// the process ID of the keeper is the $! of the job, so that another
// program sees it and can signal it, and with job control the process group
// of the keeper is the group of the job. Without a keeper, a job has a
// process ID that hail makes up, above every ID of the system. job_unix.go
// and jobctl.go hold the job control.

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// The limits on subshells. bash starts a process for each subshell, and a
// script that starts subshells without end, such as a function that calls
// itself in a command substitution, stops when the system refuses to start
// more. hail runs each subshell in its own process, so it counts them
// itself, and refuses a subshell past either limit, as the system refuses
// a process.
const (
	// maxSubshellDepth is the highest $BASH_SUBSHELL.
	maxSubshellDepth = 256
	// maxTasks is the most subshells that run on goroutines of their own
	// at one time: the stages of pipelines and the jobs.
	maxTasks = 4096
	// maxKeepers is the most keepers that run at one time. A job past it
	// has a made-up process ID.
	maxKeepers = 64
)

// errNoSubshell is the error of a subshell past a limit. bash prints the
// same text when the system refuses to start a process.
var errNoSubshell = syscall.EAGAIN

// family is the state that a shell shares with every copy of it.
type family struct {
	// terms is Config.Terms: the part Terms of the host of the applets, or
	// nil for the terminals of the system.
	terms applet.Terminals
	// users is Config.Users: the part Users of the host of the applets,
	// and the IDs of the shell, or nil.
	users applet.Users
	// system is Config.System: the part System of the host of the applets,
	// or nil.
	system applet.System
	// tasks counts the subshells that run on goroutines of their own, and
	// keepers the keepers that run.
	tasks, keepers atomic.Int32
	// busy counts the jobs that run shell code in hail (jobBusy).
	busy jobBusy

	// interrupted is true after the user pressed Ctrl-C while a command of
	// an interactive shell ran (Shell.Interrupt).
	interrupted atomic.Bool
	// subProgramEnded is true after a program of a subshell ended, until the
	// shell at the top looks for the signals that it sent (runPending).
	subProgramEnded atomic.Bool
	// intMu holds together the two steps of a SIGINT that reaches the
	// shell at the top (receiveInt), so that a read that gave up its line
	// for the signal drops the queued copy of it (dropInterrupt).
	intMu sync.Mutex
	// interactive is true when the shell at the top is interactive, for
	// the receiver of signals.
	interactive atomic.Bool
	// win is true when the shell follows the rules of Windows
	// (windows.go). New sets it on Windows.
	win bool
	// msys holds the rules by which the shell on Windows names a path as
	// Git Bash does (D36, msys.go). New sets it on Windows.
	msys vfs.MSYS
	// fifo is true when a process substitution that is a word gets a named
	// pipe, as /dev/fd names only the standard descriptors
	// (devFdNamesAll). New sets it on FreeBSD without fdescfs.
	fifo bool
	// closeEditor gives the terminal back from the line editor, or is nil
	// (Shell.SetEditorCloser).
	closeEditor func()
	// passEnv holds the variables of the environment of hail whose names
	// no shell variable can hold. Each child gets them.
	passEnv []string
	// top is the queue of signals of the shell at the top, and hub its
	// receiver of signals, or nil (signals.go).
	top *sigQueue
	hub *sigHub
	// ctl is the job control of the shell at the top (jobctl.go).
	ctl jobControl
	// now gives the time to the builtin z (builtin_z.go). nil is
	// time.Now. A test sets it to fix the time.
	now func() time.Time

	mu sync.Mutex
	// jobs holds the jobs that run, by process ID, so that kill finds the
	// job of a process ID.
	jobs map[int]*job
	// procs holds the queue of signals of each subshell that runs, by
	// process ID.
	procs map[int]*sigQueue
}

// interruptIfInteractive acts on Ctrl-C as an interactive shell does: it
// abandons the command that runs, and wakes a command that waits for input.
func (f *family) interruptIfInteractive() {
	if f.interactive.Load() {
		f.interrupted.Store(true)
		f.top.wake()
	}
}

// receiveInt acts on a SIGINT that reached the shell at the top: when
// interrupt is true, it abandons the command that runs, as
// interruptIfInteractive does. Then it queues the signal for its trap or its
// default action.
func (f *family) receiveInt(interrupt bool) {
	f.intMu.Lock()
	defer f.intMu.Unlock()
	if interrupt {
		f.interruptIfInteractive()
	}
	f.top.push(sigINT)
}

// dropInterrupt drops the SIGINT that waits in the queue of the shell at the
// top, after a read gave up its line for it. The default action of the
// queued copy would interrupt the next read, and the shell would show its
// prompt twice. It waits for receiveInt to queue the signal, when the read
// woke between its two steps.
func (f *family) dropInterrupt() {
	f.intMu.Lock()
	defer f.intMu.Unlock()
	f.top.drop(sigINT)
}

// takeTask counts a new goroutine of a subshell. It fails past maxTasks.
func (f *family) takeTask() bool {
	if f.tasks.Add(1) > maxTasks {
		f.tasks.Add(-1)
		return false
	}
	return true
}

// doneTask counts a goroutine of a subshell that ended.
func (f *family) doneTask() {
	f.tasks.Add(-1)
}

// find returns the job that runs with the process ID pid, or nil.
func (f *family) find(pid int) *job {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.jobs[pid]
}

// add records the job j as one that runs.
func (f *family) add(j *job) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jobs == nil {
		f.jobs = make(map[int]*job)
	}
	f.jobs[j.pid] = j
}

// remove forgets the job j, which ended.
func (f *family) remove(j *job) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jobs[j.pid] == j {
		delete(f.jobs, j.pid)
	}
}

// releaseKeepers ends each stopped keeper as the shell ends. A keeper that runs
// ends by itself then, but a stopped one would stay.
func (f *family) releaseKeepers() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, j := range f.jobs {
		j.mu.Lock()
		if j.keeper != nil && !j.finished && (j.keeperStopped || j.keeperStopping) {
			j.keeperStopped, j.keeperStopping, j.keeperContinued = false, false, true
			j.keeper.Release()
			_ = sendSignal(j.keeper.Pid, sigCONT)
		}
		j.mu.Unlock()
	}
}

// ownGroup reports whether the process of q runs in a job with a process
// group of its own.
func (f *family) ownGroup(q *sigQueue) bool {
	return q.pgid.Load() != 0
}

// The kinds of job.
const (
	// jobAsync is a list that ends with &.
	jobAsync = iota
	// jobProcSubst is a process substitution.
	jobProcSubst
	// jobCoproc is a coprocess.
	jobCoproc
	// jobForeground is a command that a shell with job control runs in the
	// foreground. It joins the table of jobs when it stops.
	jobForeground
)

// The states of a job.
const (
	jobRunning = iota
	jobStopped
	jobDone
)

// job is a subshell that runs on a goroutine of its own, or a program that
// a shell with job control runs in the foreground.
type job struct {
	// pid is the process ID of the job, its $! and its $BASHPID: the
	// process ID of its keeper or of its program, or one that hail made
	// up.
	pid int
	// num is the number of the job, for %n, or 0 while the job is not in
	// the table of jobs.
	num  int
	kind int
	// text is the command of the job, as jobs prints it.
	text string
	// root is the queue of signals of the subshell of the job, and
	// members the processes that kill %n reaches: the stages of a job that
	// is one pipeline, or root.
	root    *sigQueue
	members []*sigQueue
	// pipeline is true for a job of & that is one pipeline: its stages are
	// its processes.
	pipeline bool
	// ignoreInt is true for a job that a shell without job control
	// started: it ignores SIGINT and SIGQUIT, and so do its programs.
	ignoreInt bool
	// pgid is the process group of the job, or 0 when the job runs in the
	// group of hail.
	pgid int
	// keeper is the copy of hail that stands for the job, or nil.
	keeper *proc.Keeper
	// flushMu orders the flushes of the keeper (flushKeeper).
	flushMu sync.Mutex
	// files is the table of descriptors of the subshell of the job.
	files *fdTable
	// reaped is true once wait found that the job ended. Only the shell
	// that started the job reads and changes it.
	reaped bool
	// coproc holds the variables of a coprocess, or nil.
	coproc *coprocVars
	// done is closed when the job ends, and then changed, the channel of
	// the table of the job, gets a value.
	done    chan struct{}
	changed chan struct{}

	// changeMu orders the changes of the processes of the job and the
	// SIGCONT that the shell sends to them. The waiter of a process holds it
	// from the last look at the system to the new state of the job, and the
	// shell holds it while it makes the job run and sends SIGCONT. So a stop
	// that comes after the SIGCONT always comes after the new state too. Take
	// it before mu.
	changeMu sync.Mutex

	mu       sync.Mutex
	status   int
	finished bool
	// state is jobRunning, jobStopped or jobDone. stopSig is the signal
	// that stopped the job.
	state   int
	stopSig int
	// termSig is the signal that ended the last program of the job, and
	// core is true when it wrote a core file, for the notices.
	termSig int
	core    bool
	// notified is true once the shell printed the state of the job.
	notified bool
	// nohup is true for a job that disown -h marked: it gets no SIGHUP
	// when the shell ends.
	nohup bool
	// background is true for a job that runs in the background.
	background bool
	// inFg is true while fg waits for the job. fg reports the change of the
	// job itself, so set -b prints no notice of it.
	inFg bool
	// keeperStopped is true while the keeper is stopped, and keeperContinued
	// after the shell sent SIGCONT to its group, until the keeper shows its
	// next change.
	keeperStopped, keeperContinued bool
	// keeperStopping is true after the shell sent SIGSTOP to the keeper
	// (stopKeeper), until the keeper stops or the shell makes it go on.
	keeperStopping bool
	// keeperMoved is closed at the next change of the keeper, for stopSelf. It
	// is nil until stopSelf asks for it.
	keeperMoved chan struct{}
	// flushes holds a channel for each flush of the keeper that waits for
	// its answer, in the order of the requests.
	flushes []chan struct{}
	// expect counts the signals that the shell sent to the group of the job
	// and already gave to its subshells, so that the copy that the keeper
	// sends back is dropped.
	expect map[int]int
	// programs holds the programs of the job that run, by process ID.
	programs map[int]*program
	// resume is closed when the job goes on after a stop.
	resume chan struct{}
	// paused counts the subshells of the job that wait for it to go on.
	paused int
	// stopCh is closed while the job is stopped, for the gate of an
	// applet (stoppedCh). It is nil until the gate asks for it.
	stopCh chan struct{}
	// table is the table of jobs that holds the job, or nil.
	table *jobTable
}

// program is a program that a shell runs, as its waiter sees it.
type program struct {
	pid int
	// changed gets a value when the program stops, goes on or ends.
	changed chan struct{}

	mu      sync.Mutex
	stopped bool
	ended   bool
	status  proc.Status
	// stops counts the stops of the program. own is true after the shell sent
	// SIGCONT to the program, until its next change.
	stops int
	own   bool
	// halted is true after the shell sent SIGSTOP to the program
	// (stopProgram), until the program shows the stop or gets SIGCONT.
	halted bool
	// wentOn is the time when the shell saw two stops with no SIGCONT of its
	// own between them, until the keeper shows its copy of that signal.
	wentOn time.Time
}

// set records the status st of the program, and tells its shell.
func (p *program) set(st proc.Status) {
	p.mu.Lock()
	if st.Stopped && p.stopped && !p.own {
		p.wentOn = time.Now()
	}
	if !p.own || !st.Continued {
		// A continue of the shell came before its SIGSTOP.
		p.halted = false
	}
	p.own = false
	switch {
	case st.Stopped:
		p.stopped = true
		p.stops++
	case st.Continued:
		p.stopped = false
	default:
		p.stopped, p.ended, p.status = false, true, st
	}
	p.mu.Unlock()
	select {
	case p.changed <- struct{}{}:
	default:
	}
}

// state returns whether the program stopped, whether it ended, and its
// status.
func (p *program) state() (bool, bool, proc.Status) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped, p.ended, p.status
}

// newJob returns a job of the kind kind, with the command text.
func newJob(kind int, text string) *job {
	return &job{kind: kind, text: text, done: make(chan struct{}), resume: make(chan struct{})}
}

// finish records the status of the job, unless it ended already.
func (j *job) finish(status int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.finished {
		return
	}
	j.status, j.finished = status, true
	j.state, j.notified = jobDone, false
	j.end()
}

// end closes done and tells the table of the job. The caller holds mu.
func (j *job) end() {
	close(j.done)
	j.wakeTable()
	if j.keeper != nil {
		j.keeper.Release()
		if j.keeperStopped || j.keeperStopping {
			// A stopped keeper reads nothing until it goes on.
			_ = sendSignal(j.keeper.Pid, sigCONT)
		}
	}
	if j.state == jobStopped {
		close(j.resume)
	}
}

// wakeTable tells the table of the job that the job changed. The caller
// holds mu, which keeps changed apart from the shell that sets it.
func (j *job) wakeTable() {
	select {
	case j.changed <- struct{}{}:
	default:
	}
}

// result returns the status of the job, after it ended.
func (j *job) result() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

// ended reports whether the job ended.
func (j *job) ended() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// stopped reports whether the job stopped, and the signal that stopped it.
func (j *job) stopped() (bool, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state == jobStopped, j.stopSig
}

// setStopped records that the job stopped on the signal sig.
func (j *job) setStopped(sig int) {
	j.mu.Lock()
	if j.finished || j.state == jobStopped {
		j.mu.Unlock()
		return
	}
	j.state, j.stopSig, j.notified = jobStopped, sig, false
	if j.stopCh != nil {
		close(j.stopCh)
	}
	t := j.table
	j.mu.Unlock()
	if t != nil {
		// A job that stops becomes the current job, as in bash.
		t.touchListed(j)
	}
	j.mu.Lock()
	j.wakeTable()
	j.mu.Unlock()
}

// setRunning records that the job goes on after a stop, and lets its
// subshells go on.
func (j *job) setRunning() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.finished || j.state != jobStopped {
		return
	}
	j.state = jobRunning
	close(j.resume)
	j.resume = make(chan struct{})
	j.stopCh = nil
	j.wakeTable()
}

// addProgram records the program p of the job. Another process can stop the
// keeper of a job of one command before the program starts, and the program then
// stops too.
func (j *job) addProgram(p *program) {
	j.changeMu.Lock()
	defer j.changeMu.Unlock()
	j.mu.Lock()
	if j.programs == nil {
		j.programs = make(map[int]*program)
	}
	j.programs[p.pid] = p
	halt := j.keeperStopped
	j.mu.Unlock()
	if halt && j.direct() {
		j.stopProgram()
	}
}

// lastChange returns the last change of the process p: st, which p reported,
// or a change that came after it. Between the report and the lock changeMu,
// the shell can send SIGCONT, and st is then an old stop of a process that runs.
// Every system records that a process went on before kill returns, and forgets
// it when the process stops again. So the last change is true for a caller that
// holds changeMu.
func lastChange(p *proc.Process, st proc.Status) proc.Status {
	for st.Stopped || st.Continued {
		next, ok, err := p.PollChange()
		if err != nil || !ok {
			break
		}
		st = next
	}
	return st
}

// stopSignalOf returns the number of the signal that stopped a process with
// the status st.
func stopSignalOf(st proc.Status) int {
	if sig, ok := st.Signal.(syscall.Signal); ok {
		return int(sig)
	}
	return sigSTOP
}

// programChanged records st, a stop or a continue that the process p of the
// program pr reported, and returns the last change of p. When that is an end,
// it records nothing. A stop stops the job j. When another process makes the
// program go on, the job goes on if nothing of it is stopped (goOn). The job
// changes before the program shows its stop: otherwise the shell can run fg
// first, and the stop that fg ended would then stop the job again. j is nil for
// a program without a job.
func (j *job) programChanged(p *proc.Process, pr *program, st proc.Status) proc.Status {
	if j != nil {
		j.changeMu.Lock()
		defer j.changeMu.Unlock()
		st = lastChange(p, st)
		if st.Stopped {
			j.setStopped(stopSignalOf(st))
		}
	}
	pr.mu.Lock()
	halted := pr.halted
	pr.mu.Unlock()
	if st.Stopped || st.Continued {
		pr.set(st)
	}
	switch {
	case j == nil:
	case st.Stopped:
		if !halted {
			// The keeper stopped before a halted program, and it can run again.
			j.stopKeeper()
		}
	case st.Continued:
		j.goOn()
	}
	return st
}

// direct reports whether the job is one command. In bash, the program is then
// the process of the job. In hail, the job has the program and its keeper, and
// the shell stops the keeper with the program and makes it go on with it. So
// another process sees the job stop, and can make it go on.
func (j *job) direct() bool {
	return j.root != nil && j.root.direct.Load()
}

// stopKeeper stops the keeper of a job of one command, whose program stopped.
// The caller holds changeMu.
func (j *job) stopKeeper() {
	if j.keeper == nil || !j.direct() {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.keeperStopped || j.keeperStopping || j.finished {
		return
	}
	j.keeperStopping = true
	_ = sendSignal(j.keeper.Pid, sigSTOP)
}

// stopProgram stops the program of a job of one command, whose keeper another
// process stopped with SIGSTOP (W320). In bash, that signal reaches the program,
// as the program is the process of the job. The caller holds changeMu.
func (j *job) stopProgram() {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, p := range j.programs {
		p.mu.Lock()
		if !p.stopped && !p.ended && !p.halted {
			p.halted = true
			_ = sendSignal(p.pid, sigSTOP)
		}
		p.mu.Unlock()
	}
}

// continueKeeper sends SIGCONT to the keeper of the job when it is stopped. The
// caller holds changeMu.
func (j *job) continueKeeper() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.keeper == nil || !j.keeperStopped && !j.keeperStopping {
		return
	}
	j.keeperStopped, j.keeperStopping, j.keeperContinued = false, false, true
	_ = sendSignal(j.keeper.Pid, sigCONT)
}

// goOn makes the stopped job run after a part of it went on or ended, when no
// other part of it is stopped. The caller holds changeMu.
func (j *job) goOn() {
	direct := j.direct()
	j.mu.Lock()
	stopped := j.keeperStopped && !direct
	for _, p := range j.programs {
		p.mu.Lock()
		stopped = stopped || p.stopped || p.halted
		p.wentOn = time.Time{}
		p.mu.Unlock()
	}
	if !stopped && j.state == jobStopped && j.table != nil && !j.inFg {
		// A job of the foreground that stopped goes on in the background.
		j.background = true
	}
	j.mu.Unlock()
	if stopped {
		return
	}
	j.setRunning()
	if direct {
		j.continueKeeper()
	}
}

// keeperChanged records st, a change that the keeper of the job reported, and
// returns the last change of the keeper. A stop stops the job, and SIGSTOP from
// another process also the program of a job of one command. A continue makes
// the job go on (keeperWentOn), unless the shell sent the SIGCONT itself: the job
// then runs already, and a program of it can be at its next stop.
func (j *job) keeperChanged(st proc.Status) proc.Status {
	j.changeMu.Lock()
	defer j.changeMu.Unlock()
	st = lastChange(j.keeper.Process, st)
	j.mu.Lock()
	// After the shell sent SIGCONT and then SIGSTOP, the continue can come from
	// either side of the stop. keeperWentOn waits for the stop.
	own := j.keeperContinued && !j.keeperStopping
	outside := !j.keeperStopping
	j.keeperStopped, j.keeperContinued = st.Stopped, false
	if st.Stopped {
		j.keeperStopping = false
	}
	moved := j.keeperMoved
	j.keeperMoved = nil
	j.mu.Unlock()
	switch {
	case st.Stopped:
		sig := stopSignalOf(st)
		j.setStopped(sig)
		if outside && sig == sigSTOP && j.direct() {
			j.stopProgram()
		}
	case st.Continued && !own:
		j.keeperWentOn()
	}
	if moved != nil {
		close(moved)
	}
	return st
}

const (
	// continueRounds and continuePause say how long the shell waits for a
	// program to go on by itself after its keeper went on. The shell counts
	// rounds and not the time, because a busy system can run the shell late. In
	// each round, the report of the program gets a chance to run too.
	continueRounds = 20
	continuePause  = time.Millisecond
	// samePause is the longest time between the reports of one SIGCONT by a
	// program and by the keeper.
	samePause = 100 * time.Millisecond
	// stopWait is the longest time that stopSelf waits for the keeper to stop.
	stopWait = time.Second
)

// keeperWentOn acts on a SIGCONT that another process sent to the stopped
// keeper. The subshells of the job go on, and get the signal for their traps. A
// job of one command gives the signal to its program. The caller holds changeMu.
//
// The other process can send SIGCONT to the group of the job. The program then
// got the signal too, and it can be at its next stop when the shell gets here.
// A second SIGCONT would end that stop. So the shell sends one only to a
// program that does not go on by itself.
func (j *job) keeperWentOn() {
	if !j.direct() {
		for _, q := range j.goroutines() {
			q.push(sigCONT)
		}
		j.goOn()
		return
	}
	j.mu.Lock()
	var p *program
	for _, p = range j.programs {
	}
	j.mu.Unlock()
	if p == nil {
		j.goOn()
		return
	}
	p.mu.Lock()
	stopped, stops, again := p.stopped, p.stops, time.Since(p.wentOn) < samePause
	if p.halted {
		// The program did not show the stop of stopProgram yet.
		stopped, stops = true, stops+1
	}
	p.wentOn = time.Time{}
	p.mu.Unlock()
	switch {
	case !stopped:
		j.goOn()
	case again:
		j.stopKeeper()
	default:
		go j.continueLate(p, stops)
	}
}

// continueLate sends SIGCONT to the program p, which was at its stop number
// stops when the keeper went on, unless p goes on within continueRounds or the
// keeper stops again.
func (j *job) continueLate(p *program, stops int) {
	for i := 0; !j.continueOnce(p, stops, i == continueRounds); i++ {
		time.Sleep(continuePause)
	}
}

// continueOnce does one step of continueLate, and reports whether it was the
// last one. late is true after continueRounds.
func (j *job) continueOnce(p *program, stops int, late bool) bool {
	j.changeMu.Lock()
	defer j.changeMu.Unlock()
	if !j.atStop(p, stops) {
		return true
	}
	if !late {
		return false
	}
	j.mu.Lock()
	j.keeperStopping = false
	j.mu.Unlock()
	p.mu.Lock()
	p.stopped, p.own, p.halted = false, true, false
	p.mu.Unlock()
	_ = sendSignal(p.pid, sigCONT)
	// A halted program that got the signal before it stopped reports nothing.
	j.goOn()
	return true
}

// atStop reports whether the program p is still at its stop number stops, and
// the keeper of the job runs. The caller holds changeMu.
func (j *job) atStop(p *program, stops int) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	at := p.stops
	if p.halted {
		at++
	}
	return !p.ended && (p.stopped || p.halted) && at == stops && !j.keeperStopped && !j.finished
}

// stopSelf stops the job that s runs, on the signal sig that its subshell sent
// to itself, and waits until the job goes on. The keeper stops, as the process
// of the subshell does in bash. Another process then sees the stop, and its
// SIGCONT makes the keeper and the job go on. stopSelf reports false when s is
// not the subshell of a job with a keeper.
func (s *Shell) stopSelf(sig int) bool {
	j := s.job
	if j == nil || j.keeper == nil || j.root != s.pending {
		return false
	}
	j.mu.Lock()
	if j.keeperMoved == nil {
		j.keeperMoved = make(chan struct{})
	}
	moved := j.keeperMoved
	j.mu.Unlock()
	if err := sendSignal(j.keeper.Pid, sig); err != nil {
		return false
	}
	t := time.NewTimer(stopWait)
	defer t.Stop()
	select {
	case <-moved:
	case <-t.C:
		// The system drops a SIGTSTP for an orphaned group.
	}
	j.pause()
	return true
}

// programEnded forgets the program pid of the job, which ended with st, and
// records the signal that ended it. The watcher of a program calls it
// before the program shows its end. Otherwise the subshell that waits for
// the program can finish the job first, and fg then finds no signal to
// report. SIGKILL can end a program that is stopped, and the job then goes on.
func (j *job) programEnded(pid int, st proc.Status) {
	j.changeMu.Lock()
	defer j.changeMu.Unlock()
	j.mu.Lock()
	delete(j.programs, pid)
	if sig, ok := st.Signal.(syscall.Signal); ok {
		j.termSig, j.core = int(sig), st.CoreDumped
	} else {
		j.termSig = 0
	}
	j.mu.Unlock()
	if j.root != nil {
		j.goOn()
	}
}

// pause waits while the job is stopped, as the subshells of a job that
// stopped do not go on with their next command. It returns at once for a
// job that runs.
func (j *job) pause() {
	j.mu.Lock()
	if j.state != jobStopped || j.finished {
		j.mu.Unlock()
		return
	}
	ch := j.resume
	j.paused++
	j.mu.Unlock()
	<-ch
	j.mu.Lock()
	j.paused--
	j.mu.Unlock()
}

// pauseCtx waits while the job is stopped, as pause does, until ctx ends.
// It returns the error of ctx when ctx ends first.
func (j *job) pauseCtx(ctx context.Context) error {
	j.mu.Lock()
	if j.state != jobStopped || j.finished {
		j.mu.Unlock()
		return nil
	}
	ch := j.resume
	j.paused++
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.paused--
		j.mu.Unlock()
	}()
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stoppedCh returns a channel that is closed while the job is stopped.
func (j *job) stoppedCh() <-chan struct{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stopCh == nil {
		j.stopCh = make(chan struct{})
		if j.state == jobStopped && !j.finished {
			close(j.stopCh)
		}
	}
	return j.stopCh
}

// pausedCount returns the count of the subshells and applets of the job
// that wait for it to go on.
func (j *job) pausedCount() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.paused
}

// setMembers records the processes of the job.
func (j *job) setMembers(qs []*sigQueue) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.members = qs
}

// processes returns the processes of the job that kill %n reaches.
func (j *job) processes() []*sigQueue {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.members
}

// signalPid sends the signal sig to the process ID of the job, its $!: to
// the program that a job of one command runs, or to the subshell of the
// last process of the job.
func (j *job) signalPid(sig int) {
	if sig == 0 || j.ended() {
		return
	}
	switch qs := j.processes(); {
	case len(qs) > 0:
		qs[len(qs)-1].deliver(sig)
	case j.keeper != nil && j.root != nil && !j.direct() && (sig == sigCONT || stopSignal(sig)):
		// The keeper stops and goes on for the subshell (stopSelf).
		_ = sendSignal(j.keeper.Pid, sig)
	case j.root != nil:
		j.root.deliver(sig)
	default:
		// A job of one program of the foreground.
		_ = sendSignal(j.pid, sig)
	}
}

// signalMembers sends the signal sig to each process of the job, as kill
// %n does without job control.
func (j *job) signalMembers(sig int) {
	qs := j.processes()
	if len(qs) == 0 {
		j.signalPid(sig)
		return
	}
	for _, q := range qs {
		q.deliver(sig)
	}
}

// relayed acts on a signal that the keeper of the job got from another
// process: it goes to the $! of the job, unless the shell sent it to the
// group of the job itself.
func (j *job) relayed(sig int) {
	j.mu.Lock()
	if j.expect[sig] > 0 {
		j.expect[sig]--
		j.mu.Unlock()
		return
	}
	fg := !j.background
	j.mu.Unlock()
	if fg {
		// A job in the foreground gets its signals from the terminal, as
		// Ctrl-C, which reach each program of its group already.
		for _, q := range j.goroutines() {
			q.push(sig)
		}
		return
	}
	j.signalPid(sig)
}

// keeperFlushWait is how long flushKeeper waits for the keeper, which does
// not answer while it is stopped.
const keeperFlushWait = 500 * time.Millisecond

// flushKeeper waits until each signal that the keeper of the job got
// before the call reached the job. A subshell of the job calls it after a
// program ended by a signal. A program can send a signal to the group of
// the job, which holds the program and the keeper, as sh -c 'kill 0' does.
// In bash, the signal ends the subshell with the program. hail gets it
// from the keeper, and can see the end of the program first.
func (j *job) flushKeeper() {
	k := j.keeper
	if k == nil {
		return
	}
	done := make(chan struct{})
	j.flushMu.Lock()
	j.mu.Lock()
	j.flushes = append(j.flushes, done)
	j.mu.Unlock()
	// The test of a terminal session, or a user, can kill the keeper. The
	// write then raises SIGPIPE, which must not end the shell.
	if err := ownWrite(k.Flush); err != nil {
		j.mu.Lock()
		if n := len(j.flushes); n > 0 && j.flushes[n-1] == done {
			j.flushes = j.flushes[:n-1]
		}
		j.mu.Unlock()
		j.flushMu.Unlock()
		return
	}
	j.flushMu.Unlock()
	t := time.NewTimer(keeperFlushWait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

// flushed takes the answer of the keeper to the oldest flush.
func (j *job) flushed() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.flushes) == 0 {
		return
	}
	close(j.flushes[0])
	j.flushes = j.flushes[1:]
}

// expectRelay records that the shell sends the signal sig to the group of
// the job, which holds its keeper.
func (j *job) expectRelay(sig int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.keeper == nil {
		return
	}
	if j.expect == nil {
		j.expect = make(map[int]int)
	}
	j.expect[sig]++
}

// watchKeeper follows the keeper of the job: it gives the job each signal
// that the keeper sends, and records each stop and continue of the keeper.
// A keeper that a signal ends, such as SIGKILL, takes the job with it.
func (s *Shell) watchKeeper(j *job) {
	k := j.keeper
	go func() {
		for sig := range k.Signals {
			if sig == 0 {
				j.flushed()
				continue
			}
			j.relayed(int(sig))
		}
		j.mu.Lock()
		for _, ch := range j.flushes {
			close(ch)
		}
		j.flushes = nil
		j.mu.Unlock()
	}()
	go func() {
		defer s.fam.keepers.Add(-1)
		for {
			st, err := k.WaitChange()
			if err != nil {
				return
			}
			switch st = j.keeperChanged(st); {
			case st.Stopped, st.Continued:
				s.fam.ctl.changed(j)
			default:
				if n, ok := st.Signal.(syscall.Signal); ok && !j.ended() {
					// A signal that no process can catch ended the keeper.
					j.signalMembers(int(n))
					j.mu.Lock()
					j.termSig = int(n)
					j.mu.Unlock()
				}
				return
			}
		}
	}()
}

// continuePrograms sends SIGCONT to each program of the job that stopped, and
// returns their process IDs. The caller holds changeMu.
func (j *job) continuePrograms() []int {
	pids := j.takeStops()
	for _, pid := range pids {
		_ = sendSignal(pid, sigCONT)
	}
	return pids
}

// takeStops marks each program of the job that stopped as one that runs, for a
// caller that sends SIGCONT to it, and returns their process IDs. Without the
// mark, a second SIGCONT could end the next stop of the program. The caller
// holds changeMu.
func (j *job) takeStops() []int {
	j.mu.Lock()
	defer j.mu.Unlock()
	var pids []int
	for pid, p := range j.programs {
		p.mu.Lock()
		if p.stopped || p.halted {
			p.stopped, p.own, p.halted = false, true, false
			pids = append(pids, pid)
		}
		p.mu.Unlock()
	}
	return pids
}

// continueGroup sends SIGCONT to the process group of the job. The caller
// holds changeMu.
func (j *job) continueGroup() {
	j.mu.Lock()
	j.keeperStopped, j.keeperStopping, j.keeperContinued = false, false, j.keeper != nil
	j.mu.Unlock()
	j.takeStops()
	j.expectRelay(sigCONT)
	_ = sendSignal(-j.pgid, sigCONT)
}

// continueMembers sends SIGCONT to each process of a job without a process
// group, as kill %n does, and to each program of the job that stopped. A process
// gets it one time. The caller holds changeMu.
func (j *job) continueMembers() {
	j.continueKeeper()
	pids := j.continuePrograms()
	qs := j.processes()
	if len(qs) == 0 && j.root != nil {
		qs = []*sigQueue{j.root}
	}
	for _, q := range qs {
		if !q.runsOneOf(pids) {
			q.deliver(sigCONT)
		}
	}
}

// jobTable holds the jobs that one shell started, for wait and for %n.
// The goroutine of the shell changes it, and the notices that print at
// once read it, under mu. A subshell starts with an empty table, as in
// bash.
type jobTable struct {
	mu   sync.Mutex
	list []*job
	// cur and prev are the jobs that %+ and %- name, or nil.
	cur, prev *job
	// changed gets a value when a job of the table ends or stops.
	changed chan struct{}
}

// newJobTable returns an empty table.
func newJobTable() *jobTable {
	return &jobTable{changed: make(chan struct{}, 1)}
}

// maxFinished is the most jobs that ended that a table keeps for wait.
const maxFinished = 1024

// add adds the job j to the table, and gives it the next number, unless it
// is a process substitution. The table forgets the process substitutions
// that ended, and the oldest jobs that ended past maxFinished, as bash
// forgets them.
func (t *jobTable) add(j *job) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.list = slices.DeleteFunc(t.list, func(o *job) bool { return o.kind == jobProcSubst && o.ended() && o.reaped })
	if len(t.list) >= maxFinished {
		n := len(t.list) - maxFinished + 1
		t.list = slices.DeleteFunc(t.list, func(o *job) bool {
			if n > 0 && o.ended() {
				n--
				return true
			}
			return false
		})
	}
	j.mu.Lock()
	j.table = t
	j.mu.Unlock()
	if j.kind != jobProcSubst {
		n := 0
		for _, o := range t.list {
			n = max(n, o.num)
		}
		j.num = n + 1
		// A new job becomes the current job, unless the current job
		// stopped. It then becomes the previous job, unless that one
		// stopped too, as in bash.
		switch {
		case t.cur == nil || !stoppedJob(t.cur):
			t.setCurrentLocked(j)
		case t.prev == nil || !stoppedJob(t.prev):
			t.prev = j
		}
	}
	t.list = append(t.list, j)
}

// stoppedJob reports whether the job j stopped.
func stoppedJob(j *job) bool {
	stopped, _ := j.stopped()
	return stopped
}

// snapshot returns the jobs of the table, in the order that they started.
func (t *jobTable) snapshot() []*job {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.list)
}

// touch makes the job j the current job, as a job that stops, and fg and
// bg, make it.
func (t *jobTable) touch(j *job) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.setCurrentLocked(j)
}

// touchListed makes the job j the current job, when it still has a number.
func (t *jobTable) touchListed(j *job) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if j.num != 0 {
		t.setCurrentLocked(j)
	}
}

// setCurrentLocked makes the job j the current job, and the current job
// the previous one. The caller holds mu.
func (t *jobTable) setCurrentLocked(j *job) {
	if t.cur != j {
		t.prev, t.cur = t.cur, j
	}
	if t.prev == j {
		t.prev = nil
	}
}

// forget takes the job j out of the table: it has no number from now on.
func (t *jobTable) forget(j *job) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.forgetLocked(j)
}

// forgetLocked is forget for a caller that holds mu. When j was the
// current or the previous job, another job takes its place: the previous
// job, or else the stopped job, or else the job, with the highest number.
func (t *jobTable) forgetLocked(j *job) {
	j.num = 0
	if t.cur == j {
		t.cur, t.prev = t.prev, nil
	}
	if t.prev == j {
		t.prev = nil
	}
	if t.cur == nil || t.cur.num == 0 {
		t.cur = t.pickLocked(nil)
	}
	if (t.prev == nil || t.prev.num == 0) && t.cur != nil {
		t.prev = t.pickLocked(t.cur)
	}
}

// dropEnded takes each job that ended out of the table, and marks it as
// reaped, as wait with no operand does. The job of the process ID keep
// stays when the user did not see its end yet.
func (t *jobTable) dropEnded(keep int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.list = slices.DeleteFunc(t.list, func(j *job) bool {
		if !j.ended() {
			return false
		}
		j.mu.Lock()
		if keep != 0 && j.pid == keep && !j.reaped && !j.notified {
			j.mu.Unlock()
			return false
		}
		j.notified = true
		j.mu.Unlock()
		j.reaped = true
		t.forgetLocked(j)
		return true
	})
}

// byPid returns the job of the process ID pid, or nil.
func (t *jobTable) byPid(pid int) *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, j := range t.list {
		if j.pid == pid {
			return j
		}
	}
	return nil
}

// byNum returns the job number n, or nil.
func (t *jobTable) byNum(n int) *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, j := range t.list {
		if j.num == n {
			return j
		}
	}
	return nil
}

// current returns the job that %% and %+ name, or nil.
func (t *jobTable) current() *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.curLocked()
}

// curLocked returns the current job, for a caller that holds mu.
func (t *jobTable) curLocked() *job {
	if t.cur != nil && t.cur.num != 0 {
		return t.cur
	}
	return nil
}

// previous returns the job that %- names, or nil.
func (t *jobTable) previous() *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.previousLocked()
}

// previousLocked is previous for a caller that holds mu.
func (t *jobTable) previousLocked() *job {
	if t.prev != nil && t.prev.num != 0 {
		return t.prev
	}
	return nil
}

// pickLocked returns the stopped job with the highest number, or else the
// job with the highest number, leaving out the job not. The caller holds
// mu.
func (t *jobTable) pickLocked(not *job) *job {
	var first *job
	for i := len(t.list) - 1; i >= 0; i-- {
		j := t.list[i]
		if j == not || j.num == 0 {
			continue
		}
		if stoppedJob(j) {
			return j
		}
		if first == nil {
			first = j
		}
	}
	return first
}

// canSubshell reports whether a new subshell of s stays within the depth
// of maxSubshellDepth. When it does not, it prints the error and returns
// the error that abandons the command.
func (s *Shell) canSubshell() error {
	if s.subshellDepth < maxSubshellDepth {
		return nil
	}
	return s.noSubshell()
}

// noSubshell prints the error of a subshell past a limit, as bash prints
// it when the system refuses to start a process, and returns the error
// that abandons the command.
func (s *Shell) noSubshell() error {
	s.errorf("fork: %s", errText(errNoSubshell))
	s.status = 1
	return &discardError{status: 1}
}

// startKeeper starts a keeper for a job of s, when s is hail itself: the
// job then has a process ID that another program sees. With job control,
// the keeper leads the process group of the job. It returns nil when the
// job does without a keeper.
func (s *Shell) startKeeper() *proc.Keeper {
	if s.self == "" || s.fam.hub == nil {
		return nil
	}
	if s.fam.keepers.Add(1) > maxKeepers {
		s.fam.keepers.Add(-1)
		return nil
	}
	monitor := s.jobControl()
	k, err := proc.StartKeeper(&proc.Attr{Starter: s.self, Setpgid: monitor})
	if err != nil {
		s.fam.keepers.Add(-1)
		return nil
	}
	return k
}

// startJob runs run in the subshell sub on a goroutine of its own, as the
// job j of s. A job of & and a coprocess get a keeper. direct is true for
// a job of one simple command. The job ends when run returns. startJob
// fails past the limits of subshells, and then closes sub.
func (s *Shell) startJob(sub *Shell, j *job, direct bool, run func() error) error {
	if s.subshellDepth >= maxSubshellDepth || !s.fam.takeTask() {
		sub.close()
		return s.noSubshell()
	}
	if j.kind == jobAsync || j.kind == jobCoproc {
		if k := s.startKeeper(); k != nil {
			j.keeper = k
			sub.setPid(k.Pid)
			if s.jobControl() {
				j.pgid = k.Pid
				sub.pending.pgid.Store(int64(k.Pid))
			}
		}
	}
	j.pid, j.root, j.changed, j.files = sub.bashPid, sub.pending, s.jobs.changed, sub.files
	j.background = true
	j.ignoreInt = !s.opts.on("monitor")
	if j.ignoreInt {
		// The job ignores SIGINT and SIGQUIT again, whatever trap did
		// before (childIgnores).
		sub.sigFreed &^= sigBit(sigINT) | sigBit(sigQUIT)
		sub.intFreed = false
	}
	sub.pending.direct.Store(direct)
	sub.job = j
	s.jobs.add(j)
	s.fam.add(j)
	if j.keeper != nil {
		s.watchKeeper(j)
	}
	sub.busyRoot = true
	s.fam.busy.add(1)
	go func() {
		defer s.fam.doneTask()
		defer s.fam.busy.add(-1)
		status := sub.runInSubshell(run)
		// SIGCHLD goes into the queue before the shell can see the end,
		// so that a trap of SIGCHLD set after wait does not run for it.
		childEnded(s.pending)
		s.fam.remove(j)
		j.finishBy(status, sub.pending)
		s.fam.ctl.changed(j)
	}()
	// The job runs before the shell goes on, as the process of a job of
	// bash runs while the shell forks the next one. Otherwise the runtime
	// runs the newest goroutine first, and two jobs that end at once end
	// in the wrong order for wait -n.
	runtime.Gosched()
	s.reapCoprocs()
	return nil
}

// jobBusy counts the jobs of & and the process substitutions whose
// subshell runs shell code in hail, and not a program that it waits for.
// In bash, each of them is a process of its own, which goes on after the
// shell ends. In hail, a job ends with the process of hail. So a shell
// that ends waits until each job runs a program or ends: the program goes
// on after hail, as the process of the job does in bash. Without that,
// cp <(echo hi) >(cat) lost the output of cat now and then, when hail
// ended before the job started cat. The wait ends after busyWait, so that
// a job that loops in hail does not keep hail from its end.
type jobBusy struct {
	mu   sync.Mutex
	n    int
	idle chan struct{}
}

// add adds delta to the count.
func (b *jobBusy) add(delta int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n += delta
	if b.n == 0 && b.idle != nil {
		close(b.idle)
		b.idle = nil
	}
}

// running reports whether a job runs shell code.
func (b *jobBusy) running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.n > 0
}

// busyWait is the longest that a shell that ends waits for its jobs.
const busyWait = 2 * time.Second

// wait waits until no job runs shell code, or for busyWait.
func (b *jobBusy) wait() {
	b.mu.Lock()
	if b.n <= 0 {
		b.mu.Unlock()
		return
	}
	if b.idle == nil {
		b.idle = make(chan struct{})
	}
	idle := b.idle
	b.mu.Unlock()
	t := time.NewTimer(busyWait)
	defer t.Stop()
	select {
	case <-idle:
	case <-t.C:
	}
}

// finishBy records the status of the job, which its subshell, with the
// queue of signals q, ended with. A status that a signal gave makes the
// notice of the job name the signal.
func (j *job) finishBy(status int, q *sigQueue) {
	if sig := int(q.killedBy.Load()); sig != 0 && status == 128+sig {
		j.mu.Lock()
		j.termSig = sig
		j.mu.Unlock()
	}
	j.finish(status)
}

// pauseIfStopped waits while the job that s runs in is stopped, as the
// subshells of a job that stopped do not go on with their next command.
func (s *Shell) pauseIfStopped() {
	if s.job != nil {
		s.job.pause()
	}
}
