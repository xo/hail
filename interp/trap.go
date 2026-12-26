package interp

// This file follows src/traps.rs of brush-core: the traps of the shell,
// and the points where the shell runs them.
//
// EXIT, ERR, DEBUG and RETURN are not signals. The shell runs their traps
// at points that it chooses: EXIT when the shell or a subshell ends, ERR
// after a command fails where set -e applies, DEBUG before each simple
// command and each [[ ]] and (( )), and RETURN when a function or a file of
// . ends. A trap of a real signal runs at the next safe point after the
// signal reaches the shell (signals.go).

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/expand"
)

// The numbers of the traps that are not signals. EXIT is 0, as in bash.
const (
	trapExit   = 0
	trapDebug  = 1000
	trapErr    = 1001
	trapReturn = 1002
)

// signalEntry is a signal, with its number and its name, such as SIGINT.
type signalEntry struct {
	num  int
	name string
}

// trap is the action of a trap. An empty action ignores the signal.
type trap struct {
	action string
	// inherited is true in a subshell for a trap that its parent set. A
	// subshell lists such a trap, and runs it only in the cases of bash:
	// ERR with set -E, and DEBUG and RETURN with set -T.
	inherited bool
	// fixed is true for a signal that a shell that is not interactive
	// started with ignored. trap does not change it, as in bash.
	fixed bool
}

// trapTag returns the name that a syntax error in the trap number n gives
// its input, as bash names it, such as "trap: line 1: ...".
func trapTag(n int) string {
	switch n {
	case trapExit:
		return "exit trap"
	case trapDebug:
		return "debug trap"
	case trapErr:
		return "error trap"
	case trapReturn:
		return "return trap"
	case sigINT:
		return "interrupt trap"
	}
	return "trap"
}

// trapName returns the name of the trap number n, as trap -p prints it.
func trapName(n int) string {
	switch n {
	case trapExit:
		return "EXIT"
	case trapDebug:
		return "DEBUG"
	case trapErr:
		return "ERR"
	case trapReturn:
		return "RETURN"
	}
	for _, e := range signalTable() {
		if e.num == n {
			return e.name
		}
	}
	return strconv.Itoa(n)
}

// signalNumber returns the number of the signal or the trap that spec
// names: a number, or a name with or without SIG, in any case.
func signalNumber(spec string, pseudo bool) (int, bool) {
	if n, err := strconv.Atoi(spec); err == nil {
		if n == 0 && pseudo {
			return trapExit, true
		}
		for _, e := range signalTable() {
			if e.num == n {
				return n, true
			}
		}
		return 0, false
	}
	name := strings.ToUpper(spec)
	if pseudo {
		switch name {
		case "EXIT":
			return trapExit, true
		case "DEBUG":
			return trapDebug, true
		case "ERR":
			return trapErr, true
		case "RETURN":
			return trapReturn, true
		}
	}
	name = strings.TrimPrefix(name, "SIG")
	for _, e := range signalTable() {
		if e.name[3:] == name {
			return e.num, true
		}
	}
	return 0, false
}

// cloneTraps returns the traps of a subshell: the traps of s, each one
// inherited, and the traps of them that the function that runs hides.
func (s *Shell) cloneTraps() (map[int]*trap, map[int]*trap) {
	c := make(map[int]*trap, len(s.traps))
	for n, t := range s.traps {
		c[n] = &trap{action: t.action, inherited: true, fixed: t.fixed}
	}
	var hidden map[int]*trap
	if s.hidden != nil {
		hidden = make(map[int]*trap, len(s.hidden))
		for n, t := range s.hidden {
			if t != nil && s.traps[n] == t {
				hidden[n] = c[n]
			}
		}
	}
	return c, hidden
}

// activeTrap returns the action of the trap number n when it runs here,
// and false when it does not: it is not set, it is inherited by a
// subshell where it does not run, or it is hidden in a function.
func (s *Shell) activeTrap(n int) (string, bool) {
	t := s.traps[n]
	if t == nil || t.action == "" || s.running[n] {
		return "", false
	}
	if t.inherited {
		switch {
		case n == trapErr && s.opts.on("errtrace"):
		case (n == trapDebug || n == trapReturn) && s.functrace():
		default:
			return "", false
		}
	}
	if s.hidden != nil && s.hidden[n] == t {
		return "", false
	}
	return t.action, true
}

