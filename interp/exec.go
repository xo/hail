package interp

// This file follows src/interp.rs of brush-core: how the shell runs lists,
// and-or lists, pipelines and compound commands.

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// runList runs the items of a list, in order.
//
// An item that ends with & runs as a job, in a subshell on a goroutine of
// its own (D6), with standard input from /dev/null, as bash gives a job
// when job control is off. $? is then 0, and $! is the job.
func (s *Shell) runList(l *syntax.CompoundList) error {
	for i := range l.Items {
		// set -n stops each command after it, even on the same line.
		if s.opts.on("noexec") {
			return nil
		}
		// A job that stopped does not go on with its next command.
		s.pauseIfStopped()
		// A job of the foreground stopped in a loop, which ends at once.
		if s.breakLoops && s.loopDepth > 0 {
			return nil
		}
		yieldToHost()
		// Ctrl-C in an interactive shell abandons the command that runs,
		// but not a job of &, as in bash.
		if s.fam.interrupted.Load() && (s.job == nil || s.job.kind == jobForeground) {
			return &discardError{status: 130}
		}
		item := &l.Items[i]
		if item.Separator == syntax.SeparatorOperatorAsync {
			if err := s.runAsync(&item.AndOrList); err != nil {
				return err
			}
			if err := s.runPending(); err != nil {
				return err
			}
			continue
		}
		if err := s.runAndOr(&item.AndOrList); err != nil {
			return err
		}
		if err := s.runPending(); err != nil {
			return err
		}
		if i < len(l.Items)-1 {
			s.notifyInList()
		}
	}
	return nil
}

// runAsync starts the and-or list l as a job of &.
func (s *Shell) runAsync(l *syntax.AndOrList) error {
	sub := s.subshell()
	if !s.jobControl() && !s.stdinRedir {
		// Without job control, a job reads /dev/null, as in bash, unless
		// a compound command around it redirects the standard input.
		null, err := s.open("/dev/null", vfs.O_RDONLY, false)
		if err != nil {
			null = stringFile("")
		}
		sub.files.set(0, null)
	}
	direct := false
	if len(l.Additional) == 0 && !l.First.Bang && len(l.First.Seq) == 1 {
		_, direct = l.First.Seq[0].(*syntax.CommandSimple)
	}
	if direct {
		// As a stage of a pipeline, a job of one simple command keeps the
		// loops around it (runStages). bash runs the command in the child
		// of the job, which ends with its status, so the job runs neither
		// set -e nor the trap ERR for it.
		sub.loopDepth = s.loopDepth
		sub.stageSimple = &l.First.Seq[0].(*syntax.CommandSimple).Command
	}
	j := newJob(jobAsync, andOrText(l))
	if len(l.Additional) == 0 && len(l.First.Seq) > 1 {
		// The stages of a job that is one pipeline are its processes.
		// bash runs the pipeline of & without a subshell around it, and
		// checks its status for neither set -e nor the trap ERR.
		j.pipeline = true
		sub.jobPipeline = &l.First
	}
	if !direct && !j.pipeline {
		sub.leaveTrap()
	}
	run := func() error { return sub.runAndOr(l) }
	if len(l.Additional) == 0 && !l.First.Bang && l.First.Timed == nil && len(l.First.Seq) == 1 {
		// A job that is one subshell runs its list in the subshell of the
		// job, as bash runs it in the process of the job.
		run = func() error { return sub.runStage(l.First.Seq[0]) }
	}
	err := s.startJob(sub, j, direct, func() error {
		if err := run(); err != nil {
			return err
		}
		return sub.runPending()
	})
	if err != nil {
		var discard *discardError
		if errors.As(err, &discard) {
			// The job did not start, as when bash cannot fork. The shell
			// goes on.
			return nil
		}
		return err
	}
	s.bgPid = j.pid
	s.status = 0
	if s.jobControl() && s.opts.interactive {
		// An interactive shell with job control prints the number and
		// the process ID of the job.
		_, _ = io.WriteString(s.files.writer(2), "["+strconv.Itoa(j.num)+"] "+strconv.Itoa(j.pid)+"\n")
	}
	return nil
}

// runAndOr runs an and-or list. set -e does not apply to a pipeline that
// is followed by && or ||.
func (s *Shell) runAndOr(l *syntax.AndOrList) error {
	more := len(l.Additional) > 0
	if more {
		s.noErrExit++
	}
	err := s.runPipeline(&l.First)
	if more {
		s.noErrExit--
	}
	if err != nil || !more {
		return err
	}
	// The traps of signals run before the next pipeline, and see the status
	// that decides whether it runs.
	if err := s.runPending(); err != nil {
		return err
	}
	for i, next := range l.Additional {
		var p *syntax.Pipeline
		switch next := next.(type) {
		case *syntax.AndOrAnd:
			if s.status != 0 {
				continue
			}
			p = &next.Pipeline
		case *syntax.AndOrOr:
			if s.status == 0 {
				continue
			}
			p = &next.Pipeline
		}
		last := i == len(l.Additional)-1
		if !last {
			s.noErrExit++
		}
		err := s.runPipeline(p)
		if !last {
			s.noErrExit--
		}
		if err != nil {
			return err
		}
		if err := s.runPending(); err != nil {
			return err
		}
	}
	return nil
}

