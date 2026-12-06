package interp

// This file follows wait.rs of brush-builtins: wait, which waits for the
// jobs of the shell (job.go). A job is a goroutine with a made-up process
// ID (D6), or the process ID of its keeper.

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// waitUsage is the usage of wait.
const waitUsage = "wait [-fn] [-p var] [id ...]"

// builtinWait is wait. With no operand, it waits for every job, and for the
// last process substitution when it is $!, and succeeds. With operands, it
// waits for each process ID or job, and returns the status of the last
// one. -n waits for the next job to end, and returns its status. -p var
// sets var to the process ID of the job whose status wait returns. With job
// control, a job that stops ends the wait too, with the status of the stop,
// unless -f asks to wait for the end. wait with no operand warns about each
// job that stopped, and leaves it out (waitAll).
//
// A signal with a trap that reaches the shell stops wait at once, with the
// status 128 and the number of the signal, as in bash. The shell then runs
// the trap. SIGCHLD stops it only in POSIX mode.
func builtinWait(s *Shell, args []string) (int, error) {
	items, rest, oe := parseOpts(args[1:], "fnp:")
	if oe != nil {
		return s.optFailed("wait", oe, waitUsage), nil
	}
	next, force := false, false
	pvar := ""
	for _, it := range items {
		switch it.c {
		case 'n':
			next = true
		case 'f':
			force = true
		case 'p':
			if !s.validTarget(it.arg) {
				s.errorf("wait: `%s': not a valid identifier", it.arg)
				return 2, nil
			}
			pvar = it.arg
			if err := s.vars.unset(pvar); err != nil {
				s.errorf("wait: %s: cannot unset: readonly variable", pvar)
				return 1, nil
			}
		}
	}
	untilEnd := force || !s.jobControl()
	setPid := func(j *job) {
		if pvar != "" {
			if err := s.assignVar(pvar, strconv.Itoa(j.pid), false); err != nil {
				s.errorf("%s", err.Error())
			}
		}
	}
	defer s.notifyJobs()
	defer s.reapCoprocs()
	if next {
		var set []*job
		if len(rest) == 0 {
			for _, j := range s.jobs.snapshot() {
				if !j.reaped {
					set = append(set, j)
				}
			}
		}
		// A process ID of a job that ended and that the shell reaped
		// before gives its status at once, as check_nonjobs of bash 5.3
		// does.
		for _, id := range rest {
			if pid, err := strconv.Atoi(id); err == nil && pid >= 0 {
				if j := s.jobs.byPid(pid); j != nil && j.reaped {
					setPid(j)
					return j.result(), nil
				}
			}
		}
		for _, id := range rest {
			if j := s.findNextJob(id); j != nil && !j.reaped {
				set = append(set, j)
			}
		}
		if len(set) == 0 {
			return 127, nil
		}
		j, sig, err := s.waitAny(set, untilEnd)
		if j == nil {
			return 128 + sig, err
		}
		setPid(j)
		return s.waitResult(j), nil
	}
	if len(rest) == 0 {
		return s.waitAll()
	}
	status := 0
	for _, id := range rest {
		j, st := s.findJob("wait", id)
		if j == nil {
			status = st
			continue
		}
		if got, sig, err := s.waitAny([]*job{j}, untilEnd); got == nil {
			return 128 + sig, err
		}
		setPid(j)
		status = s.waitResult(j)
	}
	return status, nil
}