// runTrap runs the action of a trap in the shell. $? and PIPESTATUS keep
// their values across it, as in bash. A trap does not run again while it
// runs. The error is a change of the flow that the action asks for, such
// as exit.
func (s *Shell) runTrap(n int, action string) error {
	base := s.line - 1
	if n != trapDebug && n != trapErr && n != trapReturn {
		// The trap EXIT and the trap of a signal count their lines from 1,
		// as in bash. The traps DEBUG, ERR and RETURN go on from the line
		// of the command that runs them (_run_trap_internal of bash).
		base = 0
	}
	savedTag := s.trapTag
	s.trapTag = trapTag(n)
	defer func() { s.trapTag = savedTag }()
	// The commands of the action are not the command that runs. jobs and
	// the line of a stop name that command, as in bash, and not the last
	// command of a trap DEBUG.
	savedSimple := s.curSimple
	defer func() { s.curSimple = savedSimple }()
	if s.running == nil {
		s.running = make(map[int]bool)
	}
	s.running[n] = true
	status, savedTrap := s.status, s.trapStatus
	pipe := s.vars.scopes[0].vars["PIPESTATUS"]
	var saved *variable
	if pipe != nil {
		saved = pipe.clone()
	}
	s.trapStatus = &status
	s.trapDepth++
	savedNest, savedDebug, savedAtExit := s.trapNest, s.trapDebug, s.trapAtExit
	s.trapNest, s.trapDebug, s.trapAtExit = s.funcDepth+s.sourceDepth, n == trapDebug, n == trapExit
	defer func() { s.trapNest, s.trapDebug, s.trapAtExit = savedNest, savedDebug, savedAtExit }()
	line := s.line
	// BASH_TRAPSIG holds the number of the trap while it runs, as in bash
	// 5.3. DEBUG, ERR and RETURN have the numbers 65, 66 and 67 of bash
	// on Linux.
	oldSig, hadSig := s.vars.get("BASH_TRAPSIG")
	num := n
	switch n {
	case trapDebug:
		num = 65
	case trapErr:
		num = 66
	case trapReturn:
		num = 67
	}
	s.setVar("BASH_TRAPSIG", strconv.Itoa(num))
	loud := s.quietly()
	_, err := s.runInputAt(strings.NewReader(action), false, base)
	loud()
	if hadSig {
		s.setVar("BASH_TRAPSIG", oldSig)
	} else {
		_ = s.vars.unset("BASH_TRAPSIG")
	}
	s.trapDepth--
	s.line = line
	s.trapStatus = savedTrap
	delete(s.running, n)
	if saved != nil {
		s.vars.scopes[0].vars["PIPESTATUS"] = saved
	}
	s.trapResult = s.status
	s.status = status
	var le *loopError
	if errors.As(err, &le) {
		// break and continue in a trap leave the loop with $? from before
		// the trap.
		le.status = status
	}
	return err
}

// trapSavedStatus returns $? from before the trap that runs, which return
// and exit with no number take, as get_exitstat of bash does. It reports
// false outside a trap, in the trap DEBUG, and in a function or a sourced
// file that the trap called.
func (s *Shell) trapSavedStatus() (int, bool) {
	if s.trapStatus == nil || s.trapDebug || s.trapNest != s.funcDepth+s.sourceDepth {
		return 0, false
	}
	return *s.trapStatus, true
}

// bareExitStatus returns the status that exit with no number gives. In the
// trap EXIT it is $? from before the trap, in a function or a sourced file
// that the trap called too, so that a function that cleans up can end with
// exit. In another trap it is the status of trapSavedStatus, and elsewhere
// it is $?.
func (s *Shell) bareExitStatus() int {
	if s.trapStatus != nil && s.trapAtExit {
		return *s.trapStatus
	}
	if st, ok := s.trapSavedStatus(); ok {
		return st
	}
	return s.status
}