// runPipeline runs a pipeline. A pipeline of one command runs in the shell
// itself. Each stage of a longer pipeline runs in a subshell, as in bash
// with lastpipe off. With time, the pipeline reports how long it took.
func (s *Shell) runPipeline(p *syntax.Pipeline) error {
	if p.Timed != nil {
		return s.runTimed(p)
	}
	return s.runUntimed(p)
}

// runTimed runs the pipeline p of time, and reports how long it took. It
// holds the defer of the report, so that the frame of a pipeline without
// time stays small for the stack of a goroutine under TinyGo (D28).
//
//go:noinline
func (s *Shell) runTimed(p *syntax.Pipeline) error {
	if timedSubshell(p) {
		// bash forks the subshell first, and times its list in the
		// child, after its redirections. The child reports, with its own
		// TIMEFORMAT, on its own standard error.
		s.timeSubshell = &subshellTime{posix: p.Timed.IsPosixOutput()}
		return s.runUntimed(p)
	}
	w := startStopwatch()
	defer w.report(s, p.Timed.IsPosixOutput(), len(p.Seq) == 0)
	return s.runUntimed(p)
}

// runUntimed runs the pipeline p, as runPipeline does, without time.
func (s *Shell) runUntimed(p *syntax.Pipeline) error {
	if p.Bang {
		s.noErrExit++
	}
	var err error
	switch len(p.Seq) {
	case 0:
		// A lone ! negates nothing, which succeeds.
		s.status = 0
	case 1:
		err = s.runCommand(p.Seq[0])
		// A subshell took the timing of time, unless a redirection
		// failed before it started.
		s.timeSubshell = nil
		if setsPipeStatus(p.Seq[0]) {
			s.setPipeStatus(s.status)
		}
	default:
		var statuses []int
		s.curPipeline = p
		statuses, err = s.runStages(p.Seq)
		if loc, ok := p.Seq[len(p.Seq)-1].Location(); ok {
			// The stages ran in subshells. The line of the shell is that of
			// the last stage, for the trap ERR, as in bash.
			s.line = s.lineBase + loc.Start.Line
		}
		s.setPipeStatus(statuses...)
		if err == nil && len(statuses) == len(p.Seq) {
			err = s.lastSubshellErr(p.Seq[len(p.Seq)-1], statuses[len(statuses)-1])
		}
	}
	if p.Bang {
		s.noErrExit--
		if err == nil && len(p.Seq) > 1 {
			// The traps of signals see the status of a longer pipeline
			// before ! negates it, and that of one command after, as in
			// bash.
			err = s.runPending()
		}
		if err == nil {
			s.status = boolStatus(s.status != 0)
		}
		return err
	}
	if err == nil && len(p.Seq) > 1 && p != s.jobPipeline {
		err = s.errExit(true, false)
	}
	return err
}

// setsPipeStatus reports whether the command c sets PIPESTATUS to its
// status as a pipeline of its own: a simple command, a subshell, (( )) and
// [[ ]]. Any other compound command leaves PIPESTATUS as the last command
// in it set it, as in bash.
func setsPipeStatus(c syntax.Command) bool {
	cc, ok := c.(*syntax.CommandCompound)
	if !ok {
		_, simple := c.(*syntax.CommandSimple)
		return simple
	}
	switch cc.Command.(type) {
	case *syntax.CompoundCommandSubshell, *syntax.CompoundCommandArithmetic, *syntax.CompoundCommandExtendedTest:
		return true
	}
	return false
}

// subshellTime is how a subshell that time runs reports its times.
type subshellTime struct {
	posix bool
}

// timedSubshell reports whether the pipeline p of time is one subshell.
//
//go:noinline
func timedSubshell(p *syntax.Pipeline) bool {
	if len(p.Seq) != 1 {
		return false
	}
	cc, ok := p.Seq[0].(*syntax.CommandCompound)
	if !ok {
		return false
	}
	_, ok = cc.Command.(*syntax.CompoundCommandSubshell)
	return ok
}

