package interp

// This file follows kill.rs of brush-builtins: kill, which sends a signal
// to processes and lists the signals. A signal that hail sends to itself,
// to $$, runs the trap of that signal when the shell has one (trap.go), and
// otherwise goes to the process. A signal to a job, by its $! or by a job
// spec such as %1, goes to the job (job.go).

import (
	"errors"
	"io"
	"strconv"
	"strings"
)

// killUsage is the usage of kill.
const killUsage = "kill [-s sigspec | -n signum | -sigspec] pid | jobspec ... or kill -l [sigspec]"

// builtinKill is kill.
func builtinKill(s *Shell, args []string) (int, error) {
	args = args[1:]
	sig, sawSignal, listing := 15, false, false
	decode := func(spec string) bool {
		n, ok := signalNumber(spec, false)
		if digits(spec) && spec != "" && strings.Trim(spec, "0") == "" {
			n, ok = 0, true
		}
		if !ok {
			s.errorf("kill: %s: invalid signal specification", spec)
			return false
		}
		sig, sawSignal = n, true
		return true
	}
loop:
	for len(args) > 0 {
		w := args[0]
		switch {
		case w == "-l" || w == "-L":
			listing = true
			args = args[1:]
		case w == "-s" || w == "-n":
			if len(args) < 2 {
				s.errorf("kill: %s: option requires an argument", w)
				return 1, nil
			}
			if !decode(args[1]) {
				return 1, nil
			}
			args = args[2:]
		case len(w) > 2 && w[0] == '-' && (w[1] == 's' && isAlpha(w[2]) || w[1] == 'n' && w[2] >= '0' && w[2] <= '9'):
			if !decode(w[2:]) {
				return 1, nil
			}
			args = args[1:]
		case w == "--":
			args = args[1:]
			break loop
		case len(w) > 1 && w[0] == '-' && !sawSignal:
			if !decode(w[1:]) {
				return 1, nil
			}
			args = args[1:]
		default:
			break loop
		}
	}
	if listing {
		return s.listSignals(args)
	}
	if len(args) == 0 {
		_, _ = s.files.writer(2).Write([]byte("kill: usage: " + killUsage + "\n"))
		return 2, nil
	}
	// As in bash, kill succeeds when it sent the signal to one process at
	// least, and a process that it cannot reach does not change that.
	status := 1
	for _, a := range args {
		pid, err := strconv.Atoi(strings.TrimSpace(a))
		switch {
		case err == nil:
			st, err := s.killPid(pid, sig)
			if err != nil {
				return st, err
			}
			if st == 0 {
				status = 0
			}
		case strings.HasPrefix(a, "%"):
			j, _ := s.findJob("kill", a)
			if j == nil {
				continue
			}
			if stopped, _ := j.stopped(); stopped && (sig == sigTERM || sig == sigHUP) && s.fam.ctl.notices.Load() {
				// bash prints the job, which stopped, as it makes it go
				// on to act on the signal.
				s.jobs.mu.Lock()
				line := s.jobs.line(j, false, false, s.jobCR())
				s.jobs.mu.Unlock()
				_, _ = io.WriteString(s.files.writer(2), "\n"+line)
			}
			s.signalJob(j, sig)
			status = 0
		default:
			s.errorf("kill: `%s': not a pid or valid job spec", a)
		}
	}
	return status, nil
}

// ignoredByDefault reports whether the signal sig does not end a process
// that has no trap for it, such as SIGCHLD.
func ignoredByDefault(sig int) bool {
	switch trapName(sig) {
	case "SIGCHLD", "SIGCONT", "SIGURG", "SIGWINCH":
		return true
	}
	return false
}