// fatalStatus returns the status that the shell ends with after an error
// that ends it, such as the one of ${x?word}, where status is the one
// outside a trap. In its trap EXIT, the shell ends with $? from before the
// trap, or with 1 under set -e, as bash does.
func (s *Shell) fatalStatus(status int) int {
	switch {
	case s.trapStatus == nil || !s.trapAtExit || s.exitTrapDepth != s.subshellDepth+1:
		return status
	case s.opts.on("errexit"):
		return 1
	}
	return *s.trapStatus
}

// leaveTrap makes exit with no number take $? again in the subshell s of a
// trap. bash forgets the trap that runs in a subshell of ( ), and in a
// compound command that is a stage of a pipeline or a job of &. It keeps
// the trap in a command substitution, in a process substitution, and in a
// simple command that is a stage or a job.
func (s *Shell) leaveTrap() {
	s.trapStatus = nil
}

// runExitTrap runs the trap EXIT of the shell, as the shell ends with
// status. It returns the status that the shell ends with: the status of
// an exit in the trap, or status.
func (s *Shell) runExitTrap(status int) int {
	t := s.traps[trapExit]
	if t == nil || t.inherited || t.action == "" || s.exitTrapDepth == s.subshellDepth+1 {
		// A trap EXIT that the trap EXIT sets does not run, as the trap
		// is in progress in bash. A subshell of the trap runs its own.
		return status
	}
	delete(s.traps, trapExit)
	s.status = status
	saved := s.exitTrapDepth
	s.exitTrapDepth = s.subshellDepth + 1
	if frames := s.exitFrames; frames != nil {
		// set -e or set -u ended the shell in a function (errorExit).
		s.exitFrames = nil
		savedFrames := s.frames
		s.frames = frames
		s.exitStack = slices.ContainsFunc(frames, func(f frame) bool { return f.function })
		s.updateStack()
		defer func() {
			s.frames, s.exitStack = savedFrames, false
			s.updateStack()
		}()
	}
	err := s.runTrap(trapExit, t.action)
	s.exitTrapDepth = saved
	var exit *exitError
	if errors.As(err, &exit) {
		return exit.status
	}
	return status
}

// runErrTrap runs the trap ERR after a command that failed.
func (s *Shell) runErrTrap() error {
	action, ok := s.activeTrap(trapErr)
	if !ok {
		return nil
	}
	return s.runTrap(trapErr, action)
}

// errSkip is the error of runDebugTrap that skips the command, as shopt
// extdebug asks when the trap DEBUG fails.
var errSkip = errors.New("skip the command")

// runDebugTrap runs the trap DEBUG before a command whose text is cmd. It
// sets BASH_COMMAND to cmd first. With shopt extdebug, a trap that ends
// with status 2 in a function returns from the function, and any other
// status but 0 skips the command, with errSkip.
func (s *Shell) runDebugTrap(cmd string) error {
	if s.trapDepth == 0 {
		s.setBashCommand(cmd)
	}
	action, ok := s.activeTrap(trapDebug)
	if !ok {
		return nil
	}
	err := s.runTrap(trapDebug, action)
	s.notifyAndCleanup(s.line)
	if err != nil {
		return err
	}
	if !s.opts.shopt["extdebug"] {
		return nil
	}
	switch {
	case s.trapResult == 2 && s.funcDepth > 0:
		return &returnError{status: s.status, prev: s.status}
	case s.trapResult != 0:
		return errSkip
	}
	return nil
}

// bashCommand returns $BASH_COMMAND.
func (s *Shell) bashCommand() string {
	v, _ := s.vars.get("BASH_COMMAND")
	return v
}

// functrace reports whether functions and subshells inherit the traps
// DEBUG and RETURN: with set -T, which shopt extdebug turns on.
func (s *Shell) functrace() bool {
	return s.opts.on("functrace")
}

// runReturnTrap runs the trap RETURN as a function or a file of . ends.
func (s *Shell) runReturnTrap() error {
	action, ok := s.activeTrap(trapReturn)
	if !ok {
		return nil
	}
	return s.runTrap(trapReturn, action)
}