// timeList runs list in s, the subshell that time runs, and reports the
// times on the standard error of s, as bash does in the child. A subshell
// that exit or set -e ends with a trap EXIT set, even an empty one, and a
// subshell that a signal ends, report nothing, as in bash.
func (s *Shell) timeList(t *subshellTime, list *syntax.CompoundList) error {
	w := startStopwatch()
	err := s.runList(list)
	var exit *exitError
	if errors.As(err, &exit) && s.traps[trapExit] != nil || s.pending.killedBy.Load() != 0 {
		return err
	}
	w.report(s, t.posix, false)
	return err
}

// lastSubshellErr runs the trap ERR and set -e for the last stage of a
// pipeline, last, when it is a subshell that ended with status. bash forks
// that subshell from the shell, and checks its status as it checks the
// status of a subshell that is not in a pipeline. The pipeline then checks
// its own status, so the trap ERR runs twice. With lastpipe, the shell
// runs the last stage itself, and runSubshell already checked it. It is
// not inlined, to keep the frame of runPipeline small for the stack of a
// goroutine under TinyGo (D28).
//
//go:noinline
func (s *Shell) lastSubshellErr(last syntax.Command, status int) error {
	if s.opts.shopt["lastpipe"] && !s.opts.on("monitor") {
		return nil
	}
	cc, ok := last.(*syntax.CommandCompound)
	if !ok {
		return nil
	}
	if _, ok := cc.Command.(*syntax.CompoundCommandSubshell); !ok {
		return nil
	}
	saved := s.status
	s.status = status
	if err := s.errExit(true, false); err != nil {
		return err
	}
	s.status = saved
	return nil
}

// boolStatus returns 0 for true and 1 for false.
func boolStatus(ok bool) int {
	if ok {
		return 0
	}
	return 1
}

// checkErrExit returns an exitError when set -e is on, the last command
// failed, and set -e applies here.
//
// It runs the trap ERR first, where set -e applies, as bash does.
func (s *Shell) checkErrExit() error {
	return s.checkErrExitTrap(true)
}

// checkErrExitTrap is checkErrExit, and trap is false when the trap ERR
// does not run. bash runs it after a simple command only when it was set
// as the command started, so a function that sets it does not run it as
// it returns.
func (s *Shell) checkErrExitTrap(trap bool) error {
	return s.errExit(trap, true)
}

// errExit is checkErrExitTrap. With own, PIPESTATUS takes $? before the
// trap ERR runs, as bash sets it after a simple command, a subshell or
// ((. A pipeline of more commands sets PIPESTATUS itself, and [[ ]]
// leaves it as it was.
//
// The traps of the signals that came during the command run first, with its
// status. bash runs them as the trap ERR starts, so a command that fails in
// them does not run it again.
func (s *Shell) errExit(trap, own bool) error {
	if s.status == 0 || s.noErrExit != 0 {
		return nil
	}
	if trap {
		if action, ok := s.activeTrap(trapErr); ok {
			if own {
				s.setPipeStatus(s.status)
			}
			if err := s.runPendingInErr(); err != nil {
				return err
			}
			if err := s.runTrap(trapErr, action); err != nil {
				return err
			}
		}
	}
	if s.opts.on("errexit") {
		// bash runs the traps of the signals that came first, as a
		// SIGINT that ended the command.
		if err := s.runPending(); err != nil {
			return err
		}
		return s.errorExit(s.status)
	}
	return nil
}

// runPendingInErr is runPending at the start of the trap ERR, which does not
// run while it runs.
func (s *Shell) runPendingInErr() error {
	if s.running == nil {
		s.running = make(map[int]bool)
	}
	s.running[trapErr] = true
	defer delete(s.running, trapErr)
	return s.runPending()
}

// errorExit returns the exitError of an error that ends the shell with
// status, as set -e and set -u do. In a function, bash leaves FUNCNAME,
// BASH_SOURCE and BASH_LINENO as they are for the trap EXIT, but for the
// functions from the innermost call with redirections on, whose
// redirections it undoes. The other variables of the functions are gone.
// So the shell keeps the call stack for the trap (exitFrames).
func (s *Shell) errorExit(status int) error {
	if s.funcDepth > 0 && s.exitFrames == nil {
		frames := s.frames
		for i := len(frames) - 1; i >= 0; i-- {
			if frames[i].redirected {
				frames = frames[:i]
				break
			}
		}
		s.exitFrames = slices.Clone(frames)
	}
	return &exitError{status: status}
}

// commandString returns the text of a command that the syntax tree
// prints, as bash prints it in $BASH_COMMAND: a duplication of a
// descriptor has no space after its operator, as in 2>&1.
func commandString(text string) string {
	if !strings.Contains(text, "& ") {
		return text
	}
	return strings.NewReplacer(">& ", ">&", "<& ", "<&").Replace(text)
}

// commandText returns the text of the command at the span loc, as the
// script wrote it, for $BASH_COMMAND.
func (s *Shell) commandText(loc syntax.Span, ok bool) string {
	start, end := loc.Start.Offset, loc.End.Offset
	if !ok || start < 0 || end > len(s.src) || start > end {
		return ""
	}
	return strings.TrimSpace(s.src[start:end])
}

