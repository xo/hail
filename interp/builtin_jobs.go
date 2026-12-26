package interp

// This file follows jobs.rs, fg.rs, bg.rs, disown.rs and suspend.rs of
// brush-builtins: the builtins of job control (jobctl.go).

import (
	"slices"
	"strconv"
	"strings"
)

// The usages of the builtins of job control.
const (
	jobsUsage    = "jobs [-lnprs] [jobspec ...] or jobs -x command [args]"
	fgUsage      = "fg [job_spec]"
	bgUsage      = "bg [job_spec ...]"
	disownUsage  = "disown [-h] [-ar] [jobspec ... | pid ...]"
	suspendUsage = "suspend [-f]"
)

// builtinJobs is jobs. It lists the jobs of the shell, by number: with -l
// with their process IDs, with -p only their process IDs, with -n only
// those that changed since their last notice, with -r only those that run
// and with -s only those that stopped. A job that ended is listed once, and
// then forgotten. -x runs a command with each job spec of its arguments
// replaced by the process group of the job.
func builtinJobs(s *Shell, args []string) (int, error) {
	defer s.reapCoprocs()
	if len(args) > 1 && args[1] == "-x" {
		return s.jobsExec(args[2:])
	}
	items, rest, oe := parseOpts(args[1:], "lnprs")
	if oe != nil {
		return s.optFailed("jobs", oe, jobsUsage), nil
	}
	var long, pids, changed, running, stopped bool
	for _, it := range items {
		switch it.c {
		case 'l':
			long = true
		case 'p':
			pids = true
		case 'n':
			changed = true
		case 'r':
			running = true
		case 's':
			stopped = true
		}
	}
	var list []*job
	status := 0
	if len(rest) == 0 {
		for _, j := range s.visibleJobs() {
			list = append(list, j)
		}
	}
	for _, id := range rest {
		j, st := s.findJobOrCurrent("jobs", id, false)
		if j == nil {
			status = st
			continue
		}
		list = append(list, j)
	}
	var shown []*job
	for _, j := range list {
		j.mu.Lock()
		state, notified := j.state, j.notified
		j.mu.Unlock()
		switch {
		case running && state != jobRunning, stopped && state != jobStopped:
			continue
		case changed && notified:
			continue
		}
		shown = append(shown, j)
	}
	tab := s.jobs
	if len(tab.snapshot()) == 0 && s.parentJobs != nil {
		// A subshell lists the jobs of its parent, with their marks.
		tab = s.parentJobs
	}
	if st, err := s.writeOut("jobs", tab.formatJobs(shown, long, pids, s.jobCR())); st != 0 || err != nil {
		return st, err
	}
	if tab != s.jobs {
		// The shell of the parent still reports its jobs, as the subshell of
		// bash marks only its own copy of them. So a prompt that runs
		// $(jobs) hides no notice.
		return status, nil
	}
	for _, j := range shown {
		j.mu.Lock()
		j.notified = true
		j.mu.Unlock()
		if j.ended() && !pids {
			j.reaped = true
			s.jobs.forget(j)
		}
	}
	return status, nil
}

// visibleJobs returns the jobs that jobs lists, by number. A subshell lists
// the jobs of its parent, as in bash, until it starts one of its own.
func (s *Shell) visibleJobs() []*job {
	var out []*job
	for _, j := range s.jobs.snapshot() {
		if j.num != 0 {
			out = append(out, j)
		}
	}
	if len(out) == 0 && s.parentJobs != nil {
		for _, j := range s.parentJobs.snapshot() {
			if j.num != 0 && !j.ended() {
				out = append(out, j)
			}
		}
	}
	return out
}

// jobsExec runs jobs -x: the command args, with each job spec replaced by
// the process group of its job.
func (s *Shell) jobsExec(args []string) (int, error) {
	if len(args) == 0 {
		return 0, nil
	}
	cmd := make([]string, len(args))
	for i, a := range args {
		cmd[i] = a
		if strings.HasPrefix(a, "%") {
			j, st := s.findJobOrCurrent("jobs", a, false)
			if j == nil {
				return st, nil
			}
			cmd[i] = strconv.Itoa(j.leader())
		}
	}
	if err := s.runArgs(cmd, nil); err != nil {
		return s.status, err
	}
	return s.status, nil
}

// noJobControl prints the error of a builtin that needs job control in a
// shell without it, and returns its status.
func (s *Shell) noJobControl(name string) int {
	if (name == "fg" || name == "bg") && s.substDepth > 0 && s.opts.on("monitor") {
		// A command substitution keeps the job control of bash, but no
		// current job.
		s.errorf("%s: no current jobs", name)
		return 1
	}
	s.errorf("%s: no job control", name)
	return 1
}

// builtinFg is fg. It puts the job, the current job by default, in the
// foreground: it prints its command, gives it the terminal, makes it go on
// when it stopped, and waits for it to end or stop.
func builtinFg(s *Shell, args []string) (int, error) {
	if !s.jobControl() {
		return s.noJobControl("fg"), nil
	}
	_, rest, oe := parseOpts(args[1:], "")
	if oe != nil {
		return s.optFailed("fg", oe, fgUsage), nil
	}
	id := "%%"
	if len(rest) > 0 {
		id = rest[0]
	}
	j, st := s.findJobOrCurrent("fg", id, len(rest) == 0)
	if j == nil {
		return st, nil
	}
	if j.ignoreInt {
		s.errorf("fg: job %d started without job control", j.num)
		return 1, nil
	}
	if j.ended() {
		s.errorf("fg: job has terminated")
		return 1, nil
	}
	if _, err := s.writeOut("fg", j.text+"\n"); err != nil {
		return 1, err
	}
	s.jobs.touch(j)
	j.mu.Lock()
	j.background, j.inFg = false, true
	j.mu.Unlock()
	s.giveTerminal(j.pgid)
	if stopped, _ := j.stopped(); stopped {
		s.continueJob(j)
	}
	status := s.waitForeground(j)
	if j.ended() {
		// The shell reports a job that a signal ended in the foreground,
		// and acts on SIGINT, as for a command of the foreground.
		j.mu.Lock()
		sig, core, st := j.termSig, j.core, j.status
		j.mu.Unlock()
		switch {
		case sig == 0 || st != 128+sig:
		case sig != sigINT:
			s.reportKilled(j.pid, sig, core, j.text)
		case !s.opts.interactive:
			// waitForeground acted on SIGINT in an interactive shell.
			s.killedAs(j.pid, sig, core, j.text)
		}
	}
	return status, nil
}

