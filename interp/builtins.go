package interp

// This file follows src/builtins.rs of brush-core and the files of
// brush-builtins for the smallest builtins: colon.rs, true_.rs, false_.rs,
// echo.rs, exit.rs, return_.rs, break_.rs, continue_.rs and shift.rs. It
// holds the table of every builtin. doc.go says why the builtins live in
// this package.

import (
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/syntax"
)

// builtin runs a builtin with its arguments, args[0] being its name. It
// returns the status, and an error that changes the flow, such as the
// exitError of exit.
type builtin func(s *Shell, args []string) (int, error)

// builtins maps the name of each builtin to its function.
var builtins map[string]builtin

func init() {
	builtins = map[string]builtin{
		":":         builtinTrue,
		"true":      builtinTrue,
		"false":     builtinFalse,
		"echo":      builtinEcho,
		"exit":      builtinExit,
		"return":    builtinReturn,
		"break":     builtinBreak,
		"continue":  builtinBreak,
		"shift":     builtinShift,
		"unset":     builtinUnset,
		"set":       builtinSet,
		"cd":        builtinCd,
		"pwd":       builtinPwd,
		".":         builtinSource,
		"source":    builtinSource,
		"exec":      builtinExec,
		"let":       builtinLet,
		"test":      builtinTest,
		"printf":    builtinPrintf,
		"shopt":     builtinShopt,
		"read":      builtinRead,
		"trap":      builtinTrap,
		"kill":      builtinKill,
		"eval":      builtinEval,
		"getopts":   builtinGetopts,
		"mapfile":   builtinMapfile,
		"readarray": builtinMapfile,
		"type":      builtinType,
		"command":   builtinCommand,
		"builtin":   builtinBuiltin,
		"enable":    builtinEnable,
		"hash":      builtinHash,
		"alias":     builtinAlias,
		"unalias":   builtinUnalias,
		"[":         builtinTest,
		"dirs":      builtinDirs,
		"pushd":     builtinPushd,
		"popd":      builtinPopd,
		"umask":     builtinUmask,
		"ulimit":    builtinUlimit,
		"caller":    builtinCaller,
		"times":     builtinTimes,
		"wait":      builtinWait,
		"jobs":      builtinJobs,
		"fg":        builtinFg,
		"bg":        builtinBg,
		"disown":    builtinDisown,
		"suspend":   builtinSuspend,
		"help":      builtinHelp,
		"logout":    builtinLogout,
		"history":   builtinHistory,
		"fc":        builtinFc,
		"complete":  builtinComplete,
		"compgen":   builtinCompgen,
		"compopt":   builtinCompopt,
		"bind":      builtinBind,
	}
	// A declaration builtin that runs as a plain builtin, as through
	// builtin or command, gets no assignment of an array.
	for name, d := range declarationBuiltins {
		builtins[name] = func(s *Shell, args []string) (int, error) {
			return d(s, args, nil)
		}
	}
}

// IsBuiltin reports whether name is a builtin of hail.
func IsBuiltin(name string) bool {
	_, ok := builtins[name]
	return ok
}

// builtinTrue is : and true.
func builtinTrue(*Shell, []string) (int, error) {
	return 0, nil
}

// builtinFalse is false.
func builtinFalse(*Shell, []string) (int, error) {
	return 1, nil
}

// writeOut writes text to the standard output of a builtin. A write error
// prints the message of bash and gives status 1. A write to a pipe that
// has no reader ends the shell or the subshell with status 141, as the
// signal SIGPIPE ends bash.
func (s *Shell) writeOut(name, text string) (int, error) {
	return s.writeStdout(name, text, false)
}

// writeOutUnchecked writes text to the standard output of a builtin, as
// writeOut does, but any write error other than a broken pipe gives no
// message and status 0. bash does not look for an error after help with
// no pattern.
func (s *Shell) writeOutUnchecked(name, text string) (int, error) {
	st, err := s.writeStdout(name, text, true)
	if err == nil {
		st = 0
	}
	return st, err
}