// runStages runs the stages of a pipeline, each in a subshell on a goroutine
// of its own (D6). A pipe of the system joins two stages, so that a child
// gets a real descriptor. The status of the pipeline is the status of its last stage,
// or with pipefail the status of the last stage that failed. runStages
// returns the status of each stage.
//
// With shopt lastpipe and no job control, the last stage runs in the
// shell itself, as in bash, so that its assignments stay, and an exit
// there ends the shell. The error is then that of the last stage.
func (s *Shell) runStages(seq []syntax.Command) ([]int, error) {
	lastpipe := s.opts.shopt["lastpipe"] && !s.opts.on("monitor")
	if err := s.canSubshell(); err != nil {
		return []int{1}, err
	}
	// Each stage on a goroutine of its own counts against maxTasks.
	tasks := len(seq)
	if lastpipe {
		tasks--
	}
	for i := 0; i < tasks; i++ {
		if !s.fam.takeTask() {
			for range i {
				s.fam.doneTask()
			}
			return []int{1}, s.noSubshell()
		}
	}
	// bash runs the trap DEBUG of a stage that is a simple command in the
	// shell, before the stage starts, and not in the stage.
	_, debug := s.activeTrap(trapDebug)
	subs := make([]*Shell, len(seq))
	for i := range seq {
		if lastpipe && i == len(seq)-1 {
			// The last stage gets its descriptors in a copy of the table
			// of the shell.
			c := *s
			c.files = s.files.clone()
			subs[i] = &c
			continue
		}
		// Each stage runs set -e and the trap ERR for its own commands,
		// as a subshell of bash does. Only the status of the last stage
		// counts for the shell. A stage of one simple command runs it as
		// bash runs it in its child, without either.
		subs[i] = s.subshell()
		if simple, ok := seq[i].(*syntax.CommandSimple); ok {
			// The status of a stage that is a simple command goes to the
			// shell, which applies set -e and the trap ERR to the
			// pipeline. The commands in a stage of any other kind apply
			// them in the stage, as in the process of a stage of bash.
			subs[i].stageSimple = &simple.Command
			// bash runs a builtin of a stage in the child of the stage
			// without the start of a subshell, which leaves the loops.
			// So break and continue there act on the loops around the
			// pipeline, in the child, and do nothing more.
			subs[i].loopDepth = s.loopDepth
		} else {
			subs[i].leaveTrap()
		}
	}
	for i := 0; i < len(seq)-1; i++ {
		r, w, err := newPipe()
		if err != nil {
			for j, sub := range subs {
				if lastpipe && j == len(subs)-1 {
					// The copy for the last stage runs in s itself.
					sub.files.releaseAll()
					continue
				}
				sub.close()
			}
			for range tasks {
				s.fam.doneTask()
			}
			s.errorf("pipe error: %s", errText(err))
			s.status = 1
			return []int{1}, nil
		}
		subs[i].files.set(1, w)
		subs[i+1].files.set(0, r)
		// A job of & in a stage with an input pipe keeps the pipe, as in
		// bash.
		subs[i+1].stdinRedir = true
	}
	// bash runs a stage that is a simple command in the process of the
	// stage itself, so a signal to the stage goes to its program.
	for i, c := range seq {
		if _, ok := c.(*syntax.CommandSimple); ok && !(lastpipe && i == len(seq)-1) {
			subs[i].pending.direct.Store(true)
		}
	}
	members := make([]*sigQueue, 0, len(seq))
	for i := range seq {
		if !(lastpipe && i == len(seq)-1) {
			members = append(members, subs[i].pending)
		}
	}
	if j := s.job; j != nil && j.pipeline && j.root == s.pending && j.members == nil {
		// The stages of a job that is one pipeline are its processes. A
		// signal that reached the job before its stages started goes to
		// each of them.
		j.setMembers(members)
		for _, n := range s.pending.take() {
			for _, q := range members {
				q.deliver(n)
			}
		}
	}
	// With job control, a pipeline of the shell at the top is a job of the
	// foreground, which can stop.
	var fj *job
	if s.foregroundProgram() {
		text := ""
		if s.curPipeline != nil {
			text = pipelineText(s.curPipeline)
		}
		fj = newJob(jobForeground, text)
		fj.members, fj.pid, fj.changed = members, members[len(members)-1].pid, s.jobs.changed
		for _, sub := range subs {
			sub.job = fj
		}
		s.foregroundGroup(fj, subs...)
	}
	statuses := make([]int, len(seq))
	var wg sync.WaitGroup
	var debugErr error
	for i, c := range seq {
		if simple, ok := c.(*syntax.CommandSimple); ok && debug && debugErr == nil {
			// The trap of a stage sees the line of the stage, as in bash,
			// where each stage sets the line as it starts.
			saved := s.line
			if line, ok := simpleLine(&simple.Command); ok {
				s.line = s.lineBase + line
			}
			debugErr = s.runDebugTrap(commandString(simple.Command.String()))
			s.line = saved
			if lastpipe && i == len(seq)-1 {
				s.debugDone = true
			} else {
				subs[i].debugDone = true
			}
		}
		if lastpipe && i == len(seq)-1 {
			continue
		}
		wg.Add(1)
		started := make(chan struct{})
		go func() {
			defer wg.Done()
			defer s.fam.doneTask()
			close(started)
			statuses[i] = subs[i].runInSubshell(func() error { return subs[i].runStage(c) })
			childEnded(s.pending)
		}()
		if i < len(seq)-1 {
			// The stage runs before the shell starts the next one, as the
			// process of a stage of bash runs while the shell forks the
			// next. In { echo hi; exit 55; } | false, echo then writes
			// before false ends, and the stage ends with 55, not 141.
			<-started
			runtime.Gosched()
		}
	}
	// bash reaps once the stages started, but not with lastpipe, which
	// freezes the table of jobs until the pipeline ends.
	if !lastpipe {
		s.reapCoprocs()
	}
	var lastErr error
	if lastpipe {
		last := subs[len(seq)-1]
		files := s.files
		s.files = last.files
		lastErr = s.runCommand(seq[len(seq)-1])
		s.files.releaseAll()
		s.files = files
		statuses[len(seq)-1] = s.status
		if st, ok := statusOf(lastErr); ok {
			statuses[len(seq)-1] = st
		}
	}
	if fj != nil {
		go func() {
			wg.Wait()
			fj.finish(statuses[len(statuses)-1])
			s.fam.ctl.changed(fj)
		}()
		if status := s.waitForeground(fj); !fj.ended() {
			// The job stopped, and goes on in the table of jobs.
			s.status = status
			return []int{status}, nil
		}
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	s.waitTop(done)
	if !lastpipe {
		s.reapCoprocs()
	}
	if lastErr == nil {
		lastErr = debugErr
	}
	s.status = statuses[len(statuses)-1]
	if s.opts.on("pipefail") {
		for _, st := range statuses {
			if st != 0 {
				s.status = st
			}
		}
	}
	return statuses, lastErr
}

// runStage runs the command of a stage of a pipeline in s, the subshell of
// the stage. A stage that is a subshell runs its list in s itself, as bash
// runs it in the process of the stage, so $BASH_SUBSHELL counts it once.
func (s *Shell) runStage(c syntax.Command) error {
	cc, ok := c.(*syntax.CommandCompound)
	if !ok {
		_, s.stageCommand = c.(*syntax.CommandSimple)
		err := s.runCommand(c)
		s.stageCommand = false
		return err
	}
	sub, ok := cc.Command.(*syntax.CompoundCommandSubshell)
	if !ok {
		return s.runCommand(c)
	}
	if loc, ok := sub.Location(); ok {
		s.line = s.lineBase + loc.Start.Line
	}
	return s.withRedirects(cc.Redirects, func() error { return s.runList(&sub.Command.List) })
}

// runInSubshell runs f in s, a subshell, and returns its status. An exit or
// a return ends the subshell with its status. The descriptors of s close
// when f ends, so that the reader of a pipe sees its end.
func (s *Shell) runInSubshell(f func() error) int {
	defer s.close()
	err := f()
	status := s.status
	if st, ok := statusOf(err); ok {
		status = st
	}
	return s.runExitTrap(status)
}

// runCommand runs one command of a pipeline.
func (s *Shell) runCommand(c syntax.Command) error {
	switch c := c.(type) {
	case *syntax.CommandSimple:
		// As in bash, the shell goes back to the line it was at after a
		// simple command (uw_restore_lineno). runSimple has no defer for
		// it, so that its frame stays small for TinyGo (D28).
		line := s.line
		err := s.runSimple(&c.Command)
		s.line = line
		return err
	case *syntax.CommandCompound:
		defer s.openProcScope()()
		return s.runCompound(c.Command, c.Redirects)
	case *syntax.CommandFunction:
		return s.define(&c.Definition)
	}
	return nil
}

// define defines a function.
func (s *Shell) define(def *syntax.FunctionDefinition) error {
	if ok, err := s.checkFuncName(def); !ok {
		return err
	}
	if loc, ok := def.Location(); ok {
		s.line = s.lineBase + loc.Start.Line
	}
	name := def.Name.Value
	if strings.ContainsAny(name, `'"\$`) {
		// bash takes no name with quotes or a "$", as in ''=() { :; }.
		// In POSIX mode, the error ends a shell that is not interactive.
		s.errorf("`%s': not a valid identifier", name)
		if s.opts.on("posix") {
			s.status = 2
			if s.opts.interactive {
				return &discardError{status: 2}
			}
			return &exitError{status: 2}
		}
		s.status = 1
		return nil
	}
	if old := s.funcs[name]; old != nil && old.readonly {
		if loc, ok := def.Location(); ok {
			// bash reads the whole definition before it runs it, and
			// names the line where the definition ends.
			s.line = s.lineBase + loc.End.Line
		}
		s.errorf("%s: readonly function", name)
		s.status = 1
		return nil
	}
	fn := &function{def: def, lineBase: s.lineBase, source: s.source, src: s.src, file: s.funcFile()}
	if old := s.funcs[name]; old != nil {
		fn.exported, fn.trace = old.exported, old.trace
	}
	s.funcs[name] = fn
	s.status = 0
	return nil
}

// checkFuncName applies the rules of bash for the name of a function that a
// definition gives (valid_function_word). ok is false when the name is not
// allowed. bash then prints the error at the line where the definition
// ends. The status is 1, or in POSIX mode 2, and err ends a shell that is
// not interactive.
//
// The name cannot hold quotes, a backslash or an expansion. bash marks such
// a word as quoted or with a dollar sign when it reads it. In POSIX mode, the
// name cannot be a special builtin. bash allows every other name, such as
// a=2 or 11111.
func (s *Shell) checkFuncName(def *syntax.FunctionDefinition) (ok bool, err error) {
	name := def.Name.Value
	posix := s.opts.on("posix")
	switch {
	case quotedOrExpanded(name):
		s.errorf("`%s': not a valid identifier", name)
	case posix && specialBuiltins[name]:
		s.errorf("`%s': is a special builtin", name)
	default:
		return true, nil
	}
	if !posix {
		s.status = 1
		return false, nil
	}
	s.status = 2
	if s.opts.interactive {
		return false, &discardError{status: 2}
	}
	return false, &exitError{status: 2}
}

// quotedOrExpanded reports whether the text of a word holds a quote, a
// backslash, a dollar sign or a process substitution. These are the words
// that bash flags W_QUOTED or W_HASDOLLAR when it reads them.
func quotedOrExpanded(text string) bool {
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\'', '"', '\\', '$':
			return true
		case '<', '>':
			if i+1 < len(text) && text[i+1] == '(' {
				return true
			}
		}
	}
	return false
}