// waitAll is wait with no operand, as wait_for_background_pids of bash 5.3
// does it. On each pass it warns about each job that stopped before the
// first job that runs, and waits for that job. It ignores -f, as bash does.
// When no job runs, it waits for the last process substitution when it is
// $!. It reports only a job that it waited for, so a job that a signal
// killed before wait started gives no report.
//
// The table then forgets each job that ended: %n and wait for its process
// ID find it no more. A shell that is not interactive keeps the job of $!
// when the user did not see its end yet, as POSIX asks. jobs, %n and wait
// $! still find that job.
func (s *Shell) waitAll() (int, error) {
	stops := s.jobControl()
	for {
		var next *job
		for _, j := range s.jobs.snapshot() {
			if j.num == 0 || j.kind == jobProcSubst || j.ended() {
				continue
			}
			if stops && stoppedJob(j) {
				s.errorf("wait: warning: job %d[%d] stopped", j.num, j.pid)
				continue
			}
			next = j
			break
		}
		if next == nil {
			break
		}
		got, sig, err := s.waitAny([]*job{next}, !stops)
		if got == nil {
			return 128 + sig, err
		}
		if got.ended() {
			s.reapJob(got)
		}
	}
	if j := s.jobs.byPid(s.bgPid); j != nil && j.kind == jobProcSubst && !j.reaped {
		got, sig, err := s.waitAny([]*job{j}, true)
		if got == nil {
			return 128 + sig, err
		}
		s.reapJob(got)
	}
	keep := 0
	if !s.opts.interactive {
		keep = s.bgPid
	}
	for _, j := range s.jobs.snapshot() {
		if j.ended() {
			s.reapCoproc(j)
		}
	}
	s.jobs.dropEnded(keep)
	return 0, nil
}

// findNextJob returns the job that id names for wait -n, or nil after it
// printed the error, as set_waitlist of bash does. A process ID that names
// no job is not valid there, as any operand that is not a number and does
// not start with %.
func (s *Shell) findNextJob(id string) *job {
	if strings.HasPrefix(id, "%") {
		j, _ := s.findJob("wait", id)
		return j
	}
	pid, err := strconv.Atoi(id)
	if err != nil {
		s.errorf("wait: warning: %s: job specification requires leading `%%'", id)
	} else if j := s.jobs.byPid(pid); j != nil {
		return j
	}
	s.errorf("wait: `%s': not a pid or valid job spec", id)
	return nil
}

// waitResult returns the status of the job j that wait found ended or
// stopped, and reaps a job that ended.
func (s *Shell) waitResult(j *job) int {
	if !j.ended() {
		_, sig := j.stopped()
		return 128 + sig
	}
	s.reapJob(j)
	return j.result()
}

// findJob returns the job that id names for the builtin name: a process
// ID, or a job spec: %n for the job number n, %%, %+ or % for the current
// job, %- for the previous one, %string for the job whose command starts
// with string, and %?string for the job whose command holds string. When
// none matches, it prints the error of bash, and returns the status that
// goes with it.
//
// As in bash, fg, bg and jobs read any operand as a job spec, and warn
// when it has no "%". disown reads a number as a process ID, and any other
// operand as a job spec. wait and kill read an operand that starts with a
// digit as a process ID.
func (s *Shell) findJob(name, id string) (*job, int) {
	spec, isSpec := strings.CutPrefix(id, "%")
	if !isSpec && id != "" {
		_, err := strconv.Atoi(strings.TrimSpace(id))
		switch {
		case name == "fg" || name == "bg" || name == "jobs" || name == "disown" && err != nil:
			s.errorf("%s: warning: %s: job specification requires leading `%%'", name, id)
			spec, isSpec = id, true
		case name == "disown":
		case id[0] < '0' || id[0] > '9':
			s.errorf("%s: `%s': not a pid or valid job spec", name, id)
			return nil, 1
		}
	}
	if isSpec {
		var j *job
		switch {
		case spec == "" || spec == "%" || spec == "+":
			j = s.jobs.current()
		case spec == "-":
			j = s.jobs.previous()
		case digits(spec):
			if n, err := strconv.Atoi(spec); err == nil {
				j = s.jobs.byNum(n)
			}
		default:
			var ambiguous bool
			j, ambiguous = s.jobByText(spec)
			if ambiguous {
				s.errorf("%s: %s: ambiguous job spec", name, spec)
			}
		}
		if j == nil {
			s.errorf("%s: %s: no such job", name, id)
			return nil, 127
		}
		return j, 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(id))
	if err != nil {
		s.errorf("%s: `%s': not a pid or valid job spec", name, id)
		return nil, 1
	}
	if j := s.jobs.byPid(pid); j != nil {
		return j, 0
	}
	if name == "disown" {
		s.errorf("%s: %s: no such job", name, id)
		return nil, 127
	}
	s.errorf("%s: pid %s is not a child of this shell", name, id)
	return nil, 127
}

