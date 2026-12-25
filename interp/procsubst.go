package interp

// This file follows the parts of src/interp.rs and src/expansion.rs of
// brush-core that run a process substitution and a coprocess. Each one
// runs as a job, in a subshell on a goroutine of its own (D6).

import (
	"slices"
	"strconv"
	"time"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
	"github.com/xo/hail/vfs"
)

// procSubst starts the command of a process substitution as a job, joined
// to the shell by a pipe. It returns the end of the pipe that the shell
// keeps: the end that reads for <(command), and the end that writes for
// >(command). The job becomes $!, as in bash.
//
// On Unix, the shell gives the end as a descriptor, and a command gets the
// name /dev/fd/N of that descriptor, as in bash. On Windows, a word gets a
// temporary file instead (D12, procSubstTemp). The target of a
// redirection, as in < <(command), keeps the pipe there too.
func (s *Shell) procSubst(kind syntax.ProcessSubstitutionKind, c *syntax.SubshellCommand) (*openFile, error) {
	s.reapCoprocs()
	r, w, err := newPipe()
	if err != nil {
		s.errorf("cannot make pipe for process substitution: %s", errText(err))
		s.status = 1
		return nil, &discardError{status: 1}
	}
	sub := s.subshell()
	// A process substitution resets the traps of signals that it inherits,
	// and does not list them, as in bash. A signal that the shell ignores
	// stays ignored.
	for n, t := range sub.traps {
		if n > trapExit && n < trapDebug && t.inherited && t.action != "" {
			delete(sub.traps, n)
		}
	}
	// break and continue in it end it, as in bash.
	sub.loopDepth = s.loopDepth
	end := r
	if kind == syntax.ProcessSubstitutionKindRead {
		sub.files.set(1, w)
	} else {
		sub.files.set(0, r)
		end = w
	}
	j := newJob(jobProcSubst, "")
	err = s.startJob(sub, j, false, func() error { return sub.runList(&c.List) })
	if err != nil {
		end.release()
		return nil, err
	}
	s.bgPid = j.pid
	return end, nil
}

// procFd is a descriptor that a process substitution gives a command.
type procFd struct {
	fd  int
	end *openFile
}

// procSubstWord starts a process substitution that is a word of a simple
// command. It picks a descriptor that neither the shell nor the other
// process substitutions of the command use, adds it to fds, and returns
// the name of the descriptor, such as /dev/fd/63. Where /dev/fd names only
// the standard descriptors, as on FreeBSD without fdescfs, it returns the
// name of a named pipe instead, as bash does there (procSubstFifo).
func (s *Shell) procSubstWord(item *syntax.CommandPrefixOrSuffixItemProcessSubstitution, fds *[]procFd) (string, error) {
	if s.fam.fifo {
		return s.procSubstFifo(item, fds)
	}
	end, err := s.procSubst(item.Kind, &item.Command)
	if err != nil {
		return "", err
	}
	fd, err := s.procSubstFd(*fds)
	if err != nil {
		end.release()
		return "", err
	}
	*fds = append(*fds, procFd{fd: fd, end: end})
	return "/dev/fd/" + strconv.Itoa(fd), nil
}

// procSubstFd picks the highest descriptor from 63 down to 10 that neither
// the shell nor the process substitutions of fds use, as bash does.
func (s *Shell) procSubstFd(fds []procFd) (int, error) {
	for n := 63; n > 9; n-- {
		if s.files.get(n) != nil {
			continue
		}
		used := false
		for _, p := range fds {
			used = used || p.fd == n
		}
		if !used {
			return n, nil
		}
	}
	s.errorf("process substitution: %s", errText(errBadFd))
	s.status = 1
	return -1, &discardError{status: 1}
}

// releaseProcFds drops the descriptors of process substitutions that a
// command did not get, because it did not run.
func releaseProcFds(fds []procFd) {
	for _, p := range fds {
		p.end.release()
	}
}

// coprocVars are the variables of a coprocess, and the descriptors of the
// shell that its array names.
type coprocVars struct {
	name       string
	rfd, wfd   int
	rEnd, wEnd *openFile
	// started is when the coprocess started (coprocLife).
	started time.Time
}

// coprocLife is how long a coprocess runs before reapCoprocs finds that it
// ended. In bash a coprocess is a process, and bash reads the next line
// before the process can fork, run and exit, which takes about 0.1 to 0.5
// ms. In hail a coprocess of shell code runs on a goroutine, and can end
// within a few microseconds. Without the wait, a script that reads the
// output of a short coprocess on the next line would find no variables
// (D46).
const coprocLife = time.Millisecond