// withRedirects runs f with the redirections of list applied to a copy of
// the table of descriptors. When a redirection fails, f does not run, and
// the status is 1.
func (s *Shell) withRedirects(list *syntax.RedirectList, f func() error) error {
	if list == nil || len(list.Items) == 0 {
		return f()
	}
	saved := s.files
	s.files = saved.clone()
	var before map[int]*openFile
	defer func() {
		if before != nil {
			// The changes that the command makes stay after it.
			saved.keepChanges(s.files, before)
		}
		s.files.releaseAll()
		s.files = saved
	}()
	for _, r := range list.Items {
		if err := s.redirect(r); err != nil {
			s.keepFdVars(saved)
			return s.redirectFailedAt(err, s.errLine)
		}
	}
	s.keepFdVars(saved)
	before = s.files.snapshot()
	return f()
}

// runCompound runs a compound command with its redirections.
func (s *Shell) runCompound(c syntax.CompoundCommand, redirects *syntax.RedirectList) error {
	ownLine := s.compoundLine(c)
	if saved, restore := s.noteStdinRedir(c, redirects); restore {
		defer func() { s.stdinRedir = saved }()
	}
	// bash runs the trap ERR of a subshell without its redirections, and that
	// of (( )) and [[ ]] with them.
	check := false
	err := s.withRedirects(redirects, func() (err error) {
		if ownLine > 0 {
			s.line = ownLine
		}
		switch c := c.(type) {
		case *syntax.CompoundCommandBraceGroup:
			return s.runList(&c.Command.List)
		case *syntax.CompoundCommandSubshell:
			check, err = s.runSubshell(c)
			return err
		case *syntax.CompoundCommandForClause:
			return s.runFor(&c.Command)
		case *syntax.CompoundCommandSelectClause:
			return s.runSelect(&c.Command)
		case *syntax.CompoundCommandWhileClause:
			return s.runWhile(&c.Command, false)
		case *syntax.CompoundCommandUntilClause:
			return s.runWhile(&c.Command, true)
		case *syntax.CompoundCommandIfClause:
			return s.runIf(&c.Command)
		case *syntax.CompoundCommandCaseClause:
			return s.runCase(&c.Command)
		case *syntax.CompoundCommandArithmetic:
			return s.runArith(&c.Command)
		case *syntax.CompoundCommandArithmeticForClause:
			return s.runArithFor(&c.Command)
		case *syntax.CompoundCommandExtendedTest:
			return s.runExtendedTest(&c.Command)
		case *syntax.CompoundCommandCoprocess:
			return s.runCoproc(&c.Command)
		}
		return nil
	})
	if err != nil || !check {
		return err
	}
	return s.checkErrExit()
}