// jobByText returns the job whose command starts with spec, or holds the
// text after the ? of spec. It reports true when more than one job
// matches.
func (s *Shell) jobByText(spec string) (*job, bool) {
	match := func(text string) bool { return strings.HasPrefix(text, spec) }
	if rest, ok := strings.CutPrefix(spec, "?"); ok {
		match = func(text string) bool { return strings.Contains(text, rest) }
	}
	var found *job
	for _, j := range s.jobs.snapshot() {
		if j.num == 0 || !match(j.text) {
			continue
		}
		if found != nil {
			return nil, true
		}
		found = j
	}
	return found, false
}

// waitAny waits until one of the jobs js ends, or, unless untilEnd, stops,
// and returns it. A signal with a trap that reaches the shell stops the
// wait: waitAny then returns nil and the signal, which stays queued for
// runPending. SIGCHLD stops it only in POSIX mode, and otherwise its trap
// runs while the shell waits.
func (s *Shell) waitAny(js []*job, untilEnd bool) (*job, int, error) {
	yields := 0
	for {
		// A signal that came first wins over a job that ended since.
		sig, woken := s.pending.first()
		if sig != 0 {
			if st := s.checkSignals(); st != 0 {
				return nil, st - 128, nil
			}
			if s.interrupts(sig) {
				return nil, sig, nil
			}
			// The signal does not stop wait: act on it now.
			s.pending.drop(sig)
			if err := s.actOn(sig); err != nil {
				return nil, sig, err
			}
			continue
		}
		if s.fam.interrupted.Load() && (s.job == nil || s.job.kind == jobForeground) {
			return nil, sigINT, nil
		}
		found := slices.IndexFunc(js, func(j *job) bool { return j.ended() || !untilEnd && stoppedJob(j) })
		if found > 0 && yields < 20 {
			// A job that started before it may end at the same moment on
			// another thread. Give it up to a millisecond, so that wait -n
			// finds the jobs in the order that they started, as bash almost
			// always does. A yield alone was too short under load.
			yields++
			runtime.Gosched()
			time.Sleep(50 * time.Microsecond)
			continue
		}
		if found >= 0 {
			return js[found], 0, nil
		}
		select {
		case <-s.jobs.changed:
		case <-woken:
		}
	}
}

// interrupts reports whether the signal n, which reached the shell while
// it waits in wait, stops the wait: a signal with a trap does, but SIGCHLD
// only in POSIX mode.
func (s *Shell) interrupts(n int) bool {
	t := s.traps[n]
	if t == nil || t.action == "" || t.inherited {
		return false
	}
	return n != sigCHLD || s.opts.on("posix")
}

// reapJob marks the job j, which ended, as waited for. It is then no job
// for %n, wait and wait -n, and wait for its process ID gives its status
// again, as bash remembers the status of a process ID. A coprocess loses
// its descriptors and its variables.
func (s *Shell) reapJob(j *job) {
	j.reaped = true
	s.jobs.forget(j)
	s.reapCoproc(j)
	j.mu.Lock()
	sig, status, core, seen := j.termSig, j.status, j.core, j.notified
	j.notified = true
	j.mu.Unlock()
	// bash reports a job once: a job that a notice, jobs or an earlier
	// wait showed gives no report.
	if !seen && !s.opts.interactive && j.kind == jobAsync && sig != 0 && status == 128+sig &&
		sig != sigINT && sig != sigPIPE && sig != sigTERM {
		// bash reports a job that a signal ended when wait finds it.
		s.reportKilled(j.pid, sig, core, j.text)
	}
}
