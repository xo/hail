package interp

// This file follows the restricted shell of bash, in shell.c, flags.c and
// the builtins: -r, set -r and the name rbash (D39). A restricted shell
// refuses to change the directory, to set the variables of
// restrictedVars, to run a command whose name holds a "/", to redirect
// output, to replace itself with exec, and more. It is not a sandbox. Any
// program that it may run can start a shell without the restrictions.

import (
	"strings"

	"github.com/xo/hail/vfs"
)

// restrictedVars are the variables that a restricted shell makes
// readonly, as maybe_make_restricted of bash does.
var restrictedVars = []string{"PATH", "SHELL", "ENV", "BASH_ENV", "HISTFILE"}

// Restrict turns on the restrictions of a restricted shell, as bash does
// after its startup files, and set -r does at once. The variables of
// restrictedVars become readonly, with no value when they had none.
func (s *Shell) Restrict() {
	s.opts.restricted = true
	for _, name := range restrictedVars {
		s.vars.declare(name).readonly = true
	}
}

// Restricted reports whether the restrictions are on.
func (s *Shell) Restricted() bool {
	return s.opts.restricted
}

// refused reports, when the shell is restricted, that the builtin name
// refuses what, or refuses to run when what is empty, as sh_restricted of
// bash does. It reports whether the shell is restricted.
func (s *Shell) refused(name, what string) bool {
	if !s.opts.restricted {
		return false
	}
	if what == "" {
		s.errorf("%s: restricted", name)
	} else {
		s.errorf("%s: %s: restricted", name, what)
	}
	return true
}

// restrictedRedirect returns the error of a redirection to the file name
// with the flags flag in a restricted shell: any redirection that writes,
// and any to /dev/tcp or /dev/udp, as redir.c of bash refuses them. It
// returns nil in a shell that is not restricted.
func (s *Shell) restrictedRedirect(name string, flag int) error {
	if !s.opts.restricted {
		return nil
	}
	if flag&(vfs.O_WRONLY|vfs.O_RDWR) != 0 || strings.HasPrefix(name, "/dev/tcp/") || strings.HasPrefix(name, "/dev/udp/") {
		return &redirectError{msg: name + ": restricted: cannot redirect output"}
	}
	return nil
}

// restrictedCommand reports, in a restricted shell, a command whose name
// holds a "/", which bash refuses to run. It reports whether the shell
// refused the command.
func (s *Shell) restrictedCommand(name string) bool {
	if !s.opts.restricted || !s.hasSlash(name) {
		return false
	}
	s.errorf("%s: restricted: cannot specify `/' in command names", name)
	s.status = 1
	return true
}

// restrictedError is the error of a restricted shell that refuses a path,
// with the text that bash prints after its prefix.
type restrictedError struct {
	msg string
}

// Error returns the text of the error.
func (e *restrictedError) Error() string {
	return e.msg
}

// restrictedHash checks the path that hash -p or an element of BASH_CMDS
// gives a command in a restricted shell, as hash.def and assign_hashcmd of
// bash do. A path with a "/" is refused, and any other must be a program
// that a search of PATH finds. It returns nil when the shell takes the
// path.
func (s *Shell) restrictedHash(path string) error {
	if !s.opts.restricted {
		return nil
	}
	if s.hasSlash(path) {
		return &restrictedError{msg: path + ": restricted"}
	}
	dirs, _ := s.vars.get("PATH")
	if _, err := s.searchPath(path, dirs); err != nil {
		return &restrictedError{msg: path + ": not found"}
	}
	return nil
}