// runSubshell runs a list in a subshell, on a copy of the state (D6). The
// subshell runs on the goroutine of its caller, which waits for it anyway.
// With job control, a subshell of the shell at the top is a job of the
// foreground, which can stop: it runs on a goroutine of its own, so that
// the shell can go on without it. The first result is false when that job
// stopped, and its status is not to be checked for the trap ERR and set -e.
func (s *Shell) runSubshell(c *syntax.CompoundCommandSubshell) (bool, error) {
	if err := s.canSubshell(); err != nil {
		return false, err
	}
	list := &c.Command.List
	t := s.timeSubshell
	s.timeSubshell = nil
	sub := s.subshell()
	sub.leaveTrap()
	run := func() error { return sub.runList(list) }
	if t != nil {
		run = func() error { return sub.timeList(t, list) }
	}
	if !s.foregroundProgram() || !s.fam.takeTask() {
		sub.onTop = s.onTopShell()
		s.status = sub.runInSubshell(run)
		childEnded(s.pending)
		s.reapCoprocs()
		return true, nil
	}
	fj := newJob(jobForeground, oneLine(c.String()))
	fj.root, fj.pid, fj.changed = sub.pending, sub.bashPid, s.jobs.changed
	sub.job = fj
	s.foregroundGroup(fj, sub)
	go func() {
		defer s.fam.doneTask()
		status := sub.runInSubshell(run)
		// SIGCHLD goes into the queue before the shell can see the end.
		childEnded(s.pending)
		fj.finishBy(status, sub.pending)
		s.fam.ctl.changed(fj)
	}()
	s.status = s.waitForeground(fj)
	s.reapCoprocs()
	return fj.ended(), nil
}