// writeStdout is writeOut. With quiet, an error other than a broken pipe
// is not reported.
func (s *Shell) writeStdout(name, text string, quiet bool) (int, error) {
	if err := s.fam.hub.writeBuiltin(s.files.writer(1), text); err != nil {
		if brokenPipe(err) {
			// The write raises SIGPIPE in the process of the shell. It
			// ends the process, unless the shell traps or ignores it. A
			// trap runs after the builtin, as in bash.
			t := s.traps[sigPIPE]
			switch {
			case t == nil || t.action != "" && t.inherited:
				return 141, &exitError{status: 141}
			case t.action != "":
				s.pending.push(sigPIPE)
			}
			err = syscall.EPIPE
		}
		if !quiet {
			s.errorf("%s: write error: %s", name, errText(err))
		}
		return 1, nil
	}
	return 0, nil
}

// builtinEcho is echo. -n leaves out the new line, -e expands escapes and
// -E does not. The options end at the first argument that is not one.
func builtinEcho(s *Shell, args []string) (int, error) {
	args = args[1:]
	// shopt xpg_echo makes echo expand escapes by default.
	newline, escapes := true, s.opts.shopt["xpg_echo"]
	// In the POSIX mode with xpg_echo, echo takes no option, as in bash.
	for len(args) > 0 && !(escapes && s.opts.on("posix")) {
		a := args[0]
		if len(a) < 2 || a[0] != '-' || strings.Trim(a[1:], "neE") != "" {
			break
		}
		for _, c := range a[1:] {
			switch c {
			case 'n':
				newline = false
			case 'e':
				escapes = true
			case 'E':
				escapes = false
			}
		}
		args = args[1:]
	}
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		if escapes {
			text, stop := syntax.EchoEscapesWith(a, s.codeset())
			b.WriteString(text)
			if stop {
				return s.writeOut("echo", b.String())
			}
			continue
		}
		b.WriteString(a)
	}
	if newline {
		b.WriteByte('\n')
	}
	return s.writeOut("echo", b.String())
}

// skipDashes drops a first argument "--", which ends the options of a
// builtin that takes none.
func skipDashes(args []string) []string {
	if len(args) > 0 && args[0] == "--" {
		return args[1:]
	}
	return args
}

// parseNumber reads a number as bash reads the operand of a builtin, with
// blanks around it.
func parseNumber(arg string) (int64, bool) {
	n, err := strconv.ParseInt(strings.Trim(arg, " \t\n"), 10, 64)
	return n, err == nil
}

// tooMany reports that a builtin got too many arguments. bash abandons the
// rest of the complete command, with status 2, even in POSIX mode.
func (s *Shell) tooMany(name string) (int, error) {
	s.errorf("%s: too many arguments", name)
	return 2, &discardError{status: 2, keep: true}
}

// builtinExit is exit. It ends the shell, or the subshell that runs it.
// As in bash 5.3, an argument that is not a number is an error that does
// not end the shell, and a second argument abandons the rest of the
// complete command.
func builtinExit(s *Shell, args []string) (int, error) {
	args = skipDashes(args[1:])
	status := s.status
	if st, ok := s.trapSavedStatus(); ok {
		// exit with no number in a trap takes $? from before the trap.
		status = st
	}
	if s.opts.interactive && s.subshellDepth == 0 && s.trapDepth == 0 {
		// bash runs a trap as a shell that is not interactive, so exit
		// in a trap writes nothing.
		s.writeExit()
	}
	if len(args) > 0 {
		n, ok := parseNumber(args[0])
		if !ok {
			s.errorf("exit: %s: numeric argument required", args[0])
			s.markFatal(fatalUsage)
			return 2, nil
		}
		if len(args) > 1 {
			return s.tooMany("exit")
		}
		status = int(uint8(n))
	}
	s.logout()
	if s.funcDepth > 0 {
		// bash runs the trap EXIT as exit runs, so that the trap sees the
		// functions that run, as in $FUNCNAME.
		status = s.runExitTrap(status)
	}
	return status, &exitError{status: status}
}