// builtinBg is bg. It makes each job, the current job by default, go on in
// the background, as if it had been started with &.
func builtinBg(s *Shell, args []string) (int, error) {
	if !s.jobControl() {
		return s.noJobControl("bg"), nil
	}
	_, rest, oe := parseOpts(args[1:], "")
	if oe != nil {
		return s.optFailed("bg", oe, bgUsage), nil
	}
	ids := rest
	if len(ids) == 0 {
		ids = []string{"%%"}
	}
	status := 0
	for _, id := range ids {
		j, st := s.findJobOrCurrent("bg", id, len(rest) == 0)
		if j == nil {
			status = st
			continue
		}
		if j.ignoreInt {
			s.errorf("bg: job %d started without job control", j.num)
			status = 1
			continue
		}
		if j.ended() {
			s.errorf("bg: job has terminated")
			status = 1
			continue
		}
		j.mu.Lock()
		running, background := j.state == jobRunning, j.background
		j.background = true
		j.mu.Unlock()
		if running && background {
			s.errorf("bg: job %d already in background", j.num)
			continue
		}
		s.jobs.touch(j)
		s.jobs.mu.Lock()
		line := "[" + strconv.Itoa(j.num) + "]" + string(s.jobs.marker(j)) + " " + j.text + " &\n"
		s.jobs.mu.Unlock()
		if st, err := s.writeOut("bg", line); st != 0 || err != nil {
			return st, err
		}
		s.continueJob(j)
	}
	return status, nil
}

// builtinDisown is disown. It takes each job, the current job by default,
// out of the table of jobs, so that the shell neither waits for it nor
// sends it SIGHUP. -a takes every job, -r every job that runs, and -h
// keeps the job in the table but marks it to get no SIGHUP.
func builtinDisown(s *Shell, args []string) (int, error) {
	items, rest, oe := parseOpts(args[1:], "ahr")
	if oe != nil {
		return s.optFailed("disown", oe, disownUsage), nil
	}
	var all, nohup, running bool
	for _, it := range items {
		switch it.c {
		case 'a':
			all = true
		case 'h':
			nohup = true
		case 'r':
			running = true
		}
	}
	var list []*job
	status := 0
	switch {
	case len(rest) > 0:
		for _, id := range rest {
			j, st := s.findJobOrCurrent("disown", id, false)
			if j == nil {
				status = st
				continue
			}
			list = append(list, j)
		}
	case all || running:
		list = s.visibleJobs()
	default:
		j, st := s.findJobOrCurrent("disown", "%%", true)
		if j == nil {
			return st, nil
		}
		list = append(list, j)
	}
	for _, j := range list {
		j.mu.Lock()
		state := j.state
		if nohup {
			j.nohup = true
		}
		j.mu.Unlock()
		if running && state != jobRunning || nohup {
			continue
		}
		j.reaped = true
		s.jobs.forget(j)
	}
	return status, nil
}

// builtinSuspend is suspend. It stops the shell until it gets SIGCONT. A
// login shell stops only with -f.
func builtinSuspend(s *Shell, args []string) (int, error) {
	items, rest, oe := parseOpts(args[1:], "f")
	if oe != nil {
		return s.optFailed("suspend", oe, suspendUsage), nil
	}
	if len(rest) > 0 {
		// bash abandons the rest of the line.
		s.errorf("suspend: too many arguments")
		return 2, &discardError{status: 2}
	}
	force := len(items) > 0
	switch {
	case !s.jobControl():
		s.errorf("suspend: cannot suspend: no job control")
		return 1, nil
	case s.opts.shopt["login_shell"] && !force:
		s.errorf("suspend: cannot suspend a login shell")
		return 1, nil
	}
	_ = sendSignal(s.pid, sigSTOP)
	return 0, nil
}

// findJobOrCurrent returns the job that id names, as findJob does. When
// none is given, current is true, and the error says that there is no
// current job.
func (s *Shell) findJobOrCurrent(name, id string, current bool) (*job, int) {
	if current {
		if j := s.jobs.current(); j != nil {
			return j, 0
		}
		s.errorf("%s: current: no such job", name)
		return nil, 1
	}
	if name == "jobs" && len(s.jobs.snapshot()) == 0 && s.parentJobs != nil {
		// A subshell lists the jobs of its parent.
		saved := s.jobs
		s.jobs = s.parentJobs
		defer func() { s.jobs = saved }()
	}
	j, st := s.findJob(name, id)
	if j == nil && st == 127 {
		st = 1
	}
	return j, st
}

// jobNames returns the first word of the command of each job that the
// filter keeps, for compgen -j, -A running and -A stopped.
func (s *Shell) jobNames(keep func(*job) bool) []string {
	var out []string
	for _, j := range s.visibleJobs() {
		if keep != nil && !keep(j) {
			continue
		}
		name, _, _ := strings.Cut(j.text, " ")
		if name != "" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