// loopControl handles the error of the body of a loop. It returns whether
// the loop ends, and the error to return from the loop.
func (s *Shell) loopControl(err error) (bool, error) {
	if s.breakLoops {
		// A job of the foreground stopped in the loop.
		if s.loopDepth <= 1 {
			s.breakLoops = false
		}
		return true, err
	}
	var le *loopError
	if !errors.As(err, &le) {
		return err != nil, err
	}
	s.status = le.status
	if le.n > 1 {
		return true, &loopError{n: le.n - 1, again: le.again, status: le.status}
	}
	return !le.again, nil
}

// runFor runs a for loop.
func (s *Shell) runFor(c *syntax.ForClauseCommand) error {
	if !validName(c.VariableName) {
		// bash checks the name when the loop runs, before it expands the
		// words. A shell in POSIX mode that is not interactive ends.
		s.errorf("`%s': not a valid identifier", c.VariableName)
		if s.opts.on("posix") && !s.opts.interactive {
			s.status = 2
			return &exitError{status: 2}
		}
		s.status = 1
		return nil
	}
	var values []string
	if c.Values == nil {
		values = append(values, s.params...)
	} else {
		expandFields := expand.Fields
		if !s.opts.on("posix") {
			// Outside the POSIX mode, bash expands a tilde after the "="
			// of a word such as FOO=~/bin, and after a ":" in it.
			expandFields = expand.AssignmentFields
		}
		for _, w := range c.Values {
			fields, err := expandFields(s.expandConfig(), w.Value)
			if err != nil {
				return s.expandFailed(err)
			}
			values = append(values, fields...)
		}
	}
	s.loopDepth++
	defer func() { s.loopDepth-- }()
	s.status = 0
	// The trap DEBUG runs before each turn, on the line of for, with the
	// text of the head of the loop, as in bash. A loop with no words
	// loops over "$@".
	header := "for " + c.VariableName + ` in "$@"`
	if c.Values != nil {
		header = "for " + c.VariableName + " in"
		for _, w := range c.Values {
			header += " " + w.Value
		}
	}
	line := s.line
	for _, v := range values {
		s.line = line
		if err := s.runDebugTrap(header); err != nil {
			if err == errSkip {
				// shopt extdebug skips this turn of the loop.
				continue
			}
			return err
		}
		s.traceLoopHead("for", c)
		if err := s.setLoopVar(c.VariableName, v); err != nil {
			return s.loopVarFailed(err)
		}
		end, err := s.loopControl(s.runList(&c.Body.List))
		s.reapLoop()
		if end {
			return err
		}
	}
	return nil
}