// runCoproc starts a coprocess: a command that runs as a job, with its
// standard input and output joined to the shell by two pipes. The array
// NAME, COPROC by default, holds the descriptors of the shell for the
// pipes: [0] reads the output of the coprocess, and [1] writes its input.
// NAME_PID holds its process ID, which is also $!. A subshell does not get
// the descriptors, as in bash.
func (s *Shell) runCoproc(c *syntax.CoprocessCommand) error {
	name := "COPROC"
	if c.Name != nil {
		name = c.Name.Value
	}
	if !validName(name) {
		s.errorf("`%s': not a valid identifier", name)
		s.status = 1
		return nil
	}
	inR, inW, err := newPipe()
	if err != nil {
		s.errorf("cannot make pipe for coprocess: %s", errText(err))
		s.status = 1
		return nil
	}
	outR, outW, err := newPipe()
	if err != nil {
		inR.release()
		inW.release()
		s.errorf("cannot make pipe for coprocess: %s", errText(err))
		s.status = 1
		return nil
	}
	sub := s.subshell()
	sub.files.set(0, inR)
	sub.files.set(1, outW)
	_, direct := c.Body.(*syntax.CommandSimple)
	if !direct {
		sub.leaveTrap()
	}
	j := newJob(jobCoproc, commandString(c.String()))
	err = s.startJob(sub, j, direct, func() error { return sub.runCommand(c.Body) })
	if err != nil {
		inW.release()
		outR.release()
		return err
	}
	// The coprocess runs from here, after its keeper started.
	started := time.Now()
	// bash moves each end of the two pipes to the highest free
	// descriptor, from 63 down, and then closes the two ends of the
	// coprocess. So the shell keeps the first and the fourth.
	rfd := s.files.free()
	s.files.setPrivate(rfd, outR)
	wfd := s.files.freeBelow(s.files.freeBelow(s.files.freeBelow(rfd)))
	if wfd < 0 {
		wfd = s.files.free()
	}
	s.files.setPrivate(wfd, inW)
	j.coproc = &coprocVars{name: name, rfd: rfd, wfd: wfd, rEnd: outR, wEnd: inW, started: started}
	s.coprocSetVars(j)
	s.coprocs = append(s.coprocs, j)
	s.bgPid = j.pid
	s.status = 0
	return nil
}

// coprocSetVars sets the array of the coprocess of the job j to its two
// descriptors, and NAME_PID to its process ID, as coproc_setvars of bash
// does. A name reference with no value loses its attribute, and one with
// a value gives the name of the array. When the array is readonly, the
// shell reports it, and sets neither variable.
func (s *Shell) coprocSetVars(j *job) {
	cv := j.coproc
	if !s.arrayRef(cv.name) {
		return
	}
	cv.name = s.refTarget(cv.name)
	v := s.vars.declare(cv.name)
	if v.readonly || v.noassign {
		if v.readonly {
			s.errorf("%s: readonly variable", cv.name)
		}
		return
	}
	s.setSpecialVar(cv.name, []string{strconv.Itoa(cv.rfd), strconv.Itoa(cv.wfd)})
	if err := s.assignVar(cv.name+"_PID", strconv.Itoa(j.pid), false); err != nil {
		s.errorf("%s", err.Error())
	}
}

// setSpecialVar sets a variable that the shell sets itself: an indexed
// array of values, or a scalar for one value. A readonly variable keeps
// its value.
func (s *Shell) setSpecialVar(name string, values []string) {
	v := s.vars.declare(name)
	if v.readonly {
		return
	}
	if len(values) == 1 {
		v.kind, v.idx, v.assoc = expand.Scalar, nil, nil
		v.setScalar(values[0])
		return
	}
	v.kind, v.value, v.assoc = expand.Scalar, "", nil
	v.makeIndexed()
	v.clear()
	for i, val := range values {
		v.idx.set(int64(i), val)
	}
}

// coprocFdClosed acts on a redirection that closed or moved the descriptor
// fd: when fd belongs to a coprocess, the array of the coprocess holds -1
// for it from now on, as coproc_fdchk of bash does.
func (s *Shell) coprocFdClosed(fd int) {
	for _, j := range s.jobs.snapshot() {
		cv := j.coproc
		if cv == nil || j.reaped || cv.rfd != fd && cv.wfd != fd {
			continue
		}
		if cv.rfd == fd {
			cv.rfd = -1
		}
		if cv.wfd == fd {
			cv.wfd = -1
		}
		s.setSpecialVar(cv.name, []string{strconv.Itoa(cv.rfd), strconv.Itoa(cv.wfd)})
	}
}