// setBashCommand sets $BASH_COMMAND, the command that runs.
func (s *Shell) setBashCommand(cmd string) {
	v := s.vars.scopes[0].vars["BASH_COMMAND"]
	if v == nil {
		// bash gives BASH_COMMAND its value when a script reads it, so
		// set lists it only from then on.
		v = &variable{unseen: true}
		s.vars.scopes[0].vars["BASH_COMMAND"] = v
	}
	if v.kind == expand.Scalar {
		v.value, v.set = cmd, true
	}
}

// hideTraps hides the traps DEBUG, RETURN and ERR that a function does not
// inherit, as it starts: DEBUG and RETURN without set -T or declare -t,
// and ERR without set -E. It returns the function that shows them again.
// A trap that the function sets runs in it.
func (s *Shell) hideTraps(traced bool) func() {
	saved := s.hidden
	hidden := make(map[int]*trap, 3)
	for k, v := range saved {
		hidden[k] = v
	}
	if !traced && !s.functrace() {
		hidden[trapDebug] = s.traps[trapDebug]
		hidden[trapReturn] = s.traps[trapReturn]
	}
	if s.running[trapDebug] {
		// A function that the trap DEBUG calls does not run the trap
		// RETURN, as in bash.
		hidden[trapReturn] = s.traps[trapReturn]
	}
	if !s.opts.on("errtrace") {
		hidden[trapErr] = s.traps[trapErr]
	}
	s.hidden = hidden
	return func() { s.hidden = saved }
}

// softEntrySignal reports whether an interactive shell that started with
// the signal n ignored lets trap change it, as bash does. bash puts a
// handler of its own on these signals as it starts, before it looks at
// their action, so it does not see them as ignored. It sees every other
// signal as ignored, and trap does not change it. These are the signals
// that end bash (terminating_signals of sig.c) but SIGINT and SIGTERM,
// the signals of job control, and SIGWINCH.
func softEntrySignal(n int) bool {
	switch trapName(n) {
	case "SIGHUP", "SIGILL", "SIGTRAP", "SIGABRT", "SIGFPE", "SIGBUS",
		"SIGSEGV", "SIGSYS", "SIGPIPE", "SIGALRM", "SIGXCPU", "SIGXFSZ",
		"SIGVTALRM", "SIGUSR1", "SIGUSR2", "SIGTSTP", "SIGTTIN", "SIGTTOU",
		"SIGWINCH":
		return true
	}
	return false
}

// sigBit returns the bit of the signal n in Shell.sigFreed, or 0 for a
// number out of its range.
func sigBit(n int) uint64 {
	if n < 1 || n > 64 {
		return 0
	}
	return 1 << (n - 1)
}

// subshellFreed returns sigFreed of a new subshell of s. A signal that s
// traps with a command gets the action that it had before the trap, as
// reset_signal_handlers of bash gives it, and that action does not ignore
// it. A signal that s does not trap keeps its bit, but not in the shell at
// the top or in a command substitution of it. There a subshell gives each
// signal that ends bash back the action that bash started with, as
// reset_terminating_signals does.
func (s *Shell) subshellFreed() uint64 {
	var freed uint64
	for n := 1; n <= 64; n++ {
		t := s.traps[n]
		switch {
		case t != nil && t.action != "" && !t.inherited:
			freed |= sigBit(n)
		case s.termsReset && (t == nil || t.action != ""):
			freed |= s.sigFreed & sigBit(n)
		}
	}
	return freed
}

// freeSignal records in sigFreed what trap does to the signal n, before it
// does it: it sets the action action, or with reset, it resets the trap. A
// command puts a handler on n in bash, and a program that a subshell
// starts after it does not ignore n (subshellFreed). In a job of & without
// job control, a reset gives SIGINT and SIGQUIT their default action, as
// POSIX interpretation 751 asks, unless the job ignores them through a
// trap with an empty action. For another signal, a reset of a trap that
// the shell has gives n the action that bash had before the trap.
func (s *Shell) freeSignal(n int, reset bool, action string) {
	t := s.traps[n]
	switch {
	case !reset:
		if action != "" {
			s.sigFreed |= sigBit(n)
		}
	case s.ignoresInt(n):
		if t == nil || t.action != "" {
			s.sigFreed |= sigBit(n)
		}
	case t != nil && (t.action == "" || !t.inherited):
		s.sigFreed |= sigBit(n)
	}
}