// isAlpha reports whether c is a letter.
func isAlpha(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// killPid sends the signal sig to the process pid, or to the process
// group -pid, as kill does. A process of hail itself, such as the shell, a
// subshell or a job, takes the signal into its queue (signals.go). A
// signal to the process of the shell itself acts at once, as the kernel
// gives a process the signal that it sends to itself before kill returns.
func (s *Shell) killPid(pid, sig int) (int, error) {
	switch {
	case pid == s.bashPid && !s.isTop():
		// A subshell runs in the process of hail, so a signal to its made
		// up process ID goes to its trap, or ends it.
		if sig == 0 {
			return 0, nil
		}
		if stopSignal(sig) && s.traps[sig] == nil && s.stopSelf(sig) {
			return 0, nil
		}
		if err := s.actOnOwn(sig); err != nil {
			var exit *exitError
			if errors.As(err, &exit) {
				return exit.status, err
			}
			return 0, err
		}
		return 0, nil
	case pid == s.pid && (s.isTop() && s.fam.hub != nil || !s.isTop()):
		if sig == 0 {
			return 0, nil
		}
		if !s.isTop() {
			// The signal goes to the shell at the top, which acts on it
			// at its next safe point.
			s.fam.top.push(sig)
			return 0, nil
		}
		return 0, s.actOnOwn(sig)
	case pid == s.pid:
		// Without the receiver of signals, a trap runs at once, and any
		// other signal goes to the process.
		if t := s.traps[sig]; sig != 0 && t != nil && !t.inherited {
			if t.action == "" {
				return 0, nil
			}
			s.status = 0
			return 0, s.runTrap(sig, t.action)
		}
	}
	if j := s.fam.find(pid); j != nil {
		// A job runs in the process of hail, so the signal goes to the
		// job.
		j.signalPid(sig)
		return 0, nil
	}
	if q := s.fam.process(pid); q != nil {
		q.deliver(sig)
		return 0, nil
	}
	if pid == 0 || pid < -1 && -pid == pgrpOf(s) {
		// The group of hail holds the shell and each subshell that runs.
		// The shell takes the signal now, and drops the copy that comes
		// back to it.
		s.signalOwnGroup(sig)
		if s.fam.win {
			// Windows has no process group of hail to send it to.
			return 0, nil
		}
	}
	if err := sendSignal(pid, sig); err != nil {
		s.errorf("kill: (%d) - %s", pid, errText(err))
		return 1, nil
	}
	return 0, nil
}

// actOnOwn acts on the signal sig that kill sent to the shell itself. The
// trap sees the $? of kill, which is 0, and not that of the command before.
func (s *Shell) actOnOwn(sig int) error {
	s.status = 0
	return s.actOn(sig)
}

// signalOwnGroup gives the signal sig to each process of hail in its own
// process group: the shell at the top and each subshell that runs, but no
// job with a group of its own.
func (s *Shell) signalOwnGroup(sig int) {
	if sig == 0 || s.fam.hub == nil {
		return
	}
	for _, q := range s.fam.processes() {
		if q != s.pending && !s.fam.ownGroup(q) {
			q.push(sig)
		}
	}
	s.fam.hub.expectSelf(sig)
	if s.isTop() {
		s.fam.top.push(sig)
		return
	}
	s.fam.top.push(sig)
	s.pending.push(sig)
}

// listSignals prints the signals, as kill -l does: every signal in
// columns, or for each operand its name or its number. An exit status
// above 128 names the signal that ended the process.
func (s *Shell) listSignals(specs []string) (int, error) {
	if len(specs) == 0 {
		return s.writeOut("kill", signalColumns())
	}
	// Each answer goes out before the error of the next operand, as in
	// bash.
	status := 0
	for _, spec := range specs {
		text := ""
		if n, err := strconv.Atoi(spec); err == nil {
			if n > 128 {
				n -= 128
			}
			if n == 0 {
				// bash names the trap EXIT with 0.
				text = "EXIT"
			}
			for _, e := range signalTable() {
				if e.num == n {
					text = e.name[3:]
				}
			}
		} else if n, ok := signalNumber(spec, false); ok {
			text = strconv.Itoa(n)
		} else if strings.EqualFold(spec, "EXIT") {
			text = "0"
		}
		if text == "" {
			s.errorf("kill: %s: invalid signal specification", spec)
			status = 1
			continue
		}
		if st, err := s.writeOut("kill", text+"\n"); st != 0 || err != nil {
			return st, err
		}
	}
	return status, nil
}