// loopVarFailed reports err, the error of the assignment of the variable
// of a for loop or of a select command, and ends the loop with status 1.
// A shell in POSIX mode that is not interactive ends, as in bash.
func (s *Shell) loopVarFailed(err error) error {
	s.errorf("%s", err.Error())
	prev := s.status
	s.status = 1
	if s.opts.on("posix") && !s.opts.interactive {
		return &exitError{status: 1}
	}
	if ro := (*errReadonly)(nil); errors.As(err, &ro) {
		if status, ok := s.reportedExit(prev); ok {
			// bash reports it with report_error, which ends the shell
			// with set -e.
			s.status = status
			return s.errorExit(status)
		}
	}
	return nil
}

// setLoopVar sets the variable of a for loop. A name reference takes the
// value as the name that it refers to, as in bash.
func (s *Shell) setLoopVar(name, value string) error {
	if v := s.vars.lookupRaw(name); v != nil && v.nameref {
		if v.readonly {
			return &errReadonly{name: name}
		}
		if !validRefName(value) {
			// bash takes the value as the name of a variable, and it must
			// be one.
			return fmt.Errorf("`%s': not a valid identifier", value)
		}
		v.value, v.set = value, true
		return nil
	}
	_, err := s.vars.set(name, value)
	return err
}

// runWhile runs a while loop, or an until loop when until is true.
func (s *Shell) runWhile(c *syntax.WhileOrUntilClauseCommand, until bool) error {
	s.loopDepth++
	defer func() { s.loopDepth-- }()
	status := 0
	for {
		s.noErrExit++
		err := s.runList(&c.Condition)
		s.noErrExit--
		var le *loopError
		again := errors.As(err, &le) && le.again && le.n == 1
		if end, err := s.loopControl(err); end {
			return err
		}
		if (s.status == 0) == until {
			break
		}
		if again {
			// A continue in the condition skips the body, and the loop
			// runs the condition again, as in bash. The status of the
			// loop is then the status of the continue.
			status = s.status
			continue
		}
		end, err := s.loopControl(s.runList(&c.Body.List))
		s.reapLoop()
		status = s.status
		if end {
			return err
		}
	}
	s.status = status
	return nil
}

// runIf runs an if command.
func (s *Shell) runIf(c *syntax.IfClauseCommand) error {
	ok, err := s.runCondition(&c.Condition)
	switch {
	case err != nil:
		return err
	case ok:
		return s.runList(&c.Then)
	}
	for i := range c.Elses {
		e := &c.Elses[i]
		if e.Condition != nil {
			ok, err := s.runCondition(e.Condition)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
		}
		return s.runList(&e.Body)
	}
	s.status = 0
	return nil
}

// runCondition runs the condition of an if command, where set -e does not
// apply, and reports whether it succeeded.
func (s *Shell) runCondition(l *syntax.CompoundList) (bool, error) {
	s.noErrExit++
	err := s.runList(l)
	s.noErrExit--
	return s.status == 0, err
}

// runCase runs a case command.
func (s *Shell) runCase(c *syntax.CaseClauseCommand) error {
	// The command runs at the line of its word case, and the shell goes
	// back to the line it was at after it, as execute_case_command of bash
	// does.
	defer func(line int) { s.line = line }(s.line)
	s.line = s.lineBase + c.Loc.Start.Line
	// The trap DEBUG runs first, with the head of the command as its text,
	// as in bash. With shopt extdebug, a trap that fails skips the command.
	if err := s.runDebugTrap("case " + c.Value.Value + " in "); err != nil {
		if err == errSkip {
			s.status = 0
			return nil
		}
		return err
	}
	if s.opts.on("xtrace") {
		// bash prints the word as the script wrote it, after the trap.
		s.traceLine("case " + syntax.WordText(c.Value.Value, s.parserOptions()) + " in")
	}
	cfg := s.expandConfig()
	value, err := expand.Literal(cfg, c.Value.Value)
	if err != nil {
		return s.expandFailed(err)
	}
	// The status is 0 unless the command of an item runs. $? keeps the
	// status before the case while the patterns expand and until the
	// command runs, as in bash.
	ran := false
	defer func() {
		if !ran {
			s.status = 0
		}
	}()
	run := false
	for i := range c.Cases {
		item := &c.Cases[i]
		if !run {
			for _, p := range item.Patterns {
				pat, err := expand.Pattern(cfg, p.Value)
				if err != nil {
					return s.expandFailed(err)
				}
				if pattern.Match(pat, value, cfg.MatchMode()) {
					run = true
					break
				}
			}
		}
		if !run {
			continue
		}
		ran = false
		if item.Cmd != nil {
			ran = true
			if err := s.runList(item.Cmd); err != nil {
				return err
			}
		}
		switch item.PostAction {
		case syntax.CaseItemPostActionExitCase:
			return nil
		case syntax.CaseItemPostActionContinueEvaluatingCases:
			run = false
		}
	}
	if !ran {
		s.status = 0
	}
	return nil
}