// reapCoprocs calls reapCoproc for each coprocess that ended, as
// coproc_reap of bash does. bash calls it after it starts a child, before
// it starts a command or process substitution, when a program of the
// foreground ends, between the passes of a loop (reapLoop), when it reads
// a line, after the trap DEBUG, and in jobs and wait. A coprocess that
// ran for less than coprocLife counts as one that runs.
func (s *Shell) reapCoprocs() {
	for _, j := range slices.Clone(s.coprocs) {
		if j.ended() && time.Since(j.coproc.started) >= coprocLife {
			s.reapCoproc(j)
		}
	}
}

// reapLoop is REAP of bash, which a loop runs on each pass. A shell that
// is interactive and has job control does not reap there.
func (s *Shell) reapLoop() {
	if !s.opts.interactive || !s.jobControl() {
		s.reapCoprocs()
	}
}

// reapCoproc closes the descriptors of the coprocess of the job j, and
// unsets its variables, when the shell finds that it ended, as bash does.
// It acts once for each job.
func (s *Shell) reapCoproc(j *job) {
	cv := j.coproc
	if cv == nil {
		return
	}
	j.coproc = nil
	s.coprocs = slices.DeleteFunc(s.coprocs, func(o *job) bool { return o == j })
	if s.files.get(cv.rfd) == cv.rEnd {
		s.files.close(cv.rfd)
	}
	if s.files.get(cv.wfd) == cv.wEnd {
		s.files.close(cv.wfd)
	}
	// bash removes NAME_PID even when it is readonly, and then unsets the
	// array, which fails when it is readonly.
	s.vars.unbindForce(cv.name + "_PID")
	if err := s.vars.unset(cv.name); err != nil {
		s.errorf("%s: cannot unset: readonly variable", cv.name)
	}
}

// procTemp is the temporary file of a process substitution on Windows
// (D12).
type procTemp struct {
	path string
	// cmd is the command of >(command), which reads the file after the
	// command that names it ends. It is nil for <(command).
	cmd *syntax.SubshellCommand
}

// procSubstTemp starts a process substitution that is a word of a simple
// command through a temporary file, as hail does on Windows (D12). No
// program of Windows can open /dev/fd/N. For <(command), the command runs
// to its end first, with its output in the file. For >(command), the file
// starts empty, and endProcTemps runs the command on it after the command
// that names it. procSubstTemp adds the file to temps, and returns its
// path. $! does not change, as no job runs.
func (s *Shell) procSubstTemp(item *syntax.CommandPrefixOrSuffixItemProcessSubstitution, temps *[]procTemp) (string, error) {
	path, err := s.tempFile("hail-procsubst", "")
	if err != nil {
		s.errorf("cannot make temporary file for process substitution: %s", errText(err))
		s.status = 1
		return "", &discardError{status: 1}
	}
	t := procTemp{path: path}
	if item.Kind == syntax.ProcessSubstitutionKindRead {
		if err := s.runProcTemp(&item.Command, path, false); err != nil {
			s.removeFile(path)
			return "", err
		}
	} else {
		t.cmd = &item.Command
	}
	*temps = append(*temps, t)
	return path, nil
}

// endProcTemps runs the command of each >(command) of temps on its file,
// and removes every file, when the command that names them ends.
func (s *Shell) endProcTemps(temps []procTemp) {
	saved := s.status
	for _, t := range temps {
		if t.cmd != nil {
			_ = s.runProcTemp(t.cmd, t.path, true)
		}
		s.removeFile(t.path)
	}
	s.status = saved
}

// runProcTemp runs the command c of a process substitution in a subshell
// on the goroutine of its caller: with its output in the file at path, or
// with its input from it when read is true.
func (s *Shell) runProcTemp(c *syntax.SubshellCommand, path string, read bool) error {
	if err := s.canSubshell(); err != nil {
		return err
	}
	flag := vfs.O_WRONLY | vfs.O_TRUNC
	if read {
		flag = vfs.O_RDONLY
	}
	f, err := s.open(path, flag, false)
	if err != nil {
		s.errorf("process substitution: %v", err)
		s.status = 1
		return &discardError{status: 1}
	}
	sub := s.subshell()
	// A process substitution resets the traps of signals that it
	// inherits, as in procSubst.
	for n, t := range sub.traps {
		if n > trapExit && n < trapDebug && t.inherited && t.action != "" {
			delete(sub.traps, n)
		}
	}
	sub.loopDepth = s.loopDepth
	if read {
		sub.files.set(0, f)
	} else {
		sub.files.set(1, f)
	}
	sub.runInSubshell(func() error { return sub.runList(&c.List) })
	childEnded(s.pending)
	return nil
}