// logout runs the logout file of a login shell, as bash_logout of bash
// does in exit.def. It runs once, and never in a subshell.
func (s *Shell) logout() {
	if s.logoutFile == "" || s.loggedOut || s.subshellDepth > 0 || !s.isTop() || !s.opts.shopt["login_shell"] {
		return
	}
	s.loggedOut = true
	file := s.logoutFile
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		home, _ := s.vars.get("HOME")
		if home == "" {
			return
		}
		file = strings.TrimSuffix(home, "/") + "/" + rest
	}
	// The shell ends with the status from before the file, unless the file
	// runs exit.
	status := s.status
	if !s.SourceFile(file) {
		s.status = status
	}
}

// builtinLogout is logout. It ends a login shell, as exit does, and fails
// in any other shell.
func builtinLogout(s *Shell, args []string) (int, error) {
	if !s.opts.shopt["login_shell"] {
		s.errorf("logout: not login shell: use `exit'")
		return 1, nil
	}
	return builtinExit(s, args)
}

// builtinReturn is return. It ends the function or the sourced file that
// runs it.
// bash reads the arguments before it checks that there is a function.
func builtinReturn(s *Shell, args []string) (int, error) {
	args = skipDashes(args[1:])
	status := s.status
	prev := s.status
	if st, ok := s.trapSavedStatus(); ok {
		// return with no number in a trap takes $? from before the trap.
		status = st
	}
	if len(args) > 0 {
		n, ok := parseNumber(args[0])
		switch {
		case !ok:
			s.errorf("return: %s: numeric argument required", args[0])
			if s.opts.on("posix") && !s.opts.interactive {
				// return is special, so this ends a shell in POSIX mode.
				s.markFatal(fatalUsage)
				return 2, nil
			}
			n = 2
		case len(args) > 1:
			return s.tooMany("return")
		}
		status = int(uint8(n))
	}
	if s.funcDepth == 0 && s.sourceDepth == 0 {
		s.errorf("return: can only `return' from a function or sourced script")
		s.markFatal(fatalUsage)
		return 2, nil
	}
	return status, &returnError{status: status, prev: prev}
}

// builtinBreak is break and continue. They act on the loops of the current
// function or subshell only. A count below 1 is an error, and leaves every
// loop. A count that is not a number ends a shell that is not interactive,
// and abandons the command in one that is, as in bash.
func builtinBreak(s *Shell, args []string) (int, error) {
	name := args[0]
	if s.loopDepth == 0 {
		// bash says nothing in POSIX mode (check_loop_level).
		if !s.opts.on("posix") {
			s.errorf("%s: only meaningful in a `for', `while', or `until' loop", name)
		}
		return 0, nil
	}
	args = args[1:]
	if len(args) > 0 && args[0] == "--help" {
		return 2, nil
	}
	args = skipDashes(args)
	n := int64(1)
	if len(args) > 0 {
		v, ok := parseNumber(args[0])
		switch {
		case !ok:
			s.errorf("%s: %s: numeric argument required", name, args[0])
			if s.opts.interactive {
				return 2, &discardError{status: 2}
			}
			return 2, &exitError{status: 2}
		case len(args) > 1:
			return s.tooMany(name)
		case v < 1:
			s.errorf("%s: %s: loop count out of range", name, args[0])
			return 1, &loopError{n: s.loopDepth, status: 1}
		}
		n = v
	}
	return 0, &loopError{n: int(min(n, int64(s.loopDepth))), again: name == "continue"}
}

// builtinShift is shift.
func builtinShift(s *Shell, args []string) (int, error) {
	args = skipDashes(args[1:])
	n := int64(1)
	switch {
	case len(args) > 1:
		return s.tooMany("shift")
	case len(args) == 1:
		v, ok := parseNumber(args[0])
		if !ok {
			s.errorf("shift: %s: numeric argument required", args[0])
			return 2, nil
		}
		if v < 0 {
			s.errorf("shift: %s: shift count out of range", args[0])
			return 1, nil
		}
		n = v
	}
	if n > int64(len(s.params)) {
		if s.opts.shopt["shift_verbose"] {
			s.errorf("shift: %d: shift count out of range", n)
		}
		return 1, nil
	}
	s.params = s.params[n:]
	return 0, nil
}
